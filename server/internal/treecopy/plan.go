package treecopy

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
)

type Totals struct {
	Roots, Entries int
	Size           int64
}

type entry struct {
	source string
	info   fs.FileInfo
	header tar.Header
}

type Plan struct {
	entries []entry
	totals  Totals
}

func (p *Plan) Totals() Totals { return p.totals }

func NewPlan(ctx context.Context, root, name string, recursive bool) (*Plan, error) {
	p := new(Plan)
	if err := p.Add(ctx, root, name, recursive); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *Plan) Add(ctx context.Context, root, name string, recursive bool) error {
	var entries []entry
	totals := p.totals
	err := filepath.WalkDir(root, func(source string, ent fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := ent.Info()
		if err != nil {
			return err
		}
		var link string
		switch {
		case info.IsDir():
			if !recursive {
				return fmt.Errorf("download directory requires recursive mode: %s", source)
			}
		case info.Mode().IsRegular():
			if info.Size() == 0 {
				if err := checkEmpty(source); err != nil {
					return err
				}
			}
			if info.Size() > math.MaxInt64-totals.Size {
				return errors.New("download size overflow")
			}
			totals.Size += info.Size()
		case info.Mode()&os.ModeSymlink != 0:
			link, err = os.Readlink(source)
			if err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported download entry: %s", source)
		}
		relative, err := filepath.Rel(root, source)
		if err != nil {
			return err
		}
		header, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		header.Name = path.Join(name, filepath.ToSlash(relative))
		if info.IsDir() {
			header.Name += "/"
		}
		entries = append(entries, entry{source, info, *header})
		totals.Entries++
		return nil
	})
	if err != nil {
		return err
	}
	totals.Roots++
	p.totals = totals
	p.entries = append(p.entries, entries...)
	return nil
}

func checkEmpty(source string) error {
	file, err := os.Open(source)
	if err != nil {
		return osError(err)
	}
	defer file.Close()
	var sample [1]byte
	n, err := file.Read(sample[:])
	if n == 0 && err == io.EOF {
		return nil
	}
	if err != nil && err != io.EOF {
		return osError(err)
	}
	info, err := file.Stat()
	if err != nil {
		return osError(err)
	}
	if info.Size() != 0 {
		return errf(source, "download source changed")
	}
	return errf(source, "zero-size source returned data")
}

func Pack(ctx context.Context, plan *Plan, dst io.Writer) error {
	tw := tar.NewWriter(dst)
	for _, entry := range plan.entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := packFile(ctx, tw, entry); err != nil {
			return err
		}
	}
	return tw.Close()
}

func packFile(ctx context.Context, tw *tar.Writer, e entry) error {
	info, err := os.Lstat(e.source)
	if err != nil {
		return err
	}
	if !os.SameFile(e.info, info) || e.info.Mode() != info.Mode() {
		return fmt.Errorf("download source changed: %s", e.source)
	}
	if !info.Mode().IsRegular() {
		return tw.WriteHeader(&e.header)
	}
	f, err := os.Open(e.source)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err = f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(e.info, info) || info.Size() != e.header.Size || !info.ModTime().Equal(e.info.ModTime()) {
		return fmt.Errorf("download source changed: %s", e.source)
	}
	if err := tw.WriteHeader(&e.header); err != nil {
		return err
	}
	_, err = io.CopyN(tw, contextReader{ctx, f}, e.header.Size)
	return err
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(data []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(data)
}
