package cli

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

var (
	hostIDFormat = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}\n$`)
	ownerFormat  = regexp.MustCompile(`^[0-9a-f]{32}\n$`)
)

func legacyServerHostID() string {
	hostname, _ := os.Hostname()
	home, _ := os.UserHomeDir()
	id := sha256.Sum256([]byte(hostname + "\x00" + home))
	id[6], id[8] = (id[6]&15)|0x80, (id[8]&63)|0x80
	return formatHostID(id[:16])
}

func formatHostID(id []byte) string {
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:16])
}

func persistServerIdentity(root string) (string, error) {
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	if err := requirePrivateDirectory(root); err != nil {
		return "", err
	}
	host, err := readOrCreateIdentity(root, "host-id", hostIDFormat, func(id []byte) string {
		id[6], id[8] = (id[6]&15)|0x40, (id[8]&63)|0x80
		return formatHostID(id)
	})
	if err != nil {
		return "", err
	}
	_, err = readOrCreateIdentity(root, "machine-owner", ownerFormat, hex.EncodeToString)
	return host, err
}

func readOrCreateIdentity(root, name string, format *regexp.Regexp, encode func([]byte) string) (string, error) {
	path := filepath.Join(root, name)
	read := func() (string, error) {
		info, err := os.Lstat(path)
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
			return "", fmt.Errorf("%s must be a regular file with mode 0600", name)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		if !format.Match(data) {
			return "", fmt.Errorf("invalid %s", name)
		}
		return string(data[:len(data)-1]), nil
	}
	if value, err := read(); !errors.Is(err, os.ErrNotExist) {
		return value, err
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(root, "."+name+"-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	value := encode(id[:])
	_, err = file.WriteString(value + "\n")
	if err := errors.Join(err, file.Close()); err != nil {
		return "", err
	}
	if err := os.Link(file.Name(), path); errors.Is(err, os.ErrExist) {
		return read()
	} else if err != nil {
		return "", err
	}
	return value, nil
}
