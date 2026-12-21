package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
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

const maxHostList = 1 << 20

var hostRecordID = regexp.MustCompile(`^host:[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

type hostRecord map[string]json.RawMessage

type hostsListResult struct {
	Hosts []hostRecord `json:"hosts"`
	Hash  string       `json:"hash"`
}

type hostsPutInput struct {
	Host hostRecord `json:"host"`
}

type hostsPutResult struct {
	Host hostRecord `json:"host"`
	Hash string     `json:"hash"`
}

type hostsRemoveInput struct {
	ID string `json:"id"`
}

type hostsRemoveResult struct {
	Removed bool   `json:"removed"`
	Hash    string `json:"hash"`
}

type hostsChanged struct {
	Type    string `json:"type"`
	Payload struct {
		Hash string `json:"hash"`
	} `json:"payload"`
}

type hostListError struct {
	code apitypes.ErrorCode
	err  error
}

func (e *hostListError) Error() string                 { return e.err.Error() }
func (e *hostListError) Unwrap() error                 { return e.err }
func (e *hostListError) ErrorCode() apitypes.ErrorCode { return e.code }

func hostsError(code apitypes.ErrorCode, err error) error {
	return &hostListError{code: code, err: err}
}

func (s *Server) registerHosts() {
	register := func(name string, next apiHandler, ordered bool) {
		h := describedHandler{name: name, next: next}
		s.router.methods[name] = apiMethod{handler: h.ServeAPI, ordered: ordered, describe: h.MethodDesc}
	}
	register("hosts.list", typedHandler(s.hostsList), false)
	register("hosts.put", typedHandler(s.hostsPut), true)
	register("hosts.remove", typedHandler(s.hostsRemove), true)
}

type describedHandler struct {
	name string
	next apiHandler
}

func (h describedHandler) ServeAPI(ctx context.Context, raw json.RawMessage) (any, error) {
	return h.next(ctx, raw)
}

func (h describedHandler) MethodDesc() HelpMethod { return methodDescription(h.name, false) }

func (s *Server) hostsList(_ context.Context, _ struct{}) (hostsListResult, error) {
	s.hostsWriteMu.Lock()
	defer s.hostsWriteMu.Unlock()
	hosts, err := s.readHostList()
	if err != nil {
		return hostsListResult{}, err
	}
	_, hash, err := encodeHostList(hosts)
	return hostsListResult{Hosts: hosts, Hash: hash}, err
}

func hostField(record hostRecord, name string) string {
	var value string
	_ = json.Unmarshal(record[name], &value)
	return value
}

// ? The fixture recognizes network endpoints but does not run Spot's endpoint parser or probe.
func hostEndpointValid(endpoint string) bool {
	if endpoint == "" || strings.ContainsFunc(endpoint, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return false
	}
	if strings.Contains(endpoint, "://") {
		if id, ok := strings.CutPrefix(endpoint, "pair://"); ok {
			_, err := hex.DecodeString(id)
			return len(id) == 32 && err == nil && strings.ToLower(id) == id
		}
		u, err := url.Parse(endpoint)
		return err == nil && u.Hostname() != "" && u.User == nil && slices.Contains([]string{"http", "https", "ws", "wss", "ssh"}, u.Scheme)
	}
	return !strings.ContainsAny(endpoint, "/\\")
}

func (s *Server) hostsPut(_ context.Context, in hostsPutInput) (hostsPutResult, error) {
	host := in.Host
	label := hostField(host, "label")
	if label == "" || strings.TrimSpace(label) != label || strings.ContainsFunc(label, unicode.IsControl) || utf8.RuneCountInString(label) > 64 {
		return hostsPutResult{}, hostsError("bad_request", errors.New("invalid host label"))
	}
	var endpoints []string
	if json.Unmarshal(host["endpoints"], &endpoints) != nil || len(endpoints) == 0 {
		return hostsPutResult{}, hostsError("bad_request", errors.New("invalid host endpoints"))
	}
	for _, endpoint := range endpoints {
		if !hostEndpointValid(endpoint) {
			return hostsPutResult{}, hostsError("bad_request", errors.New("invalid host endpoint"))
		}
	}
	for _, field := range []string{"icon", "host_id", "added_from"} {
		if value, ok := host[field]; ok && (len(value) == 0 || value[0] != '"') {
			return hostsPutResult{}, hostsError("bad_request", errors.New("invalid "+field))
		}
	}
	id := hostField(host, "id")
	if _, ok := host["id"]; !ok {
		id = "host:" + strings.TrimPrefix(apitypes.NewSessionID().String(), "session:")
	}
	if !hostRecordID.MatchString(id) {
		return hostsPutResult{}, hostsError("bad_request", errors.New("invalid host id"))
	}
	id = strings.ToLower(id)
	host["id"], _ = json.Marshal(id)
	delete(host, "source")
	delete(host, "updated_at")
	hash, err := s.updateHostList(func(items []hostRecord) ([]hostRecord, bool, error) {
		index := -1
		for i, other := range items {
			if strings.EqualFold(hostField(other, "id"), id) {
				index = i
				continue
			}
			if strings.EqualFold(hostField(other, "label"), label) {
				return nil, false, hostsError("conflict", errors.New("host label already exists: "+label))
			}
		}
		if index >= 0 {
			old := items[index]
			if ts, ok := old["updated_at"]; ok {
				host["updated_at"] = ts
			}
			before, _ := json.Marshal(old)
			after, _ := json.Marshal(host)
			if bytes.Equal(before, after) {
				host = old
				return items, false, nil
			}
		}
		host["updated_at"], _ = json.Marshal(time.Now().UTC())
		if index >= 0 {
			items[index] = host
		} else {
			items = append(items, host)
		}
		return items, true, nil
	})
	if err != nil {
		return hostsPutResult{}, err
	}
	return hostsPutResult{Host: host, Hash: hash}, nil
}

func (s *Server) hostsRemove(_ context.Context, in hostsRemoveInput) (hostsRemoveResult, error) {
	if in.ID != "" && !hostRecordID.MatchString(in.ID) {
		return hostsRemoveResult{}, hostsError("bad_request", errors.New("invalid host id"))
	}
	removed := false
	hash, err := s.updateHostList(func(items []hostRecord) ([]hostRecord, bool, error) {
		index := slices.IndexFunc(items, func(item hostRecord) bool { return strings.EqualFold(hostField(item, "id"), in.ID) })
		if index < 0 {
			return items, false, nil
		}
		removed = true
		return slices.Delete(items, index, index+1), true, nil
	})
	if err != nil {
		return hostsRemoveResult{}, err
	}
	return hostsRemoveResult{Removed: removed, Hash: hash}, nil
}

// ? The clean store writes an explicit JSON file rather than Spot's overlay.
func (s *Server) updateHostList(edit func([]hostRecord) ([]hostRecord, bool, error)) (string, error) {
	if s.hostsPath == "" {
		return "", hostsError("not_supported", errors.New("no host store configured"))
	}
	s.hostsWriteMu.Lock()
	defer s.hostsWriteMu.Unlock()
	items, err := s.readHostList()
	if err != nil {
		return "", err
	}
	items, changed, err := edit(items)
	if err != nil {
		return "", err
	}
	data, hash, err := encodeHostList(items)
	if err != nil || !changed {
		return hash, err
	}
	if len(data) > maxHostList {
		return "", hostsError("too_large", errors.New("host list exceeds 1 MiB"))
	}
	if err := writeHostList(s.hostsPath, data); err != nil {
		return "", err
	}
	s.reportHostsChangedLocked(hash)
	return hash, nil
}

func (s *Server) reportHostsChangedLocked(hash string) {
	if hash == s.hostsHash {
		return
	}
	s.hostsHash = hash
	ev := hostsChanged{Type: "hosts_changed"}
	ev.Payload.Hash = hash
	s.emitEvent(ev)
}

func (s *Server) readHostList() ([]hostRecord, error) {
	empty := []hostRecord{}
	if s.hostsPath == "" {
		return empty, nil
	}
	file, err := os.Open(s.hostsPath)
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, maxHostList+1))
	if err != nil {
		return nil, err
	}
	var items []hostRecord
	if len(body) > maxHostList || json.Unmarshal(body, &items) != nil || items == nil {
		return nil, hostsError("conflict", errors.New("invalid host list"))
	}
	ids := make(map[string]bool, len(items))
	for _, host := range items {
		id := strings.ToLower(hostField(host, "id"))
		if !hostRecordID.MatchString(id) || ids[id] {
			return nil, hostsError("conflict", errors.New("invalid host list IDs"))
		}
		ids[id] = true
	}
	return items, nil
}

func encodeHostList(items []hostRecord) ([]byte, string, error) {
	if items == nil {
		items = []hostRecord{}
	}
	data, err := json.Marshal(items)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:]), nil
}

func writeHostList(path string, body []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".spot-hosts-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(body)
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

type hostsNotifier struct {
	exited   chan struct{}
	cancel   func()
	stopOnce sync.Once
}

// ? Poll the clean file store instead of the native file watcher.
func (s *Server) startHostsNotifier() *hostsNotifier {
	if s.hostsPath == "" {
		return nil
	}
	if items, err := s.readHostList(); err == nil {
		_, s.hostsHash, _ = encodeHostList(items)
	}
	ctx, cancel := context.WithCancel(context.Background())
	n := &hostsNotifier{exited: make(chan struct{}), cancel: cancel}
	go func() {
		defer close(n.exited)
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.hostsWriteMu.Lock()
				if items, err := s.readHostList(); err == nil {
					if _, hash, err := encodeHostList(items); err == nil {
						s.reportHostsChangedLocked(hash)
					}
				}
				s.hostsWriteMu.Unlock()
			}
		}
	}()
	return n
}

func (n *hostsNotifier) stop() {
	n.stopOnce.Do(n.cancel)
	<-n.exited
}
