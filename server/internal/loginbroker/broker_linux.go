package loginbroker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/rvabraham/spot/server/internal/localendpoint"
	"golang.org/x/sys/unix"
)

type peerKey struct{}

func peerUID(conn net.Conn) (uint32, error) {
	c, ok := conn.(*net.UnixConn)
	if !ok {
		return 0, errors.New("not a Unix connection")
	}
	raw, err := c.SyscallConn()
	if err != nil {
		return 0, err
	}
	var creds *unix.Ucred
	var sockErr error
	if err := raw.Control(func(fd uintptr) {
		creds, sockErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return 0, err
	}
	if sockErr != nil {
		return 0, sockErr
	}
	return creds.Uid, nil
}

func trustedPath(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return fmt.Errorf("expected a clean absolute path: %s", path)
	}
	for {
		var stat unix.Stat_t
		if err := unix.Lstat(path, &stat); err != nil {
			return err
		}
		kind := stat.Mode & unix.S_IFMT
		if stat.Uid != 0 || stat.Mode&0022 != 0 || kind != unix.S_IFDIR && kind != unix.S_IFREG {
			return fmt.Errorf("path is not controlled by root: %s", path)
		}
		if path == "/" {
			return nil
		}
		path = filepath.Dir(path)
	}
}

type activeRequest struct {
	name   string
	uid    int
	cancel context.CancelFunc
}

type broker struct {
	opts   Options
	log    *slog.Logger
	mu     sync.Mutex
	policy policy
	active map[*activeRequest]struct{}
	start  sync.Mutex
}

func Run(ctx context.Context, opts Options, log *slog.Logger) error {
	if os.Geteuid() != 0 {
		return errors.New("login-server must run as root")
	}
	if filepath.Base(opts.PAMService) != opts.PAMService || opts.PAMService == "." || opts.PAMService == ".." || strings.ContainsAny(opts.PAMService, "\\\x00\r\n") {
		return errors.New("invalid PAM service name")
	}
	if err := trustedPath(opts.Policy); err != nil {
		return err
	}
	p, err := readPolicy(opts.Policy)
	if err != nil {
		return err
	}
	if err := trustedPath(filepath.Dir(opts.Socket)); err != nil {
		return err
	}
	if err := trustedPath(opts.RuntimeRoot); err != nil {
		return err
	}
	state := filepath.Join(opts.RuntimeRoot, "accounts")
	if err := os.Mkdir(state, 0711); err != nil && !os.IsExist(err) {
		return err
	}
	if err := trustedPath(state); err != nil {
		return err
	}
	endpoint := localendpoint.Endpoint{Network: "unix", Address: opts.Socket}
	ln, err := endpoint.ActivatedListener()
	if err != nil {
		return err
	}
	if ln == nil {
		ln, err = endpoint.Listen(0600)
		if err != nil {
			return err
		}
	}
	defer ln.Close()
	var st unix.Stat_t
	if err := unix.Lstat(opts.Socket, &st); err != nil {
		return err
	}
	if st.Uid != 0 || st.Mode&unix.S_IFMT != unix.S_IFSOCK || st.Mode&0777 != 0600 {
		return errors.New("login-server socket must be owned by root with mode 0600")
	}
	b := &broker{opts: opts, log: log, policy: p, active: make(map[*activeRequest]struct{})}
	srv := &http.Server{Handler: b, ReadHeaderTimeout: 5 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx },
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			if uid, err := peerUID(c); err == nil {
				return context.WithValue(ctx, peerKey{}, uid)
			}
			return ctx
		},
	}
	defer srv.Close()
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, unix.SIGHUP)
	defer signal.Stop(hup)
	result := make(chan error, 1)
	go func() { result <- srv.Serve(ln) }()
	if err := localendpoint.NotifyReady(); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-result:
			return err
		case <-hup:
			if err := b.reload(); err != nil {
				log.Error("could not reload accounts policy", "error", err)
			}
		}
	}
}

func (b *broker) reload() error {
	if err := trustedPath(b.opts.Policy); err != nil {
		return err
	}
	next, err := readPolicy(b.opts.Policy)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.policy = next
	for request := range b.active {
		if !next.allows(request.name, 0, request.uid) {
			request.cancel()
		}
	}
	return nil
}

