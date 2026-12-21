package http

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type fixtureHosts struct {
	mu    sync.Mutex
	items []map[string]json.RawMessage
}

var hostRecordID = regexp.MustCompile(`^host:[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func hostField(item map[string]json.RawMessage, key string) string {
	var value string
	_ = json.Unmarshal(item[key], &value)
	return value
}

func hostHash(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func ValidHostEndpoint(endpoint string) bool {
	if endpoint == "" || strings.ContainsFunc(endpoint, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return false
	}
	if strings.Contains(endpoint, "://") {
		if id, ok := strings.CutPrefix(endpoint, "pair://"); ok {
			_, err := hex.DecodeString(id)
			return len(id) == 32 && err == nil && strings.ToLower(id) == id
		}
		u, err := url.Parse(endpoint)
		if err == nil && u.Scheme == "unix" {
			return u.Host == "" && u.User == nil && filepath.IsAbs(u.Path) && u.RawQuery == "" && u.Fragment == ""
		}
		return err == nil && u.Hostname() != "" && u.User == nil && slices.Contains([]string{"http", "https", "ws", "wss", "ssh"}, u.Scheme)
	}
	return filepath.IsAbs(endpoint) || !strings.ContainsAny(endpoint, "/\\")
}

func (h *fixtureHosts) list(_ context.Context, _ struct{}) (any, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	items := append([]map[string]json.RawMessage{}, h.items...)
	data, _ := json.Marshal(items)
	return map[string]any{"hosts": items, "hash": hostHash(data)}, nil
}

// ? The fixture stores host records in memory, without Lua declarations or home synchronization.
func (s *SessionControl) putHost(_ context.Context, args struct {
	Host map[string]json.RawMessage `json:"host"`
}) (any, error) {
	host := args.Host
	label := hostField(host, "label")
	if label == "" || strings.TrimSpace(label) != label || strings.ContainsFunc(label, unicode.IsControl) || utf8.RuneCountInString(label) > 64 {
		return nil, errors.New("bad_request: invalid host label")
	}
	var endpoints []string
	if json.Unmarshal(host["endpoints"], &endpoints) != nil || len(endpoints) == 0 || slices.ContainsFunc(endpoints, func(e string) bool { return !ValidHostEndpoint(e) }) {
		return nil, errors.New("bad_request: invalid host endpoints")
	}
	for _, key := range []string{"icon", "host_id", "added_from"} {
		if value, ok := host[key]; ok && (len(value) == 0 || value[0] != '"') {
			return nil, errors.New("bad_request: invalid " + key)
		}
	}
	id := hostField(host, "id")
	if _, set := host["id"]; !set {
		id = "host:" + strings.TrimPrefix(apitypes.NewSessionID().String(), "session:")
	}
	if !hostRecordID.MatchString(id) {
		return nil, errors.New("bad_request: invalid host id")
	}
	id = strings.ToLower(id)
	host["id"], _ = json.Marshal(id)
	delete(host, "updated_at")
	delete(host, "source")
	h := &s.hosts
	h.mu.Lock()
	defer h.mu.Unlock()
	index := -1
	for i, old := range h.items {
		if hostField(old, "id") == id {
			index = i
		} else if strings.EqualFold(hostField(old, "label"), label) {
			return nil, errors.New("conflict: host label already exists: " + label)
		}
	}
	if index >= 0 {
		old := h.items[index]
		// Compare canonical JSON while ignoring the server-generated timestamp.
		host["updated_at"] = old["updated_at"]
		a, _ := json.Marshal(old)
		b, _ := json.Marshal(host)
		if bytes.Equal(a, b) {
			body, _ := json.Marshal(h.items)
			return map[string]any{"host": old, "hash": hostHash(body)}, nil
		}
	}
	host["updated_at"], _ = json.Marshal(time.Now().UTC())
	items := slices.Clone(h.items)
	if index < 0 {
		items = append(items, host)
	} else {
		items[index] = host
	}
	data, _ := json.Marshal(items)
	if len(data) > 1<<20 {
		return nil, errors.New("too_large: host list exceeds 1 MiB")
	}
	h.items = items
	hash := hostHash(data)
	_, _ = s.events.Publish("hosts_changed", map[string]string{"hash": hash})
	return map[string]any{"host": host, "hash": hash}, nil
}

func (s *SessionControl) removeHost(_ context.Context, args struct {
	ID string `json:"id"`
}) (any, error) {
	if args.ID != "" && !hostRecordID.MatchString(args.ID) {
		return nil, errors.New("bad_request: invalid host id")
	}
	h := &s.hosts
	h.mu.Lock()
	defer h.mu.Unlock()
	index := slices.IndexFunc(h.items, func(item map[string]json.RawMessage) bool { return strings.EqualFold(hostField(item, "id"), args.ID) })
	removed := index >= 0
	if removed {
		h.items = slices.Delete(h.items, index, index+1)
	}
	data, _ := json.Marshal(append([]map[string]json.RawMessage{}, h.items...))
	hash := hostHash(data)
	if removed {
		_, _ = s.events.Publish("hosts_changed", map[string]string{"hash": hash})
	}
	return map[string]any{"removed": removed, "hash": hash}, nil
}
