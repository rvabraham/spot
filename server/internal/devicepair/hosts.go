package devicepair

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

type Host struct {
	Label string
	ID    string
	Icon  string
}

func (h Host) Endpoint() string { return "pair://" + h.ID }

func (p peerFile) host() Host {
	hash := sha256.Sum256([]byte(p.Key.Public().String()))
	return Host{Label: p.Label, ID: hex.EncodeToString(hash[:16]), Icon: p.Icon}
}

func ListHosts(root string) ([]Host, error) {
	dir := filepath.Join(root, "pairing", "hosts")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var hosts []Host
	for _, entry := range entries {
		if len(entry.Name()) != 69 || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		var saved peerFile
		if err := readPrivate(path, &saved); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, err
		}
		if validLabel(saved.Label) && peerPath(root, saved.Label) == path && !saved.Key.IsZero() {
			hosts = append(hosts, saved.host())
		}
	}
	return hosts, nil
}

func LookupEndpoint(root, endpoint string) (Peer, error) {
	hosts, err := ListHosts(root)
	if err != nil {
		return Peer{}, err
	}
	for _, h := range hosts {
		if h.Endpoint() == endpoint {
			return Lookup(root, h.Label)
		}
	}
	return Peer{}, os.ErrNotExist
}

func EditHost(root, selector, label string, icon *string) error {
	if !validLabel(selector) || !validLabel(label) {
		return errors.New("invalid host label")
	}
	old, next := peerPath(root, selector), peerPath(root, label)
	var saved peerFile
	if err := readPrivate(old, &saved); err != nil {
		return err
	}
	if old != next {
		if _, err := os.Lstat(next); err == nil {
			return errors.New("host label already exists")
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	saved.Label = label
	if icon != nil {
		saved.Icon = *icon
	}
	if err := writePrivate(next, &saved); err != nil {
		return err
	}
	if old != next {
		return os.Remove(old)
	}
	return nil
}

func RemoveHost(root, label string) error {
	if !validLabel(label) {
		return errors.New("invalid host label")
	}
	return os.Remove(peerPath(root, label))
}
