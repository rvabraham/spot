package persist

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

const snapshotSchema = `
CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT);
CREATE TABLE IF NOT EXISTS sessions (
	id TEXT PRIMARY KEY, position INTEGER NOT NULL, label TEXT,
	label_is_default INTEGER, revision INTEGER, active_window_id TEXT, layout TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS blocks (
	id TEXT PRIMARY KEY, session_id TEXT REFERENCES sessions(id) ON DELETE CASCADE,
	creator_name TEXT, flavor TEXT, label TEXT, host_id TEXT, placement TEXT,
	options BLOB, options_cipher TEXT, state_gen INTEGER NOT NULL DEFAULT 0,
	state_written_at TEXT, owner TEXT
);
CREATE INDEX IF NOT EXISTS blocks_session_id ON blocks(session_id);`

type macState struct {
	dir  string
	lock *os.File
	db   sqliteDB
	host string
	last [32]byte
}

func OpenState(dir, host, build string) (StateStore, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "snapshot.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	s := &macState{dir: filepath.Join(dir, "snapshot"), lock: lock, host: host}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil && host != "" {
		err = s.open(host, build)
	}
	if err != nil {
		_ = s.Close()
		return nil, fmt.Errorf("open snapshot state: %w", err)
	}
	return s, nil
}

func (s *macState) open(host, build string) error {
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return err
	}
	api, err := sqlite()
	if err != nil {
		return err
	}
	path := filepath.Join(s.dir, "snapshot.db")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	s.db.sqliteAPI = api
	if api.open(path, &s.db.db) != 0 {
		return fmt.Errorf("open snapshot database: %s", api.errmsg(s.db.db))
	}
	if err := s.db.run("PRAGMA locking_mode=EXCLUSIVE; PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON;" + snapshotSchema); err != nil {
		return err
	}
	var persistWAL int32
	const sqliteFcntlPersistWAL = 10
	if s.db.control(s.db.db, "main", sqliteFcntlPersistWAL, &persistWAL) != 0 {
		return fmt.Errorf("configure snapshot WAL: %s", s.db.errmsg(s.db.db))
	}
	return s.db.run("INSERT OR REPLACE INTO meta VALUES ('reader_version','1'),('clean_shutdown','0')," +
		"('host_id'," + sqlText(host) + "),('server_build'," + sqlText(build) + ")," +
		"('written_at'," + sqlText(snapshotTime()) + ")," +
		"('run_count',COALESCE((SELECT value+1 FROM meta WHERE key='run_count'),1));")
}

func (s *macState) Close() error {
	if s.db.db != 0 {
		s.db.close(s.db.db)
	}
	return s.lock.Close()
}

