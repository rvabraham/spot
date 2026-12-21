package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	control "github.com/rvabraham/spot/server/internal/server/http"
	"github.com/rvabraham/spot/server/sdk/apitypes"
	"github.com/spf13/cobra"
)

type heldHostRemoval struct {
	ID string `json:"id"`
}

type homeHostsFile struct {
	Version  int               `json:"version"`
	Entries  []hostRecord      `json:"entries,omitempty"`
	Removals []heldHostRemoval `json:"removals,omitempty"`
	Hash     string            `json:"hash,omitempty"`
	Seen     *time.Time        `json:"seen,omitempty"`
}

const homeHostsWaitingFile = "everywhere.waiting.json"
const homeHostsCopyFile = "everywhere.json"

func homeHostsDir(root string, home homeJSONRecord) string {
	id := home.HostID
	if id == "" || !filepath.IsLocal(id) || filepath.Base(id) != id || id == "." {
		hash := sha256.Sum256([]byte(home.Endpoint))
		id = "endpoint-" + hex.EncodeToString(hash[:])
	}
	return filepath.Join(root, "homes", id, "hosts")
}

func readHomeHostsFile(dir, name string) (homeHostsFile, error) {
	file := homeHostsFile{Version: 1}
	data, err := os.ReadFile(filepath.Join(dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return file, nil
	}
	if err != nil {
		return file, err
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return file, err
	}
	if file.Version != 1 {
		return file, fmt.Errorf("unsupported home hosts version %d", file.Version)
	}
	return file, nil
}

func writeHomeHostsFile(dir, name string, content homeHostsFile) error {
	data, err := formatHomeHostsFile(content)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".hosts-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, name))
}

func formatHomeHostsFile(content homeHostsFile) ([]byte, error) {
	var out bytes.Buffer
	fmt.Fprintf(&out, "{\n  \"version\": %d", content.Version)
	writeArray := func(name string, rows [][]byte) {
		if len(rows) != 0 {
			fmt.Fprintf(&out, ",\n  %q: [\n    ", name)
			out.Write(bytes.Join(rows, []byte(",\n    ")))
			out.WriteString("\n  ]")
		}
	}
	entries := make([][]byte, 0, len(content.Entries))
	for _, entry := range content.Entries {
		raw, err := json.Marshal(entry)
		if err != nil {
			return nil, err
		}
		if content.Seen == nil && entry["updated_at"] == nil {
			var ordered bytes.Buffer
			ordered.WriteByte('{')
			remaining := len(entry)
			for _, field := range []string{"id", "label", "endpoints", "icon", "added_from"} {
				if value, ok := entry[field]; ok {
					fmt.Fprintf(&ordered, "%q:%s", field, value)
					if remaining--; remaining > 0 {
						ordered.WriteByte(',')
					}
				}
			}
			if remaining == 0 {
				ordered.WriteByte('}')
				raw = ordered.Bytes()
			}
		}
		entries = append(entries, raw)
	}
	writeArray("entries", entries)
	removals := make([][]byte, 0, len(content.Removals))
	for _, removal := range content.Removals {
		raw, err := json.Marshal(removal)
		if err != nil {
			return nil, err
		}
		removals = append(removals, raw)
	}
	writeArray("removals", removals)
	if content.Hash != "" {
		fmt.Fprintf(&out, ",\n  \"hash\": %q", content.Hash)
	}
	if content.Seen != nil {
		raw, err := json.Marshal(content.Seen)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&out, ",\n  \"seen\": %s", raw)
	}
	out.WriteString("\n}\n")
	return out.Bytes(), nil
}

func (file *homeHostsFile) put(host hostRecord) {
	id := host.field("id")
	file.Removals = slices.DeleteFunc(file.Removals, func(r heldHostRemoval) bool { return r.ID == id })
	index := slices.IndexFunc(file.Entries, func(entry hostRecord) bool { return entry.field("id") == id })
	if index < 0 {
		file.Entries = append(file.Entries, host)
	} else {
		file.Entries[index] = host
	}
}

func (file *homeHostsFile) remove(id string) {
	file.Entries = slices.DeleteFunc(file.Entries, func(entry hostRecord) bool { return entry.field("id") == id })
	if !slices.Contains(file.Removals, heldHostRemoval{ID: id}) {
		file.Removals = append(file.Removals, heldHostRemoval{ID: id})
	}
}

