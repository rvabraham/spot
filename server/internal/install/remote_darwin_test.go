package install

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDarwinRemoteInstallAndUpdate(t *testing.T) {
	fixture, packages := os.Getenv("SPOT_TEST_SSH_FIXTURE"), os.Getenv("SPOT_TEST_PACKAGE_MIRROR")
	if fixture == "" || packages == "" {
		t.Skip("set SPOT_TEST_SSH_FIXTURE and SPOT_TEST_PACKAGE_MIRROR to the loopback fixture and the Pages mirror root")
	}
	script, err := os.ReadFile(filepath.Join(packages, "spot", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ca := filepath.Join(dir, "local-mirror.pem")
	files := http.FileServer(http.Dir(packages))
	web := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/spot/install.sh" {
			files.ServeHTTP(w, r)
			return
		}
		base := "https://" + r.Host + "/spot"
		fmt.Fprintf(w, "export CURL_CA_BUNDLE=%s SPOT_RELEASE_BASE_URL=%s SPOT_PAGES_BASE_URL=%s\n",
			quoteArg(ca), quoteArg(base), quoteArg(base))
		_, _ = w.Write(script)
	}))
	web.StartTLS()
	defer web.Close()
	t.Setenv("SPOT_PACKAGE_HOST", strings.TrimPrefix(web.URL, "https://"))
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: web.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	key := filepath.Join(dir, "identity")
	if out, err := exec.CommandContext(ctx, "/usr/bin/ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key).CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen: %v: %s", err, out)
	}
	public, err := os.ReadFile(key + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	configuration, err := json.Marshal(map[string]string{
		"User": "fixture", "Password": "fixture-only", "AuthorizedKey": strings.TrimSpace(string(public)),
	})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, fixture)
	cmd.Env = append(os.Environ(), "TMPDIR=/tmp")
	cmd.Stdin = bytes.NewReader(configuration)
	cmd.Stderr = os.Stderr
	ready, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	}()
	var endpoint struct{ Address, HostKey string }
	if err := json.NewDecoder(ready).Decode(&endpoint); err != nil {
		t.Fatal(err)
	}
	address, port, err := net.SplitHostPort(endpoint.Address)
	if err != nil {
		t.Fatal(err)
	}
	knownHosts := filepath.Join(dir, "known_hosts")
	if err := os.WriteFile(knownHosts, []byte("["+address+"]:"+port+" "+endpoint.HostKey+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	host := "fixture@" + address
	runner := SSHRunner{SSHPath: "/usr/bin/ssh", Options: []string{
		"Port=" + port, "IdentitiesOnly=yes", "IdentityFile=" + key, "StrictHostKeyChecking=yes",
		"UserKnownHostsFile=" + knownHosts, "GlobalKnownHostsFile=/dev/null", "UpdateHostKeys=no",
	}}
	stopServer := func(ctx context.Context) {
		t.Helper()
		const command = `"$HOME/.local/bin/spot" -S "unix://$HOME/Library/Application Support/spot/server.sock" server stop`
		if _, err := runner.run(ctx, host, nil, nil, "sh", "-c", command); err != nil {
			t.Error(err)
		}
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		stopServer(cleanup)
	}()
	apply := func(channel, action string) RemoteResult {
		t.Helper()
		var prompt string
		var log bytes.Buffer
		result, err := ApplyRemote(ctx, runner, host, RemoteOptions{
			Channel: channel, HTTPClient: web.Client(), Autostart: true, Log: &log,
			Ask: func(value string) (bool, error) { prompt = value; return true, nil },
		})
		if err != nil || result.Server == nil || result.Server.HostID == "" || prompt != action+" Spot on "+host+"?" {
			t.Fatalf("%s: %s (prompt %q): %v", action, log.String(), prompt, err)
		}
		t.Log(strings.TrimSpace(log.String()))
		return result
	}
	status := func(executable string) int {
		t.Helper()
		out, err := runner.run(ctx, host, nil, nil, executable, "server", "status", "--json", "--autostart=true")
		var value struct{ PID int }
		if err != nil || json.Unmarshal(out, &value) != nil || value.PID <= 0 {
			t.Fatalf("status: %s; %v", out, err)
		}
		return value.PID
	}
	version := func(executable string) string {
		t.Helper()
		out, err := runner.run(ctx, host, nil, nil, executable, "version", "--json")
		var value struct {
			Version string `json:"rex_version"`
		}
		if err != nil || json.Unmarshal(out, &value) != nil || value.Version == "" {
			t.Fatalf("version: %s; %v", out, err)
		}
		return value.Version
	}
	first := apply("stable", "Install")
	oldVersion, oldPID := version(first.Executable), status(first.Executable)
	next := apply("preview", "Update")
	newVersion := version(next.Executable)
	if first.Executable != next.Executable || oldVersion == newVersion || status(next.Executable) != oldPID {
		t.Fatal("update did not replace the binary while leaving the server running")
	}
	stopServer(ctx)
	newPID := status(next.Executable)
	if newPID == oldPID {
		t.Fatal("status did not start a new server after stop")
	}
	t.Logf("Verified Darwin SSH install %s and update to %s; running PID stayed %d until explicit stop, then autostarted PID %d",
		oldVersion, newVersion, oldPID, newPID)
}
