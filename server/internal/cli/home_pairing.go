package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

type pairedHostChange struct {
	Host hostRecord `json:"host,omitempty"`
	ID   string     `json:"id"`
}

func pairedHostChangesDir(root string, home homeJSONRecord) string {
	hash := sha256.Sum256([]byte(home.Endpoint + "\x00" + home.HostID))
	return filepath.Join(root, "pairing", "home", hex.EncodeToString(hash[:]))
}

func (t *endpoint) syncPairedHost(cmd *cobra.Command, root string, host hostRecord, remove bool) error {
	home, err := t.homeConnectConfig()
	if err != nil {
		return t.homeError(err)
	}
	if home.Endpoint == "" || t.server != "" {
		return nil
	}
	id := host.field("id")
	if len(id) != 32 {
		return errors.New("invalid paired host ID")
	}
	if _, err := hex.DecodeString(id); err != nil {
		return errors.New("invalid paired host ID")
	}
	change := pairedHostChange{ID: "host:" + id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]}
	if !remove {
		change.Host = hostRecord{}
		for _, field := range []string{"label", "endpoints", "icon", "added_from"} {
			if value := host[field]; len(value) != 0 {
				change.Host[field] = value
			}
		}
		change.Host.set("id", change.ID)
	}
	dir := pairedHostChangesDir(root, home)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".change-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := errors.Join(json.NewEncoder(file).Encode(change), file.Close()); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), filepath.Join(dir, id+".json")); err != nil {
		return err
	}
	target := *t
	target.server = home.Endpoint
	if err := target.replayPairedHosts(cmd, root, home); err != nil {
		if !errors.Is(err, errHomeUnreachable) {
			return err
		}
		label := home.Label
		if label == "" {
			label = "home"
		}
		_, err := fmt.Fprintf(cmd.ErrOrStderr(), "%s is not reachable, so this machine holds the change. It will be sent to %s the next time spot hosts can reach it.\n", label, label)
		return err
	}
	return nil
}

func (t *endpoint) replayPairedHosts(cmd *cobra.Command, root string, home homeJSONRecord) error {
	dir := pairedHostChangesDir(root, home)
	files, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, file := range files {
		if file.IsDir() || !strings.HasSuffix(file.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, file.Name())
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		var change pairedHostChange
		if err := json.Unmarshal(data, &change); err != nil {
			return err
		}
		method := "hosts.put"
		if change.Host == nil {
			method = "hosts.remove"
		}
		var payload any = map[string]hostRecord{"host": change.Host}
		if change.Host == nil {
			payload = map[string]string{"id": change.ID}
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		if _, err := t.callHostsStore(cmd, home, method, raw); err != nil {
			return err
		}
		current, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if string(current) == string(data) {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}