func (t *endpoint) configuredHomeHosts(cmd *cobra.Command, root string, home homeJSONRecord) ([]hostRecord, error) {
	dir := homeHostsDir(root, home)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	lock, err := lockHomeHosts(dir)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	waiting, err := readHomeHostsFile(dir, homeHostsWaitingFile)
	if err != nil {
		return nil, err
	}
	sent := 0
	flush := func(method string, input any) error {
		raw, err := json.Marshal(input)
		if err != nil {
			return err
		}
		_, err = t.callHostsStore(cmd, home, method, raw)
		return err
	}
	for err == nil && len(waiting.Removals) > 0 {
		if err = flush("hosts.remove", waiting.Removals[0]); err != nil {
			break
		}
		waiting.Removals = waiting.Removals[1:]
		sent++
	}
	for err == nil && len(waiting.Entries) > 0 {
		if err = flush("hosts.put", map[string]hostRecord{"host": waiting.Entries[0]}); err != nil {
			break
		}
		waiting.Entries = waiting.Entries[1:]
		sent++
	}
	if sent > 0 {
		if len(waiting.Entries) == 0 && len(waiting.Removals) == 0 {
			if removeErr := os.Remove(filepath.Join(dir, homeHostsWaitingFile)); removeErr != nil {
				return nil, removeErr
			}
		} else if writeErr := writeHomeHostsFile(dir, homeHostsWaitingFile, waiting); writeErr != nil {
			return nil, writeErr
		}
		noun := "changes"
		if sent == 1 {
			noun = "change"
		}
		if _, writeErr := fmt.Fprintf(cmd.ErrOrStderr(), "Sent %d held %s to %s.\n", sent, noun, homeHostLabel(home)); writeErr != nil {
			return nil, writeErr
		}
	}
	if err == nil {
		var raw json.RawMessage
		raw, err = t.callHostsStore(cmd, home, "hosts.list", nil)
		if err == nil {
			var response struct {
				Hosts []hostRecord
				Hash  string
			}
			if err := json.Unmarshal(raw, &response); err != nil {
				return nil, err
			}
			now := time.Now().UTC()
			file := homeHostsFile{Version: 1, Entries: response.Hosts, Hash: response.Hash, Seen: &now}
			return file.Entries, writeHomeHostsFile(dir, homeHostsCopyFile, file)
		}
	}
	if !errors.Is(err, errHomeUnreachable) {
		return nil, err
	}
	copy, err := readHomeHostsFile(dir, homeHostsCopyFile)
	if err != nil {
		return nil, err
	}
	for _, entry := range waiting.Entries {
		copy.put(entry)
	}
	for _, removal := range waiting.Removals {
		copy.remove(removal.ID)
	}
	return copy.Entries, nil
}

func (t *endpoint) holdHomeHost(cmd *cobra.Command, home homeJSONRecord, host hostRecord, remove bool) error {
	root, err := serverStateRoot("")
	if err != nil {
		return err
	}
	dir := homeHostsDir(root, home)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	lock, err := lockHomeHosts(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	waiting, err := readHomeHostsFile(dir, homeHostsWaitingFile)
	if err != nil {
		return err
	}
	id, label := host.field("id"), host.field("label")
	action := fmt.Sprintf("%q", label)
	switch {
	case remove:
		waiting.remove(id)
		action = "the removal of " + action
	default:
		if err := validateHeldHost(host); err != nil {
			return err
		}
		if id == "" {
			host.set("id", "host:"+strings.TrimPrefix(apitypes.NewSessionID().String(), "session:"))
		} else {
			action = "the change to " + action
		}
		copy, err := readHomeHostsFile(dir, homeHostsCopyFile)
		if err != nil {
			return err
		}
		for _, entry := range waiting.Entries {
			copy.put(entry)
		}
		for _, removal := range waiting.Removals {
			copy.remove(removal.ID)
		}
		if slices.ContainsFunc(copy.Entries, func(entry hostRecord) bool {
			return entry.field("id") != id && strings.EqualFold(entry.field("label"), label)
		}) {
			return fmt.Errorf("host label already exists: %s", label)
		}
		waiting.put(host)
	}
	if err := writeHomeHostsFile(dir, homeHostsWaitingFile, waiting); err != nil {
		return err
	}
	name := homeHostLabel(home)
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s is not reachable. Holding %s on this machine. It will be sent to %s the next time spot hosts can reach it.\n", name, action, name)
	return err
}

func homeHostLabel(home homeJSONRecord) string {
	if home.Label != "" {
		return home.Label
	}
	return "home"
}

func validateHeldHost(host hostRecord) error {
	label := host.field("label")
	if label == "" || strings.TrimSpace(label) != label || strings.ContainsFunc(label, unicode.IsControl) || utf8.RuneCountInString(label) > 64 {
		return errors.New("invalid host label")
	}
	var endpoints []string
	if json.Unmarshal(host["endpoints"], &endpoints) != nil || len(endpoints) == 0 ||
		slices.ContainsFunc(endpoints, func(address string) bool { return !control.ValidHostEndpoint(address) }) {
		return errors.New("invalid host endpoints")
	}
	return nil
}
