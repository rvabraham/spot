package loginbroker

import (
	"context"
	"encoding/json"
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
type listenerModeKey struct{}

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
	name                  string
	callerUID, accountUID int
	identity              TailnetIdentity
	cancel                context.CancelFunc
}

func (r *activeRequest) allowed(p policy) bool {
	if r.identity.Listener != "" {
		return p.allowsIdentified(r.name, r.accountUID, r.identity.selectors())
	}
	return p.allows(r.name, r.callerUID, r.accountUID)
}

type broker struct {
	opts       Options
	log        *slog.Logger
	mu         sync.Mutex
	policy     policy
	active     map[*activeRequest]struct{}
	start      sync.Mutex
	tailnet    *tailnet
	tailStatus tailnetStatus
}

func listenRootUnix(endpoint localendpoint.Endpoint, activate bool) (net.Listener, error) {
	if endpoint.Network != "unix" || filepath.Clean(endpoint.Address) != endpoint.Address {
		return nil, errors.New("login-server requires a clean absolute Unix socket")
	}
	if err := trustedPath(filepath.Dir(endpoint.Address)); err != nil {
		return nil, err
	}
	var ln net.Listener
	var err error
	if activate {
		ln, err = endpoint.ActivatedListener()
		if err != nil {
			return nil, err
		}
	}
	if ln == nil {
		ln, err = endpoint.Listen(0600)
		if err != nil {
			return nil, err
		}
	}
	var st unix.Stat_t
	if err := unix.Lstat(endpoint.Address, &st); err != nil {
		_ = ln.Close()
		return nil, err
	}
	if st.Uid != 0 || st.Mode&unix.S_IFMT != unix.S_IFSOCK || st.Mode&0777 != 0600 {
		_ = ln.Close()
		return nil, errors.New("login-server socket must be owned by root with mode 0600")
	}
	return ln, nil
}

func Run(ctx context.Context, opts Options, log *slog.Logger) error {
	if os.Geteuid() != 0 {
		return errors.New("login-server must run as root")
	}
	if !opts.DisablePAM && (filepath.Base(opts.PAMService) != opts.PAMService || opts.PAMService == "." || opts.PAMService == ".." || strings.ContainsAny(opts.PAMService, "\\\x00\r\n")) {
		return errors.New("invalid PAM service name")
	}
	if err := trustedPath(opts.Policy); err != nil {
		return err
	}
	p, err := readPolicy(opts.Policy)
	if err != nil {
		return err
	}
	if err := trustedPath(opts.RuntimeRoot); err != nil {
		return err
	}
	state := filepath.Join(opts.RuntimeRoot, "accounts")
	if err := os.Mkdir(state, 0711); err != nil && !os.IsExist(err) {
		return err
	}
	if info, err := os.Lstat(state); err != nil {
		return err
	} else if !info.IsDir() {
		return fmt.Errorf("account runtime path is not a directory: %s", state)
	}
	if err := trustedPath(state); err != nil {
		return err
	}
	listeners := make(map[net.Listener]string, 1+len(opts.ExtraListeners))
	b := &broker{opts: opts, log: log, policy: p, active: make(map[*activeRequest]struct{})}
	for i, address := range append([]string{"unix://" + opts.Socket}, opts.ExtraListeners...) {
		mode, target, _ := strings.Cut(address, "://")
		if mode == "tailnet" || mode == "tailnet-serve" {
			if b.tailnet == nil {
				b.tailnet, b.tailStatus, err = openTailnet(ctx, opts.TailscaledSocket)
				if err != nil {
					return fmt.Errorf("binding listener %d: %w", i, err)
				}
				defer b.tailnet.client.CloseIdleConnections()
			}
			if mode == "tailnet" {
				addrs, err := b.tailStatus.bindAddresses(target)
				if err != nil {
					return fmt.Errorf("invalid --extra-listen %q: %w", address, err)
				}
				for _, addr := range addrs {
					ln, err := listenTailnet(ctx, addr)
					if err != nil {
						return fmt.Errorf("binding tailnet listener: %w", err)
					}
					defer ln.Close()
					listeners[ln] = mode
				}
			} else {
				ln, err := listenServeSocket(target, b.tailnet.uid)
				if err != nil {
					return fmt.Errorf("binding listener %d: %w", i, err)
				}
				defer ln.Close()
				listeners[ln] = mode
			}
			continue
		}
		if host, ok := strings.CutPrefix(address, "http://"); ok && i > 0 {
			if !opts.AllowAnonymous {
				return errors.New("plain HTTP listeners require --allow-anonymous")
			}
			ln, err := net.Listen("tcp", host)
			if err != nil {
				return err
			}
			defer ln.Close()
			listeners[ln] = "http"
			continue
		}
		endpoint, err := localendpoint.Parse(address)
		if err != nil {
			return err
		}
		ln, err := listenRootUnix(endpoint, i == 0)
		if err != nil {
			return err
		}
		defer ln.Close()
		listeners[ln] = "unix"
	}
	srv := &http.Server{Handler: b, ReadHeaderTimeout: 5 * time.Second,
		BaseContext: func(ln net.Listener) context.Context {
			return context.WithValue(ctx, listenerModeKey{}, listeners[ln])
		},
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			if uid, err := peerUID(c); err == nil {
				return context.WithValue(ctx, peerKey{}, int(uid))
			}
			if _, ok := c.(*net.TCPConn); ok && opts.AllowAnonymous {
				return context.WithValue(ctx, peerKey{}, -1)
			}
			return ctx
		},
	}
	defer srv.Close()
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, unix.SIGHUP)
	defer signal.Stop(hup)
	result := make(chan error, len(listeners))
	for ln := range listeners {
		go func() { result <- srv.Serve(ln) }()
	}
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
		if !request.allowed(next) {
			request.cancel()
		}
	}
	return nil
}

