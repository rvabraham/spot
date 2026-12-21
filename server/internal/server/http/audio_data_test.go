package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCopySpeakerPCM(t *testing.T) {
	mixed := []byte{0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0}
	var dst bytes.Buffer
	src := io.MultiReader(bytes.NewReader(make([]byte, 3840)), bytes.NewReader(mixed),
		bytes.NewReader(make([]byte, 16)), bytes.NewReader(mixed))
	if err := copySpeakerPCM(&dst, src); err != nil || !bytes.Equal(dst.Bytes(), bytes.Repeat(mixed, 2)) {
		t.Fatalf("PCM = %v, %v", dst.Bytes(), err)
	}
}

func TestAudioDataTicket(t *testing.T) {
	store, handler, err := NewSessionControl(func(*http.Request) bool { return true }, audioCreator())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(handler)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	control, err := OpenControl(ctx, srv.URL+"/api/control", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	call := func(method string, args any, out any) error {
		raw, err := json.Marshal(args)
		if err != nil {
			return err
		}
		raw, err = control.Call(ctx, method, raw)
		if err != nil || out == nil {
			return err
		}
		return json.Unmarshal(raw, out)
	}
	var sess sessionTarget
	if err := call("session.create", struct{}{}, &sess); err != nil {
		t.Fatal(err)
	}
	if err := call("session.attach", sess, nil); err != nil {
		t.Fatal(err)
	}
	var block blockTarget
	if err := call("session.new_block", map[string]any{"session_id": sess.SessionID, "flavor": audioCreatorName + ".speaker"}, &block); err != nil {
		t.Fatal(err)
	}
	claim := map[string]any{"session_id": sess.SessionID, "block_ids": []any{block.BlockID}}
	if err := call("session.own_block", claim, nil); err != nil {
		t.Fatal(err)
	}
	request := map[string]any{"session_id": sess.SessionID, "block_id": block.BlockID, "data_ref_id": "audio", "subprotocol": MicrophoneProtocol}
	if err := call("data.connect", request, nil); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("wrong flavor: %v", err)
	}
	request["subprotocol"] = SpeakerProtocol
	var ticket fileTicketResult
	if err := call("data.connect", request, &ticket); err != nil {
		t.Fatal(err)
	}
	stream, err := OpenAudio(ctx, ctx, srv.URL+"/api/data", MicrophoneProtocol, ticket.Ticket, nil)
	if stream != nil {
		stream.Close()
	}
	var reject *dataRejectError
	if !errors.As(err, &reject) {
		t.Fatalf("wrong protocol redemption: %v", err)
	}
	if err := call("session.disown_block", claim, nil); err != nil {
		t.Fatal(err)
	}
	if err := call("data.connect", request, nil); err == nil || !strings.Contains(err.Error(), "does not own") {
		t.Fatalf("ticket without ownership: %v", err)
	}
}
