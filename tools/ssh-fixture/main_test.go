package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestFixture(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	tcp := echoListener(t, "tcp4", "127.0.0.1:0")
	unix := echoListener(t, "unix", filepath.Join(t.TempDir(), "target.sock"))
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan endpoint, 1)
	stopped := make(chan error, 1)
	home := t.TempDir()
	go func() {
		stopped <- serve(ctx, home, options{
			User: "fixture", Password: "fixture-only", AuthorizedKey: string(ssh.MarshalAuthorizedKey(key.PublicKey())),
			TCPPort: uint16(tcp.Addr().(*net.TCPAddr).Port), UnixTarget: unix.Addr().String(),
		}, io.Discard, func(ep endpoint) error { ready <- ep; return nil })
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	})
	var ep endpoint
	select {
	case ep = <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("fixture never reported listener readiness")
	}
	dial := func(auth ssh.AuthMethod, trust ssh.HostKeyCallback) (*ssh.Client, error) {
		return ssh.Dial("tcp", ep.Address, &ssh.ClientConfig{
			User: "fixture", Auth: []ssh.AuthMethod{auth}, HostKeyCallback: trust, Timeout: 5 * time.Second,
		})
	}
	untrusted := errors.New("untrusted host key")
	if _, err := dial(ssh.Password("fixture-only"), func(string, net.Addr, ssh.PublicKey) error { return untrusted }); !errors.Is(err, untrusted) {
		t.Fatalf("unknown host: %v", err)
	}
	hostKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(ep.HostKey))
	if err != nil || ssh.FingerprintSHA256(hostKey) != ep.Fingerprint {
		t.Fatalf("invalid advertised host key: %v", err)
	}
	trust := func(_ string, _ net.Addr, presented ssh.PublicKey) error {
		if !bytes.Equal(presented.Marshal(), hostKey.Marshal()) {
			return untrusted
		}
		return nil
	}
	if _, err := dial(ssh.Password("wrong"), trust); err == nil || !strings.Contains(err.Error(), "unable to authenticate") {
		t.Fatalf("wrong password: %v", err)
	}
	client, err := dial(ssh.Password("fixture-only"), trust)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	exec, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Output("printf '%s' \"$HOME\""); err != nil || string(out) != home {
		t.Fatalf("exec: %q, %v", out, err)
	}
	shell, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	shell.Stdin, shell.Stdout = strings.NewReader("printf 'shell-stream'\nexit\n"), &output
	if err := shell.Shell(); err != nil {
		t.Fatal(err)
	}
	if err := shell.Wait(); err != nil || output.String() != "shell-stream" {
		t.Fatalf("shell: %q, %v", output.String(), err)
	}
	keyClient, err := dial(ssh.PublicKeys(key), trust)
	if err != nil {
		t.Fatal(err)
	}
	defer keyClient.Close()
	for _, listener := range []net.Listener{tcp, unix} {
		addr := listener.Addr()
		conn, err := keyClient.Dial(addr.Network(), addr.String())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(conn, "forward"); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, len("forward"))
		if _, err := io.ReadFull(conn, buf); err != nil || string(buf) != "forward" {
			t.Fatalf("%s: %q, %v", addr.Network(), buf, err)
		}
		_ = conn.Close()
	}
	if conn, err := keyClient.Dial("tcp", ep.Address); err == nil {
		_ = conn.Close()
		t.Fatal("fixture allowed an unconfigured target")
	}
}

func TestKeyboardInteractive(t *testing.T) {
	for _, tc := range []struct {
		name, outcome, secondAnswer string
		wantError                   string
	}{
		{name: "accept", secondAnswer: "123456"},
		{name: "wrong-answer", secondAnswer: "wrong", wantError: "unable to authenticate"},
		{name: "reject-valid-answer", outcome: "reject", secondAnswer: "123456", wantError: "unable to authenticate"},
		{name: "disconnect-after-answer", outcome: "disconnect", secondAnswer: "123456", wantError: "EOF"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			ready := make(chan endpoint, 1)
			stopped := make(chan error, 1)
			home := t.TempDir()
			diagnostics := make(chan string, 3)
			challenge := &keyboardInteractive{
				Name: "Fixture sign-in", Instruction: "First instruction.\nSecond instruction.", Outcome: tc.outcome,
				Prompts: []authPrompt{
					{Text: "Label: ", Echo: true, Answer: "disposable"},
					{Text: "Code: ", Echo: false, Answer: "123456"},
				},
			}
			go func() {
				stopped <- serve(ctx, home, options{User: "fixture", KeyboardInteractive: challenge},
					authLog(diagnostics), func(ep endpoint) error { ready <- ep; return nil })
			}()
			defer func() {
				cancel()
				if err := <-stopped; err != nil {
					t.Error(err)
				}
			}()
			var ep endpoint
			select {
			case ep = <-ready:
			case <-time.After(5 * time.Second):
				t.Fatal("fixture never reported listener readiness")
			}
			key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(ep.HostKey))
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			auth := ssh.KeyboardInteractive(func(name, instruction string, prompts []string, echo []bool) ([]string, error) {
				calls++
				if name != challenge.Name || instruction != challenge.Instruction ||
					!reflect.DeepEqual(prompts, []string{"Label: ", "Code: "}) ||
					!reflect.DeepEqual(echo, []bool{true, false}) {
					t.Errorf("unexpected keyboard-interactive challenge: %q %q %q %v", name, instruction, prompts, echo)
				}
				return []string{"disposable", tc.secondAnswer}, nil
			})
			client, err := ssh.Dial("tcp", ep.Address, &ssh.ClientConfig{
				User: "fixture", Auth: []ssh.AuthMethod{auth}, HostKeyCallback: ssh.FixedHostKey(key), Timeout: 5 * time.Second,
				ClientVersion: "SSH-2.0-SpotFixtureTest",
			})
			if client != nil {
				defer client.Close()
			}
			if calls != 1 {
				t.Errorf("got %d challenges, want 1", calls)
			}
			if tc.wantError == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("got %v, want %q", err, tc.wantError)
			}
			outcome := "accepted=false"
			if tc.wantError == "" {
				outcome = "accepted=true"
			}
			for _, want := range []string{
				`client_version="SSH-2.0-SpotFixtureTest"`,
				`auth_method="none" accepted=false`,
				`auth_method="keyboard-interactive" ` + outcome,
			} {
				select {
				case line := <-diagnostics:
					_, fields, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
					if fields != want {
						t.Errorf("diagnostic %q, want %q", fields, want)
					}
				case <-time.After(time.Second):
					t.Fatalf("missing %q", want)
				}
			}
		})
	}
}

type authLog chan string

func (l authLog) Write(p []byte) (int, error) {
	l <- string(p)
	return len(p), nil
}

func echoListener(t *testing.T, network string, addr string) net.Listener {
	t.Helper()
	listener, err := net.Listen(network, addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}()
		}
	}()
	return listener
}
