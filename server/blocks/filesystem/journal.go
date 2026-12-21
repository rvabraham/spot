package filesystem

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ? The fixture records transient staging basenames without following recorded paths.
type journal struct {
	dir string
}

func openJournal(dir string) (*journal, error) {
	if dir == "" {
		return nil, nil
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("transfer journal directory must be private")
	}
	return &journal{dir: dir}, nil
}

func (j *journal) add(stage string) error {
	if j == nil {
		return nil
	}
	name := filepath.Join(j.dir, filepath.Base(stage))
	file, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	return file.Close()
}

func (j *journal) remove(stage string) {
	if j != nil {
		_ = os.Remove(filepath.Join(j.dir, filepath.Base(stage)))
	}
}

func CleanStale(dir string, before time.Time) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	remove := func(entry os.DirEntry) error {
		if !entry.Type().IsRegular() || !strings.HasPrefix(entry.Name(), ".spot-upload-") {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.ModTime().Before(before) {
			return os.Remove(filepath.Join(dir, entry.Name()))
		}
		return nil
	}
	var result error
	for _, entry := range entries {
		result = errors.Join(result, remove(entry))
	}
	return result
}
