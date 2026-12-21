package persist

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func TestMacSnapshotGenerations(t *testing.T) {
	dir := t.TempDir()
	open := func() *macState {
		t.Helper()
		store, err := OpenState(dir, "host", "test")
		if err != nil {
			t.Fatal(err)
		}
		return store.(*macState)
	}
	store := open()
	if duplicate, err := OpenState(dir, "host", "test"); !errors.Is(err, syscall.EWOULDBLOCK) {
		if duplicate != nil {
			duplicate.Close()
		}
		t.Fatalf("concurrent writer: %v", err)
	}
	id := apitypes.NewBlockID()
	terminal := &session.TerminalState{Version: 1, CWD: "/private", Theme: json.RawMessage(`{}`)}
	terminal.Size.Cols, terminal.Size.Rows = 80, 24
	records := []session.Record{{Version: 1, SessionID: apitypes.NewSessionID(), Blocks: []session.BlockRecord{{
		BlockID: id, CreatorName: "com.superlogical.terminal", Options: json.RawMessage(`{"shell":"none","command":["false"]}`),
		TerminalState: terminal,
	}}}}
	for _, clean := range []bool{false, false, true} {
		if err := store.Save(records, clean); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(store.blockState(id.String(), "1")); !os.IsNotExist(err) {
		t.Fatalf("first generation retained: %v", err)
	}
	if data, err := os.ReadFile(store.blockState(id.String(), "2")); err != nil || !json.Valid(data) {
		t.Fatalf("generation 2: %s, %v", data, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "snapshot", "snapshot.db-wal")); !os.IsNotExist(err) {
		t.Fatalf("WAL after close: %v", err)
	}
	store = open()
	defer store.Close()
	loaded, err := store.Load()
	if err != nil || len(loaded) != 1 || len(loaded[0].Blocks) != 1 {
		t.Fatalf("load: %v, %v", loaded, err)
	}
	got := loaded[0].Blocks[0]
	if got.TerminalState == nil || got.TerminalState.CWD != terminal.CWD || len(got.Snapshot) != 0 {
		t.Fatalf("restored block: %+v", got)
	}
	var runs string
	err = store.db.rows("SELECT value FROM meta WHERE key='run_count'", func(row []string) error {
		runs = row[0]
		return nil
	})
	if err != nil || runs != "2" {
		t.Fatalf("run count: %q, %v", runs, err)
	}
}
