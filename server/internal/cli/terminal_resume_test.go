package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rvabraham/spot/server/blocks/terminal"
	control "github.com/rvabraham/spot/server/internal/server/http"
)

func TestServerRestartsTrustedTerminalProgram(t *testing.T) {
	if !terminal.SnapshotsAvailable {
		t.Skip("requires Ghostty")
	}
	dir, err := os.MkdirTemp("", "spot-resume-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "restarted")
	config, socket := filepath.Join(dir, "init.lua"), filepath.Join(dir, "spot.sock")
	resume := []string{executable, "-test.run=^TestTerminalResumeChild$", "--", marker, "resume"}
	rule := fmt.Sprintf("rex.set('resume.trust.fixture', {command={%q,%q,%q,%q,%q}})", resume[0], resume[1], resume[2], resume[3], resume[4])
	if err := os.WriteFile(config, []byte(rule), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		cmd := NewRoot()
		cmd.SetOut(&out)
		cmd.SetArgs(args)
		err := cmd.ExecuteContext(ctx)
		return out.String(), err
	}
	await := func(done <-chan error, ready func() bool) {
		t.Helper()
		for !ready() {
			select {
			case err := <-done:
				t.Fatalf("server exited: %v", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	start := func() <-chan error {
		done := make(chan error, 1)
		go func() {
			_, err := run("server", "run", "--listen", "unix://"+socket, "--state-dir", dir, "--config", config)
			done <- err
		}()
		await(done, func() bool {
			_, err := control.CallUnix(ctx, socket, "server.status", nil)
			return err == nil
		})
		return done
	}
	stop := func(done <-chan error) {
		t.Helper()
		if _, err := control.CallUnix(ctx, socket, "server.stop", nil); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	done := start()
	args := append([]string{"-S", "unix://" + socket, "new", "--json", "--shell", "none", "--"}, resume[:4]...)
	raw, err := run(append(args, "initial")...)
	var created struct {
		Session string `json:"session_id"`
		Windows []struct {
			Blocks []string `json:"block_ids"`
		} `json:"initial_windows"`
	}
	if err != nil || json.Unmarshal([]byte(raw), &created) != nil || len(created.Windows) != 1 || len(created.Windows[0].Blocks) != 1 {
		t.Fatalf("new: %s: %v", raw, err)
	}
	target, _ := json.Marshal(map[string]any{"session_id": created.Session, "block_id": created.Windows[0].Blocks[0], "args": struct{}{}})
	await(done, func() bool {
		records, err := control.CallUnix(ctx, socket, terminal.Name+".program_resume_records", target)
		return err == nil && bytes.Contains(records, []byte(`"chosen":true`))
	})
	stop(done)
	done = start()
	await(done, func() bool {
		data, err := os.ReadFile(marker)
		return err == nil && len(data) != 0
	})
	stop(done)
}

func TestTerminalResumeChild(t *testing.T) {
	args := os.Args
	if len(args) != 5 || args[2] != "--" {
		return
	}
	if args[4] == "resume" {
		if err := os.WriteFile(args[3], []byte("resumed"), 0600); err != nil {
			t.Fatal(err)
		}
		return
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	argv := []string{executable, args[1], args[2], args[3], "resume"}
	var encoded bytes.Buffer
	for i, arg := range argv {
		if i != 0 {
			encoded.WriteByte(',')
		}
		encoded.WriteString(base64.StdEncoding.EncodeToString([]byte(arg)))
	}
	body := fmt.Sprintf("pid=%d:time=%d:argv=%s", os.Getpid(), time.Now().Unix(), &encoded)
	signature := sha256.Sum256([]byte(body + ":" + os.Getenv("OSC7577_TOKEN")))
	fmt.Printf("\x1b]7577;%s:mac=%x\x1b\\", body, signature)
	time.Sleep(30 * time.Second)
}