func (s *macState) Discard() (bool, error) {
	if _, err := os.Stat(s.dir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	return true, os.RemoveAll(s.dir)
}

func (s *macState) Load() ([]*session.Record, error) {
	var records []*session.Record
	blocks := make(map[string]*session.BlockRecord)
	if err := s.db.rows("SELECT layout FROM sessions ORDER BY position", func(row []string) error {
		record, err := session.DecodeRecord([]byte(row[0]))
		if err != nil {
			return err
		}
		for i := range record.Blocks {
			block := &record.Blocks[i]
			blocks[block.BlockID.String()] = block
		}
		records = append(records, record)
		return nil
	}); err != nil {
		return nil, err
	}
	err := s.db.rows("SELECT id,state_gen,COALESCE(owner,'') FROM blocks", func(row []string) error {
		if block := blocks[row[0]]; block != nil {
			block.Owner = row[2]
			gen, err := strconv.Atoi(row[1])
			if err != nil || gen < 0 {
				return fmt.Errorf("invalid snapshot generation for %s: %q", row[0], row[1])
			}
			if gen != 0 {
				data, err := os.ReadFile(s.blockState(row[0], strconv.Itoa(gen)))
				if err != nil {
					return err
				}
				if err := json.Unmarshal(data, &block.TerminalState); err != nil {
					return err
				}
			} else if block.CreatorName == "com.superlogical.terminal" {
				block.TerminalState = new(session.TerminalState)
			}
		}
		return nil
	})
	return records, err
}

type blockGeneration struct {
	gen int
	at  string
}

func (s *macState) Save(records []session.Record, clean bool) error {
	data, err := json.Marshal(records)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(data)
	if !clean && digest == s.last {
		return nil
	}
	previous := make(map[string]blockGeneration)
	if err := s.db.rows("SELECT id,state_gen,state_written_at FROM blocks", func(row []string) error {
		gen, err := strconv.Atoi(row[1])
		previous[row[0]] = blockGeneration{gen, row[2]}
		return err
	}); err != nil {
		return err
	}
	next := make(map[string]blockGeneration)
	var sql strings.Builder
	sql.WriteString("BEGIN; DELETE FROM sessions;")
	now := snapshotTime()
	for pos, record := range records {
		record.Blocks = append([]session.BlockRecord(nil), record.Blocks...)
		for i := range record.Blocks {
			if record.Blocks[i].HostID == "" {
				record.Blocks[i].HostID = s.host
			}
		}
		layout, err := json.Marshal(record)
		if err != nil {
			return err
		}
		isDefault := record.Label == "" || record.Label == record.DefaultLabel
		fmt.Fprintf(&sql, "INSERT INTO sessions VALUES (%s,%d,%s,%d,%d,%s,%s);",
			sqlText(record.SessionID.String()), pos, sqlText(string(record.Label)), boolInt(isDefault),
			record.ViewRevision, sqlText(record.ActiveWindowID.String()), sqlText(string(layout)))
		placements := blockPlacements(record)
		for _, block := range record.Blocks {
			id := block.BlockID.String()
			state := previous[id]
			if block.TerminalState != nil && (clean || state.gen == 0) {
				state = blockGeneration{state.gen + 1, now}
				raw, err := json.Marshal(block.TerminalState)
				if err != nil {
					return err
				}
				path := s.blockState(id, strconv.Itoa(state.gen))
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					return err
				}
				if err := os.WriteFile(path, raw, 0600); err != nil {
					return err
				}
			}
			next[id] = state
			fmt.Fprintf(&sql, "INSERT INTO blocks VALUES (%s,%s,%s,%s,%s,%s,%s,X'%s','',%d,%s,%s);",
				sqlText(id), sqlText(record.SessionID.String()), sqlText(block.CreatorName), sqlText(block.Flavor),
				sqlText(string(block.Label)), sqlText(block.HostID), sqlText(placements[block.BlockID]),
				hex.EncodeToString(block.Options), state.gen, sqlText(state.at), sqlText(block.Owner))
		}
	}
	fmt.Fprintf(&sql, "INSERT OR REPLACE INTO meta VALUES ('clean_shutdown','%d'),('written_at',%s); COMMIT;",
		boolInt(clean), sqlText(now))
	if err := s.db.run(sql.String()); err != nil {
		_ = s.db.run("ROLLBACK")
		return err
	}
	s.last = digest
	for id, old := range previous {
		if old.gen != 0 && old.gen != next[id].gen {
			if err := os.RemoveAll(filepath.Dir(s.blockState(id, strconv.Itoa(old.gen)))); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *macState) blockState(id, gen string) string {
	return filepath.Join(s.dir, "blocks", strings.TrimPrefix(id, "block:"), gen, "state.json")
}

func blockPlacements(record session.Record) map[apitypes.BlockID]string {
	out := make(map[apitypes.BlockID]string)
	var visit func(*session.NodeRecord, string)
	visit = func(node *session.NodeRecord, placement string) {
		if node == nil {
			return
		}
		if node.Split == nil {
			out[node.BlockID] = placement
			return
		}
		visit(node.Split.Before, placement)
		visit(node.Split.After, placement)
	}
	for _, win := range record.Windows {
		visit(win.Tiled.Root, win.WindowID.String())
		for _, layer := range win.Floating {
			visit(layer.Root, win.WindowID.String())
		}
	}
	return out
}

func snapshotTime() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func sqlText(value string) string {
	return "CAST(X'" + hex.EncodeToString([]byte(value)) + "' AS TEXT)"
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
