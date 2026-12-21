package treecopy

import (
	"archive/tar"
	"context"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

type copyDirectoryMetadata struct {
	name string
	mode fs.FileMode
	time time.Time
}

type symlink struct{ target, name string }

func cleanName(name string) (string, bool) {
	name = strings.TrimSuffix(name, "/")
	return name, name != "." && fs.ValidPath(name) && !strings.ContainsRune(name, '\\') && filepath.IsLocal(filepath.FromSlash(name))
}

// ? Tree transfers stage one root and do not merge or replace existing entries.
func Extract(ctx context.Context, tr *tar.Reader, stream io.Reader, root *tar.Header, dst string, expected *Totals) error {
	name, valid := cleanName(root.Name)
	if root.Typeflag != tar.TypeDir || !valid || strings.ContainsRune(name, '/') {
		return errors.New("invalid download root")
	}
	dst = ResolveDest(dst, name)
	stage, err := NewStaging(filepath.Dir(dst))
	if err != nil {
		return err
	}
	defer stage.Close()
	tree := filepath.Join(stage.path, name)
	dirs := []copyDirectoryMetadata{{tree, fs.FileMode(root.Mode).Perm(), root.ModTime}}
	var links []symlink
	seen := make(map[string]bool)
	totals := Totals{Roots: 1, Entries: 1}
	if err := os.Mkdir(tree, 0700); err != nil {
		return err
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		entry, valid := cleanName(h.Name)
		relative, ok := strings.CutPrefix(entry, name+"/")
		if !valid || !ok || seen[relative] {
			return errf(h.Name, "invalid download path")
		}
		seen[relative] = true
		totals.Entries++
		if expected != nil && totals.Entries > expected.Entries {
			return errors.New("too many upload entries")
		}
		target := filepath.Join(tree, filepath.FromSlash(relative))
		if h.Typeflag == tar.TypeReg {
			if h.Size > math.MaxInt64-totals.Size || expected != nil && h.Size > expected.Size-totals.Size {
				return errors.New("upload size exceeds reservation")
			}
			totals.Size += h.Size
		}
		if err := extractEntry(ctx, target, h, tr, &dirs, &links); err != nil {
			return err
		}
	}
	if expected != nil && totals != *expected {
		return errors.New("upload totals do not match reservation")
	}
	var trailing [1]byte
	if _, err := io.ReadFull(stream, trailing[:]); err != io.EOF {
		return errors.New("expected stream end after tar")
	}
	for _, link := range links {
		if err := os.Symlink(link.target, link.name); err != nil {
			return err
		}
	}
	if err := syncDirs(dirs); err != nil {
		return err
	}
	return stage.Commit(ctx, tree, dst)
}

func extractEntry(ctx context.Context, target string, h *tar.Header, tr io.Reader, dirs *[]copyDirectoryMetadata, links *[]symlink) error {
	if err := mkdirParents(target); err != nil {
		return err
	}
	mode := fs.FileMode(h.Mode).Perm()
	switch h.Typeflag {
	case tar.TypeDir:
		if err := os.Mkdir(target, 0700); err != nil {
			info, statErr := os.Lstat(target)
			if !errors.Is(err, fs.ErrExist) || statErr != nil || !info.IsDir() {
				return osError(err)
			}
		}
		*dirs = append(*dirs, copyDirectoryMetadata{target, mode, h.ModTime})
	case tar.TypeReg:
		return writeFile(ctx, target, tr, mode, h.ModTime)
	case tar.TypeSymlink:
		*links = append(*links, symlink{h.Linkname, target})
	default:
		return errf(h.Name, "unsupported download entry type")
	}
	return nil
}

func mkdirParents(target string) error {
	return osError(os.MkdirAll(filepath.Dir(target), 0700))
}

func writeFile(ctx context.Context, target string, tr io.Reader, mode fs.FileMode, modified time.Time) (err error) {
	file, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return osError(err)
	}
	defer func() { err = errors.Join(err, osError(file.Close())) }()
	if _, err := io.Copy(file, contextReader{ctx, tr}); err != nil {
		return err
	}
	if err := applyCopyMetadata(target, mode, modified); err != nil {
		return osError(err)
	}
	return osError(file.Sync())
}

func syncDirs(dirs []copyDirectoryMetadata) error {
	slices.SortStableFunc(dirs, func(a, b copyDirectoryMetadata) int {
		return strings.Count(b.name, string(filepath.Separator)) - strings.Count(a.name, string(filepath.Separator))
	})
	for _, d := range dirs {
		file, err := os.Open(d.name)
		if err != nil {
			return osError(err)
		}
		if err := applyCopyMetadata(d.name, d.mode, d.time); err != nil {
			file.Close()
			return err
		}
		if err := syncDir(file); err != nil {
			return err
		}
	}
	return nil
}

func syncDirPath(name string) error {
	file, err := os.Open(name)
	if err != nil {
		return osError(err)
	}
	return syncDir(file)
}

func syncDir(file *os.File) (err error) {
	defer file.Close()
	err = file.Sync()
	if errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOTSUP) {
		return nil
	}
	return osError(err)
}

func (stage *Staged) Commit(ctx context.Context, tree, dst string) error {
	if err := stage.check(dst); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := stage.move(tree, dst); err != nil {
		return err
	}
	pass := renamePass{filepath.Dir(tree), filepath.Dir(dst)}
	if err := pass.sync(); err != nil {
		return &partialError{dst, err}
	}
	return nil
}

func (stage *Staged) check(dst string) error {
	if _, err := os.Lstat(dst); err == nil {
		return &os.PathError{Op: "copy", Path: dst, Err: fs.ErrExist}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return osError(err)
	}
	return nil
}

func (stage *Staged) move(tree, dst string) error {
	return osError(os.Rename(tree, dst))
}

type renamePass struct {
	from, to string
}

func (pass renamePass) sync() error {
	return errors.Join(syncDirPath(pass.from), syncDirPath(pass.to))
}

func applyCopyMetadata(name string, mode fs.FileMode, modified time.Time) error {
	if !modified.IsZero() {
		if err := os.Chtimes(name, modified, modified); err != nil {
			return err
		}
	}
	return os.Chmod(name, mode)
}

type Staged struct{ path string }

const stagingPrefix = ".spot-fs-"

func NewStaging(parent string) (*Staged, error) {
	path, err := os.MkdirTemp(parent, stagingPrefix)
	if err != nil {
		return nil, osError(err)
	}
	return &Staged{path: path}, nil
}

func IsStaging(path string) bool {
	return filepath.IsAbs(path) && strings.HasPrefix(filepath.Base(path), stagingPrefix)
}

func (stage *Staged) Close() error { return os.RemoveAll(stage.path) }

func ResolveDest(dst, name string) string {
	if info, err := os.Lstat(dst); err == nil && info.IsDir() {
		return filepath.Join(dst, name)
	}
	return dst
}
