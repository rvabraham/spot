package http

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFilesystemLocalDrop(t *testing.T) {
	source := filepath.Join(t.TempDir(), "source.txt")
	if err := os.WriteFile(source, []byte("contents"), 0600); err != nil {
		t.Fatal(err)
	}
	b := &filesystemBlock{cwd: t.TempDir()}
	drop := func(path, name string) error {
		raw, err := json.Marshal(blockDropInput{Items: []blockDropItem{{Kind: "file", Path: path, Name: name}}})
		if err != nil {
			t.Fatal(err)
		}
		_, err = b.drop(context.Background(), raw)
		return err
	}
	if err := drop(source, "../outside"); err == nil {
		t.Fatal("accepted a path as the item name")
	}
	if err := drop(source, "copied.txt"); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(b.cwd, "copied.txt")
	if value, err := os.ReadFile(destination); err != nil || string(value) != "contents" {
		t.Fatalf("copied data = %q, %v", value, err)
	}
	if err := drop(source, "copied.txt"); err == nil {
		t.Fatal("overwrote an existing file")
	}
	if err := drop(destination, "renamed.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(b.cwd, "renamed.txt")); !os.IsNotExist(err) {
		t.Fatalf("same-directory drop created another file: %v", err)
	}
}

func TestPreviewDragDropData(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "note.txt"), []byte("remote drop"), 0600); err != nil {
		t.Fatal(err)
	}
	store, handler, err := NewSessionControlRevision(func(*http.Request) bool { return true }, PreviewRevision, FilesystemCreator(src))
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
	call := func(method string, req any, out any) {
		t.Helper()
		raw, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		payload, err := control.Call(ctx, method, raw)
		if err != nil {
			t.Fatal(method, err)
		}
		if out != nil {
			if err := json.Unmarshal(payload, out); err != nil {
				t.Fatal(err)
			}
		}
	}
	var sess sessionTarget
	call("session.create", struct{}{}, &sess)
	call("session.attach", sess, nil)
	var window newWindowResult
	call("session.new_window", map[string]any{"session_id": sess.SessionID, "layout": map[string]any{
		"block": map[string]any{"flavor": "com.superlogical.fs.browser", "options": map[string]string{"working_dir": src}},
	}}, &window)
	var dest blockTarget
	call("session.new_block", map[string]any{"session_id": sess.SessionID, "flavor": "com.superlogical.fs.browser",
		"options": map[string]string{"working_dir": dst}}, &dest)
	var drag dragResult
	call("com.superlogical.fs.drag", map[string]any{"session_id": sess.SessionID, "block_id": window.BlockIDs[0],
		"args": map[string]any{"at": map[string]int{"x": 3, "y": 1}}}, &drag)
	if len(drag.Items) != 1 || drag.Items[0].Name != "note.txt" || drag.Items[0].Size == nil || *drag.Items[0].Size != 11 {
		t.Fatalf("drag = %+v", drag)
	}
	var drop dropResult
	call("com.superlogical.fs.drop", map[string]any{"session_id": sess.SessionID, "block_id": dest.BlockID,
		"args": blockDropInput{Items: []blockDropItem{{Kind: "file", Name: "note.txt", Size: drag.Items[0].Size}}}}, &drop)
	if len(drop.Send) != 1 || drop.Send[0].Item != 0 {
		t.Fatalf("drop = %+v", drop)
	}
	open := func(block, ref any) *BytesClient {
		t.Helper()
		var ticket fileTicketResult
		call("data.connect", map[string]any{"session_id": sess.SessionID, "block_id": block, "data_ref_id": ref,
			"subprotocol": BytesProtocol}, &ticket)
		stream, err := OpenBytes(ctx, srv.URL+"/api/data", ticket.Ticket, nil)
		if err != nil {
			t.Fatal(err)
		}
		return stream
	}
	download := open(window.BlockIDs[0], drag.Items[0].Ref)
	defer download.Close()
	upload := open(dest.BlockID, drop.Send[0].Ref)
	defer upload.Close()
	if _, err := io.Copy(upload, download); err != nil {
		t.Fatal(err)
	}
	if err := upload.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, upload); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dst, "note.txt")); err != nil || string(got) != "remote drop" {
		t.Fatalf("received %q, %v", got, err)
	}
}
