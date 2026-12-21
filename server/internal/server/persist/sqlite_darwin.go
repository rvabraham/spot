package persist

import (
	"fmt"
	"sync"

	"github.com/ebitengine/purego"
)

var sqlite = sync.OnceValues(func() (*sqliteAPI, error) {
	lib, err := purego.Dlopen("/usr/lib/libsqlite3.dylib", purego.RTLD_LOCAL|purego.RTLD_LAZY)
	if err != nil {
		return nil, err
	}
	a := new(sqliteAPI)
	purego.RegisterLibFunc(&a.open, lib, "sqlite3_open")
	purego.RegisterLibFunc(&a.close, lib, "sqlite3_close")
	purego.RegisterLibFunc(&a.exec, lib, "sqlite3_exec")
	purego.RegisterLibFunc(&a.errmsg, lib, "sqlite3_errmsg")
	purego.RegisterLibFunc(&a.prepare, lib, "sqlite3_prepare_v2")
	purego.RegisterLibFunc(&a.finalize, lib, "sqlite3_finalize")
	purego.RegisterLibFunc(&a.step, lib, "sqlite3_step")
	purego.RegisterLibFunc(&a.columns, lib, "sqlite3_column_count")
	purego.RegisterLibFunc(&a.text, lib, "sqlite3_column_text")
	purego.RegisterLibFunc(&a.control, lib, "sqlite3_file_control")
	return a, nil
})

type sqliteAPI struct {
	open     func(string, *uintptr) int32
	close    func(uintptr) int32
	exec     func(uintptr, string, uintptr, uintptr, uintptr) int32
	errmsg   func(uintptr) string
	prepare  func(uintptr, string, int32, *uintptr, uintptr) int32
	finalize func(uintptr) int32
	step     func(uintptr) int32
	columns  func(uintptr) int32
	text     func(uintptr, int32) string
	control  func(uintptr, string, int32, *int32) int32
}

type sqliteDB struct {
	*sqliteAPI
	db uintptr
}

func (db sqliteDB) run(sql string) error {
	if db.exec(db.db, sql, 0, 0, 0) != 0 {
		return fmt.Errorf("snapshot SQLite: %s", db.errmsg(db.db))
	}
	return nil
}

func (db sqliteDB) rows(sql string, read func([]string) error) error {
	var stmt uintptr
	if db.prepare(db.db, sql, -1, &stmt, 0) != 0 {
		return fmt.Errorf("snapshot SQLite: %s", db.errmsg(db.db))
	}
	defer db.finalize(stmt)
	for {
		switch db.step(stmt) {
		case 100: // SQLITE_ROW
			fields := make([]string, db.columns(stmt))
			for i := range fields {
				fields[i] = db.text(stmt, int32(i))
			}
			if err := read(fields); err != nil {
				return err
			}
		case 101: // SQLITE_DONE
			return nil
		default:
			return fmt.Errorf("snapshot SQLite: %s", db.errmsg(db.db))
		}
	}
}
