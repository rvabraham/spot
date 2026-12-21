package filesystem

import (
	"errors"
	"fmt"
	"os"
)

type Creator struct {
	JournalDir string
}

type Options struct {
	WorkingDir string `json:"working_dir"`
}

// ? Fixture descriptors contain only the fields needed to identify the creator.
type CreatorDescription struct {
	Name, Title string
}

func (Creator) Describe() CreatorDescription {
	return CreatorDescription{Name: "com.superlogical.fs", Title: "Filesystem"}
}

func (Creator) Flavors() map[string]Options { return map[string]Options{"default": {}} }

func (Creator) DescribeAPI() []string {
	return []string{"download_begin", "upload_begin"}
}

func (c Creator) Create(options Options) (*Block, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("finding the home directory: %w", err)
	}
	dir := home
	if options.WorkingDir != "" {
		dir, err = resolvePath(options.WorkingDir, home)
		if err != nil {
			return nil, fmt.Errorf("working_dir: %w", err)
		}
	}
	journal, err := openJournal(c.JournalDir)
	if err != nil {
		return nil, err
	}
	return &Block{workingDir: dir, journal: journal}, nil
}

func (Creator) Restore() (*Block, error) { return nil, errors.New("fs blocks are not restored") }