func (b *broker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	uid, known := r.Context().Value(peerKey{}).(uint32)
	if !known || uid != 0 {
		http.Error(w, "login-server requires a root Unix peer", http.StatusForbidden)
		return
	}
	requested, _, _ := r.BasicAuth()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	b.mu.Lock()
	name, err := b.policy.selectAccount(requested, int(uid))
	var account *user.User
	accountUID := -1
	if err == nil {
		account, err = user.Lookup(name)
	}
	if err == nil {
		accountUID, err = strconv.Atoi(account.Uid)
	}
	if err != nil || accountUID < 0 || account.Username != name || !b.policy.allows(name, int(uid), accountUID) {
		b.mu.Unlock()
		refuse(w, r, fmt.Sprintf("uid %d is not in the account policy", uid))
		return
	}
	request := &activeRequest{name, accountUID, cancel}
	b.active[request] = struct{}{}
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.active, request)
		b.mu.Unlock()
	}()

	socket, err := b.ensureAccount(ctx, account, accountUID)
	if err != nil {
		b.log.Error("could not start account server", "account", name, "error", err)
		http.Error(w, "account server unavailable", http.StatusServiceUnavailable)
		return
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dialAccount(ctx, socket, account.Uid)
	}}
	defer transport.CloseIdleConnections()
	backend := &url.URL{Scheme: "http", Host: "localhost"}
	proxy := httputil.ReverseProxy{Transport: transport, Rewrite: func(req *httputil.ProxyRequest) {
		req.SetURL(backend)
		req.Out.Header.Del("Authorization")
	}}
	proxy.ServeHTTP(w, r.WithContext(ctx))
}

func refuse(w http.ResponseWriter, r *http.Request, reason string) {
	if r.URL.Path == "/api/control" && strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"rex.control.v1"}})
		if err == nil {
			_ = c.Close(websocket.StatusPolicyViolation, reason)
		}
		return
	}
	http.Error(w, reason, http.StatusForbidden)
}

func (b *broker) ensureAccount(ctx context.Context, account *user.User, uid int) (string, error) {
	if !filepath.IsAbs(account.HomeDir) {
		return "", errors.New("invalid OS account")
	}
	gid, err := strconv.Atoi(account.Gid)
	if err != nil || gid < 0 {
		return "", errors.New("invalid account GID")
	}
	b.start.Lock()
	defer b.start.Unlock()
	dir := filepath.Join(b.opts.RuntimeRoot, "accounts", strconv.Itoa(uid))
	if err := os.Mkdir(dir, 0700); err == nil {
		if err := os.Chown(dir, uid, gid); err != nil {
			return "", err
		}
	} else if !os.IsExist(err) {
		return "", err
	}
	var stat unix.Stat_t
	if err := unix.Lstat(dir, &stat); err != nil {
		return "", err
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFDIR || stat.Uid != uint32(uid) || stat.Mode&0777 != 0700 {
		return "", errors.New("invalid account socket directory")
	}
	socket := filepath.Join(dir, "server.sock")
	if conn, err := dialAccount(ctx, socket, account.Uid); err == nil {
		_ = conn.Close()
		return socket, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// PAMName asks PID 1 to run pam_acct_mgmt and keep pam_open_session active.
	cmd := exec.CommandContext(ctx, "/usr/bin/systemd-run",
		"--quiet", "--collect", "--service-type=notify", "--property=TimeoutStartSec=25s",
		"--uid="+account.Uid, "--gid="+account.Gid, "--property=PAMName="+b.opts.PAMService,
		"--working-directory="+account.HomeDir,
		"--", exe, "__internal", "login-server-session", "--account", account.Username, "--",
		"--listen", "unix://"+socket)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("account session failed: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return socket, nil
}

func dialAccount(ctx context.Context, path, uid string) (net.Conn, error) {
	fd, err := unix.Open(path, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return nil, err
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFSOCK || strconv.FormatUint(uint64(stat.Uid), 10) != uid {
		return nil, errors.New("invalid account socket")
	}
	// The fd pins the socket inode even if the account replaces its path.
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", fmt.Sprintf("/proc/self/fd/%d", fd))
	if err != nil {
		return nil, err
	}
	if actual, err := peerUID(conn); err != nil || strconv.FormatUint(uint64(actual), 10) != uid {
		_ = conn.Close()
		return nil, errors.New("account socket peer UID mismatch")
	}
	return conn, nil
}
