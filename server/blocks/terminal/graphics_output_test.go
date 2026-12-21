package terminal

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/rvabraham/spot/server/blocks/terminal/internal/mux"
)

func TestGhosttySnapshotWritesToDisk(t *testing.T) {
	if !SnapshotsAvailable {
		t.Skip("requires Ghostty")
	}
	emu, err := NewEmulator(80, 24)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	m := mux.New(func() ([]byte, error) { return emu.Snapshot() }, mux.WithIdleSuspend(0, dir, &emu))
	defer func() {
		if !m.Suspended() {
			emu.Close()
		}
		m.Close()
	}()
	emu.Write([]byte("native Ghostty snapshot"))
	if err := m.Suspend(); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Fatalf("suspended snapshot files: %v, %v", files, err)
	}
	snapshot, err := os.ReadFile(filepath.Join(dir, files[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	restored, err := RestoreEmulator(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	text, _, err := restored.Format(FormatReq{Format: "vt", Trim: true})
	if err != nil || !bytes.Contains([]byte(text), []byte("native Ghostty snapshot")) {
		t.Fatalf("restored content %q: %v", text, err)
	}
}

func TestLiveMuxAPCBoundariesAndSuspend(t *testing.T) {
	if !SnapshotsAvailable {
		t.Skip("requires Ghostty")
	}
	emu, err := NewEmulator(80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { emu.Close() }()
	var out, reply bytes.Buffer
	m := emu.NewOutputMux(func(p []byte) { out.Write(p) }, nil, nil)
	defer m.Close()
	answer := func(p []byte) { reply.Write(p) }
	for _, chunk := range []string{"before\x1b", "_Ga=t,t=f,i=32;", "aW52YWxpZA==\x1b", "\\after"} {
		if _, err := m.WritePTY([]byte(chunk), answer); err != nil {
			t.Fatal(err)
		}
	}
	if out.String() != "before\x1b_Ga=t,t=f,i=32,q=2;aW52YWxpZA==\x1b\\after" || reply.String() != "\x1b_Gi=32;EINVAL: invalid data\x1b\\" || !emu.AtGround() {
		t.Fatalf("output %q, reply %q, ground %v", out.String(), reply.String(), emu.AtGround())
	}
	if err := m.Suspend(); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PeekModes(func() any { t.Fatal("mode inspection restored the emulator"); return nil }); err != nil || !m.Suspended() {
		t.Fatalf("suspended mode inspection: %v", err)
	}
	if _, err := m.WritePTY([]byte("restored"), answer); err != nil || m.Suspended() {
		t.Fatalf("restoring for output: %v", err)
	}
	text, _, err := emu.Format(FormatReq{Format: "vt", Trim: true})
	if err != nil || !bytes.Contains([]byte(text), []byte("beforeafterrestored")) {
		t.Fatalf("restored content %q: %v", text, err)
	}
}

func TestGraphicsOutputSplitAndErrorReply(t *testing.T) {
	var g GraphicsOutput
	var out, reply bytes.Buffer
	output := func(p []byte) { out.Write(p) }
	answer := func(p []byte) { reply.Write(p) }
	for _, chunk := range []string{"before\x1b", "_Ga=t,t=f,i=32;", "aW52YWxpZA==\x1b", "\\after\x1b[0m"} {
		g.Write([]byte(chunk), output, answer)
	}
	g.Flush(output)
	if got := out.String(); got != "beforeafter\x1b[0m" {
		t.Fatalf("output: %q", got)
	}
	if got := reply.String(); got != "\x1b_Gi=32;EINVAL: invalid data\x1b\\" {
		t.Fatalf("reply: %q", got)
	}
}

func TestGraphicsOutputRewritesCompressedFileImage(t *testing.T) {
	raw := bytes.Repeat([]byte{1, 2, 3, 255}, 128*128)
	name := filepath.Join(t.TempDir(), "image.rgba")
	if err := os.WriteFile(name, raw, 0600); err != nil {
		t.Fatal(err)
	}
	var g GraphicsOutput
	var output, reply bytes.Buffer
	p := []byte("\x1b_Ga=t,t=f,f=32,s=128,v=128;" + base64.StdEncoding.EncodeToString([]byte(name)) + "\x1b\\")
	g.Write(p, func(p []byte) { output.Write(p) }, func(p []byte) { reply.Write(p) })
	control, payload, ok := bytes.Cut(output.Bytes(), []byte(";"))
	if !ok || !bytes.HasSuffix(control, []byte("o=z,t=d")) || reply.Len() != 0 {
		t.Fatalf("unexpected rewrite header %q or reply %q", control, reply.Bytes())
	}
	payload, ok = bytes.CutSuffix(payload, []byte("\x1b\\"))
	if !ok {
		t.Fatal("missing APC terminator")
	}
	r, err := zlib.NewReader(base64.NewDecoder(base64.StdEncoding, bytes.NewReader(payload)))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	got, err := io.ReadAll(r)
	if err != nil || !bytes.Equal(got, raw) {
		t.Fatalf("rewritten image: got %d bytes, err %v", len(got), err)
	}
}
