package server

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestHostStoreRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hosts.json")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	s := NewConfig(Config{HostsPath: path})
	defer s.Close()
	stream, err := s.NewStream(ctx, StreamPrincipal{ClientID: "client:hosts"})
	if err != nil {
		t.Fatal(err)
	}
	call := func(s *Server, method, body string) any {
		t.Helper()
		result, err := s.ServeAPI(ctx, Request{Method: method, Payload: json.RawMessage(body)})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	added := call(s, "hosts.put", `{"host":{"label":"Home","endpoints":["https://home.example"],"future":42}}`).(hostsPutResult)
	ev, err := stream.nextEvent(ctx)
	if err != nil || ev.Kind != "hosts_changed" {
		t.Fatalf("event = %+v, %v", ev, err)
	}
	var change hostsChanged
	if err := json.Unmarshal(ev.Payload, &change); err != nil || change.Payload.Hash != added.Hash {
		t.Fatalf("event hash = %+v, %v", change, err)
	}
	reopened := NewConfig(Config{HostsPath: path})
	defer reopened.Close()
	list := call(reopened, "hosts.list", "{}").(hostsListResult)
	if list.Hash != added.Hash || len(list.Hosts) != 1 || string(list.Hosts[0]["future"]) != "42" {
		t.Fatalf("reopened hosts = %+v", list)
	}
	existing, _ := json.Marshal(hostsPutInput{Host: list.Hosts[0]})
	same := call(s, "hosts.put", string(existing)).(hostsPutResult)
	if same.Hash != added.Hash || stream.LastEventSequence() != ev.Seq {
		t.Fatalf("no-op put = %+v, sequence = %d", same, stream.LastEventSequence())
	}
	removed := call(reopened, "hosts.remove", `{"id":`+string(added.Host["id"])+`}`).(hostsRemoveResult)
	if !removed.Removed || removed.Hash == added.Hash {
		t.Fatalf("remove = %+v", removed)
	}
	if list := call(s, "hosts.list", "{}").(hostsListResult); len(list.Hosts) != 0 || list.Hash != removed.Hash {
		t.Fatalf("final hosts = %+v", list)
	}
	ev, err = stream.nextEvent(ctx)
	if err != nil || ev.Kind != "hosts_changed" {
		t.Fatalf("external event = %+v, %v", ev, err)
	}
	if err := json.Unmarshal(ev.Payload, &change); err != nil || change.Payload.Hash != removed.Hash {
		t.Fatalf("external hash = %+v, %v", change, err)
	}
	unconfigured := NewConfig(Config{})
	defer unconfigured.Close()
	_, err = unconfigured.ServeAPI(ctx, Request{Method: "hosts.remove", Payload: json.RawMessage("{}")})
	var unsupported *hostListError
	if !errors.As(err, &unsupported) || unsupported.ErrorCode() != "not_supported" {
		t.Fatalf("unconfigured remove = %v", err)
	}
}
