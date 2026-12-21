package cli

import (
	"io"
	"log/slog"
	"os"
	"reflect"
	"runtime"
	"testing"
)

func TestDevicePolicyListenerRestrictions(t *testing.T) {
	report := parseDevicePolicy([]byte(`{
		// Network listeners are managed, but extra Unix sockets are allowed.
		"version": 1, "managed_by": "an /* administrator */",
		"allow_remote_access": false, "allow_network_plugins": true,
		"websocket_origins": ["https://allowed.example", /* okay */],
	}`), nil)
	if !report.Managed || report.ManagedBy != "an /* administrator */" || report.Stores[0].State != "valid" ||
		report.Remote.Allowed || report.Anonymous.Allowed || report.Tailscale.Allowed || report.Pairing.Allowed || report.Plugins.Allowed {
		t.Fatalf("unexpected device policy: %+v", report)
	}
	listeners := serverListeners{
		extra:     []string{"http://127.0.0.1:0", "unix:///tmp/another.sock"},
		origins:   []string{"https://ALLOWED.example", "https://other.example"},
		anonymous: true,
	}
	listeners.applyDevicePolicy(report, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if listeners.anonymous || !reflect.DeepEqual(listeners.extra, []string{"unix:///tmp/another.sock"}) ||
		!reflect.DeepEqual(listeners.origins, []string{"https://ALLOWED.example"}) {
		t.Fatalf("unexpected listener policy: %+v", listeners)
	}
	if report.serverReport().Stores[0].Policy != nil || report.Stores[0].Policy == nil {
		t.Fatal("raw policy was exposed to the wire or removed from the local report")
	}
}

func TestDevicePolicyFailsClosed(t *testing.T) {
	for _, doc := range []string{
		`{"version":2}`,
		`{"version":1,"allow_anonymous":null}`,
		`{"version":1,"websocket_origins":[null]}`,
		`{"version":1,"allow_remote_access":false,"allow_remote_access":true}`,
		`{"version":1,,}`,
		`{"version":1,"minimum_version":""}`,
	} {
		report := parseDevicePolicy([]byte(doc), nil)
		if report.Stores[0].State != "untrusted" || report.Remote.Allowed || report.Origins.Any {
			t.Fatalf("%s did not fail closed: %+v", doc, report)
		}
	}
	absent := parseDevicePolicy(nil, os.ErrNotExist)
	if absent.Managed || !absent.Anonymous.Allowed || !absent.Origins.Any {
		t.Fatalf("absent policy restricted features: %+v", absent)
	}
}

func TestMacOSDevicePolicyStatus(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS device policy")
	}
	const path = "/Library/Application Support/spot/device-policy.jsonc"
	absent := parseDevicePolicy(nil, os.ErrNotExist)
	if got := absent.serverReport(); got.Managed || len(got.Stores) != 0 || !got.Anonymous.Allowed {
		t.Fatalf("unexpected unmanaged status: %+v", got)
	}
	managed := parseDevicePolicy([]byte(`{"version":1,"allow_anonymous":false}`), nil)
	got := managed.serverReport()
	if !got.Managed || got.Anonymous.Allowed || got.Anonymous.Store != path ||
		len(got.Stores) != 1 || got.Stores[0].State != "valid" || got.Stores[0].Policy != nil {
		t.Fatalf("unexpected managed status: %+v", got)
	}
}