func (b *broker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	uid, known := r.Context().Value(peerKey{}).(int)
	mode, _ := r.Context().Value(listenerModeKey{}).(string)
	var identity TailnetIdentity
	if mode == "tailnet" || mode == "tailnet-serve" {
		if !known {
			uid = -1
		}
		var err error
		identity, err = b.tailnet.identify(r, b.tailStatus, mode, uid)
		if err != nil {
			refuseTailnet(w, err.Error(), "")
			return
		}
	} else if !known || uid != 0 && uid != -1 {
		http.Error(w, "login-server requires a root Unix peer", http.StatusForbidden)
		return
	}
	requested, _, _ := r.BasicAuth()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	b.mu.Lock()
	var name string
	var err error
	if identity.Listener != "" {
		name, err = b.policy.selectByPrincipal(requested, identity.selectors())
	} else {
		name, err = b.policy.selectAccount(requested, uid)
	}
	var account *user.User
	accountUID := -1
	if err == nil {
		account, err = user.Lookup(name)
	}
	if err == nil {
		accountUID, err = strconv.Atoi(account.Uid)
	}
	request := &activeRequest{name: name, callerUID: uid, accountUID: accountUID, identity: identity, cancel: cancel}
	if err != nil || accountUID < 0 || account.Username != name || !request.allowed(b.policy) {
		b.mu.Unlock()
		if identity.Listener != "" {
			refuseTailnet(w, identity.display()+" is not in the account policy", "account_not_listed")
		} else if uid < 0 {
			refuse(w, r, "anonymous callers are not in the account policy")
		} else {
			refuse(w, r, fmt.Sprintf("uid %d is not in the account policy", uid))
		}
		return
	}
	b.active[request] = struct{}{}
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.active, request)
		b.mu.Unlock()
	}()

	if b.opts.DisablePAM {
		status, err := shadowLoginStatus(ctx, name)
		if err != nil {
			b.log.Error("could not check shadow account", "account", name, "error", err)
			http.Error(w, "account server unavailable", http.StatusServiceUnavailable)
			return
		}
		if status != "" {
			refuse(w, r, fmt.Sprintf("account %s is not available for login: %s", name, status))
			return
		}
	}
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
		req.Out.Header.Del(AnonymousRemoteHeader)
		req.Out.Header.Del(TailnetIdentityHeader)
		if identity.Listener != "" {
			encoded, _ := json.Marshal(identity)
			req.Out.Header.Set(TailnetIdentityHeader, string(encoded))
		} else if uid < 0 {
			req.Out.Header.Set(AnonymousRemoteHeader, r.RemoteAddr)
		}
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

func refuseTailnet(w http.ResponseWriter, reason, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	_ = json.NewEncoder(w).Encode(struct {
		Error string `json:"error"`
		Code  string `json:"code,omitempty"`
	}{reason, code})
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
	args := []string{
		"--quiet", "--collect", "--service-type=notify", "--property=TimeoutStartSec=25s",
		"--uid=" + account.Uid, "--gid=" + account.Gid,
		"--working-directory=" + account.HomeDir,
	}
	if !b.opts.DisablePAM {
		args = append(args, "--property=PAMName="+b.opts.PAMService)
	}
	args = append(args, "--", exe, "__internal", "login-server-session", "--account", account.Username, "--", "--listen", "unix://"+socket)
	cmd := exec.CommandContext(ctx, "/usr/bin/systemd-run", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("account session failed: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return socket, nil
}

func shadowLoginStatus(ctx context.Context, account string) (string, error) {
	output, err := exec.CommandContext(ctx, "/usr/bin/getent", "shadow", account).Output()
	if err != nil {
		return "", err
	}
	return parseShadowLoginStatus(string(output), account, time.Now().Unix()/86400)
}

func parseShadowLoginStatus(record, account string, today int64) (string, error) {
	fields := strings.Split(strings.TrimSuffix(record, "\n"), ":")
	if len(fields) != 9 || fields[0] != account {
		return "", errors.New("invalid shadow record")
	}
	if fields[1] == "" || strings.HasPrefix(fields[1], "!") || strings.HasPrefix(fields[1], "*") {
		return "locked", nil
	}
	if fields[7] != "" {
		expiry, err := strconv.ParseInt(fields[7], 10, 64)
		if err != nil {
			return "", errors.New("invalid shadow expiry")
		}
		if expiry >= 0 && today >= expiry {
			return "expired", nil
		}
	}
	return "", nil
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
