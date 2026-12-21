// ssh-fixture is a loopback-only SSH server for remote-pane integration tests.
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"
)

type options struct {
	User                string
	Password            string
	AuthorizedKey       string
	UnixTarget          string
	TCPPort             uint16
	ListenPort          uint16
	HostKeyPath         string
	KeyboardInteractive *keyboardInteractive
}

type keyboardInteractive struct {
	Name        string
	Instruction string
	Prompts     []authPrompt
	Outcome     string
}

type authPrompt struct {
	Text   string
	Echo   bool
	Answer string
}

type endpoint struct {
	Address     string `json:"address"`
	Fingerprint string `json:"fingerprint"`
	HostKey     string `json:"hostKey"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	var opts options
	if err := json.NewDecoder(os.Stdin).Decode(&opts); err != nil {
		return errors.New("invalid fixture configuration on standard input")
	}
	home, err := os.MkdirTemp("", "spot-ssh-fixture-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(home)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return serve(ctx, home, opts, os.Stderr, func(addr endpoint) error { return json.NewEncoder(os.Stdout).Encode(addr) })
}

func serve(ctx context.Context, home string, opts options, diagnostics io.Writer, ready func(endpoint) error) error {
	if opts.User == "" || (opts.Password == "" && opts.KeyboardInteractive == nil) ||
		(opts.UnixTarget != "" && !filepath.IsAbs(opts.UnixTarget)) {
		return errors.New("fixture requires a user, a disposable password or keyboard-interactive challenge, and an absolute Unix target if set")
	}
	if challenge := opts.KeyboardInteractive; challenge != nil {
		if len(challenge.Prompts) == 0 {
			return errors.New("keyboard-interactive challenge requires at least one prompt")
		}
		for _, prompt := range challenge.Prompts {
			if prompt.Text == "" {
				return errors.New("keyboard-interactive prompt text must not be empty")
			}
		}
		switch challenge.Outcome {
		case "", "accept", "reject", "disconnect":
		default:
			return errors.New("invalid keyboard-interactive outcome")
		}
	}
	var authorized ssh.PublicKey
	if opts.AuthorizedKey != "" {
		key, _, _, rest, err := ssh.ParseAuthorizedKey([]byte(opts.AuthorizedKey))
		if err != nil || len(rest) != 0 {
			return errors.New("invalid fixture public key")
		}
		authorized = key
	}
	host, err := fixtureHostKey(opts.HostKeyPath)
	if err != nil {
		return err
	}
	denied := errors.New("fixture authentication rejected")
	logger := log.New(diagnostics, "", 0)
	config := &ssh.ServerConfig{
		PreAuthConnCallback: func(meta ssh.ServerPreAuthConn) {
			logger.Printf("peer=%s client_version=%q", meta.RemoteAddr(), meta.ClientVersion())
		},
		AuthLogCallback: func(meta ssh.ConnMetadata, method string, err error) {
			logger.Printf("peer=%s auth_method=%q accepted=%t", meta.RemoteAddr(), method, err == nil)
		},
	}
	if opts.Password != "" {
		config.PasswordCallback = func(meta ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			if meta.User() == opts.User && subtle.ConstantTimeCompare(password, []byte(opts.Password)) == 1 {
				return nil, nil
			}
			return nil, denied
		}
	}
	if authorized != nil {
		config.PublicKeyCallback = func(meta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if meta.User() == opts.User && subtle.ConstantTimeCompare(key.Marshal(), authorized.Marshal()) == 1 {
				return nil, nil
			}
			return nil, denied
		}
	}
	config.AddHostKey(host)
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(int(opts.ListenPort))))
	if err != nil {
		return err
	}
	defer listener.Close()
	stop := context.AfterFunc(ctx, func() { listener.Close() })
	defer stop()
	if err := ready(endpoint{
		Address: listener.Addr().String(), Fingerprint: ssh.FingerprintSHA256(host.PublicKey()),
		HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(host.PublicKey()))),
	}); err != nil {
		return err
	}
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go serveConnection(ctx, conn, config, home, opts)
	}
}

func fixtureHostKey(keyPath string) (ssh.Signer, error) {
	if keyPath != "" {
		if !filepath.IsAbs(keyPath) {
			return nil, errors.New("fixture host key path must be absolute")
		}
		key, err := os.ReadFile(keyPath)
		if err != nil {
			return nil, err
		}
		return ssh.ParsePrivateKey(key)
	}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return ssh.NewSignerFromKey(key)
}

func serveConnection(ctx context.Context, conn net.Conn, config *ssh.ServerConfig, home string, opts options) {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	connectionConfig := *config
	if challenge := opts.KeyboardInteractive; challenge != nil {
		connectionConfig.KeyboardInteractiveCallback = func(meta ssh.ConnMetadata, ask ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			return nil, challenge.authenticate(meta.User(), opts.User, ask, func() { _ = conn.Close() })
		}
	}
	server, channels, requests, err := ssh.NewServerConn(conn, &connectionConfig)
	if err != nil {
		return
	}
	_ = conn.SetDeadline(time.Time{})
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer server.Close()
	go ssh.DiscardRequests(requests)
	for ch := range channels {
		switch ch.ChannelType() {
		case "session":
			go session(ctx, ch, home)
		case "direct-streamlocal@openssh.com", "direct-tcpip":
			go forward(ctx, ch, opts)
		default:
			_ = ch.Reject(ssh.UnknownChannelType, "unsupported fixture channel")
		}
	}
}

func (challenge *keyboardInteractive) authenticate(user, expectedUser string, ask ssh.KeyboardInteractiveChallenge, disconnect func()) error {
	denied := errors.New("fixture authentication rejected")
	if user != expectedUser {
		return denied
	}
	prompts := make([]string, len(challenge.Prompts))
	echo := make([]bool, len(prompts))
	for i, prompt := range challenge.Prompts {
		prompts[i], echo[i] = prompt.Text, prompt.Echo
	}
	answers, err := ask(challenge.Name, challenge.Instruction, prompts, echo)
	if err != nil {
		return err
	}
	if challenge.Outcome == "disconnect" {
		disconnect()
		return denied
	}
	if challenge.Outcome == "reject" || len(answers) != len(prompts) {
		return denied
	}
	valid := 1
	for i, answer := range answers {
		valid &= subtle.ConstantTimeCompare([]byte(answer), []byte(challenge.Prompts[i].Answer))
	}
	if valid != 1 {
		return denied
	}
	return nil
}

func session(ctx context.Context, incoming ssh.NewChannel, home string) {
	ch, requests, err := incoming.Accept()
	if err != nil {
		return
	}
	defer ch.Close()
	for request := range requests {
		var args []string
		switch request.Type {
		case "shell":
			if len(request.Payload) != 0 {
				_ = request.Reply(false, nil)
				continue
			}
		case "exec":
			var payload struct{ Command string }
			if ssh.Unmarshal(request.Payload, &payload) != nil {
				_ = request.Reply(false, nil)
				continue
			}
			args = []string{"-c", payload.Command}
		default:
			_ = request.Reply(false, nil)
			continue
		}
		cmd := exec.CommandContext(ctx, "/bin/sh", args...)
		cmd.Dir = home
		cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
		input, writer, err := os.Pipe()
		if err != nil {
			_ = request.Reply(false, nil)
			return
		}
		defer writer.Close()
		cmd.Stdin, cmd.Stdout, cmd.Stderr = input, ch, ch.Stderr()
		err = cmd.Start()
		_ = input.Close()
		_ = request.Reply(err == nil, nil)
		if err != nil {
			return
		}
		go func() {
			_, _ = io.Copy(writer, ch)
			_ = writer.Close()
		}()
		go ssh.DiscardRequests(requests)
		status := uint32(0)
		if err := cmd.Wait(); err != nil {
			status = 255
			if exit := cmd.ProcessState.ExitCode(); exit >= 0 {
				status = uint32(exit)
			}
		}
		_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{status}))
		return
	}
}

func forward(ctx context.Context, incoming ssh.NewChannel, opts options) {
	var network, address string
	if incoming.ChannelType() == "direct-streamlocal@openssh.com" {
		var payload struct {
			Path, Reserved string
			Port           uint32
		}
		if ssh.Unmarshal(incoming.ExtraData(), &payload) == nil && opts.UnixTarget != "" && payload.Path == opts.UnixTarget {
			network, address = "unix", opts.UnixTarget
		}
	} else {
		var payload struct {
			Host       string
			Port       uint32
			OriginHost string
			OriginPort uint32
		}
		if ssh.Unmarshal(incoming.ExtraData(), &payload) == nil && opts.TCPPort != 0 &&
			payload.Host == "127.0.0.1" && payload.Port == uint32(opts.TCPPort) {
			network, address = "tcp4", net.JoinHostPort(payload.Host, strconv.Itoa(int(opts.TCPPort)))
		}
	}
	if network == "" {
		_ = incoming.Reject(ssh.Prohibited, "fixture forwarding destination not allowed")
		return
	}
	target, err := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, network, address)
	if err != nil {
		_ = incoming.Reject(ssh.ConnectionFailed, "fixture forwarding destination unavailable")
		return
	}
	defer target.Close()
	stop := context.AfterFunc(ctx, func() { target.Close() })
	defer stop()
	ch, requests, err := incoming.Accept()
	if err != nil {
		return
	}
	defer ch.Close()
	go ssh.DiscardRequests(requests)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(target, ch)
		_ = target.(interface{ CloseWrite() error }).CloseWrite()
	}()
	_, _ = io.Copy(ch, target)
	_ = ch.CloseWrite()
	select {
	case <-done:
	case <-ctx.Done():
	}
}
