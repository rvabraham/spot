package persist

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/rvabraham/spot/server/internal/session"
)

// ? The fixture uses one atomically replaced JSON file, not Spot's native store.
type FixtureStore struct {
	dir  string
	lock *os.File
}

func OpenFixtureStore(dir string) (*FixtureStore, error) {
	lock, err := lockFixtureStore(dir)
	if err != nil {
		return nil, err
	}
	return &FixtureStore{dir: dir, lock: lock}, nil
}

func (s *FixtureStore) Close() error { return s.lock.Close() }

func (s *FixtureStore) Discard() (bool, error) {
	err := os.Remove(filepath.Join(s.dir, "sessions.json"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (s *FixtureStore) Load() ([]*session.Record, error) {
	data, err := os.ReadFile(filepath.Join(s.dir, "sessions.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var raw []json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("read saved session list: %w", err)
	}
	records := make([]*session.Record, 0, len(raw))
	for _, item := range raw {
		record, err := session.DecodeRecord(item)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, nil
}

func (s *FixtureStore) Save(records []session.Record, _ bool) error {
	file, err := os.CreateTemp(s.dir, ".sessions-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := json.NewEncoder(file).Encode(records); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(s.dir, "sessions.json"))
}
