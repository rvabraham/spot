package http

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const pluginSnapshotMagic = "SPOTPLUG1\n"
const pluginSnapshotLimit = 64 << 20

func IsPluginSnapshot(data []byte) bool {
	return bytes.HasPrefix(data, []byte(pluginSnapshotMagic))
}

func packPluginSnapshot(dir string) ([]byte, error) {
	var data bytes.Buffer
	data.WriteString(pluginSnapshotMagic)
	tw := tar.NewWriter(&data)
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == dir {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return errors.New("plugin snapshots support regular files and directories only")
		}
		if info.Size() > int64(pluginSnapshotLimit-data.Len()-2048) {
			return errors.New("plugin snapshot exceeds record limit")
		}
		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		header.Name = filepath.ToSlash(rel)
		if err := tw.WriteHeader(header); err != nil || !info.Mode().IsRegular() {
			return err
		}
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		_, err = io.CopyN(tw, file, info.Size())
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if data.Len() > pluginSnapshotLimit {
		return nil, errors.New("plugin snapshot exceeds record limit")
	}
	return data.Bytes(), nil
}

func unpackPluginSnapshot(scratch string, data []byte) (string, error) {
	if len(data) == 0 {
		return "", nil
	}
	if !IsPluginSnapshot(data) || len(data) > pluginSnapshotLimit {
		return "", errors.New("invalid plugin snapshot")
	}
	tr := tar.NewReader(bytes.NewReader(data[len(pluginSnapshotMagic):]))
	dir, err := os.MkdirTemp(scratch, "restore-")
	if err != nil {
		return "", err
	}
	if err := extractPluginSnapshot(tr, dir); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

func extractPluginSnapshot(tr *tar.Reader, dir string) error {
	for {
		header, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(header.Name, "/")
		if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\:") {
			return errors.New("invalid plugin snapshot path")
		}
		path := filepath.Join(dir, filepath.FromSlash(name))
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(path, 0700); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				return err
			}
			file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			_, err = io.Copy(file, tr)
			closeErr := file.Close()
			if err != nil {
				return err
			}
			if closeErr != nil {
				return closeErr
			}
		default:
			return errors.New("invalid plugin snapshot entry")
		}
	}
}
