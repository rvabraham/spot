package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"reflect"
	"runtime"
	"testing"

	control "github.com/rvabraham/spot/server/internal/server/http"
)

func TestMacOSDevicePolicyMerge(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS device policy")
	}
	file := policyStore{Kind: "file", Location: devicePolicyPath}
	profile := policyStore{Kind: "profile", Location: "com.rvabraham.spot:SpotDevicePolicy", Scope: "system"}
	for _, tt := range []struct {
		name, file, profile, source string
		profileErr                  error
		origins                     []string
		untrusted                   bool
	}{
		{"conflicts", `{"version":1,"allow_anonymous":true,"allow_pairing":false,"websocket_origins":["B.example","a.example"]}`, `{"version":1,"allow_anonymous":false,"allow_pairing":true,"websocket_origins":["b.example"]}`, profile.Location, nil, []string{"B.example"}, false},
		{"both deny", `{"version":1,"allow_anonymous":false,"allow_pairing":false,"websocket_origins":["a.example"]}`, `{"version":1,"allow_anonymous":false,"websocket_origins":["b.example"]}`, file.Location, nil, []string{}, false},
		{"invalid profile JSON", `{"version":1,"allow_anonymous":true}`, `{"version":1,"allow_anonymous":false,"allow_pairing":{}}`, profile.Location, nil, []string{}, true},
		{"mixed profile origins", `{"version":1,"allow_anonymous":true}`, `{"version":1,"websocket_origins":["b.example",false]}`, profile.Location, nil, []string{}, true},
		{"non-string profile", `{"version":1,"allow_anonymous":true}`, "", profile.Location, errors.New("not a string"), []string{}, true},
		{"profile version floor", `{"version":1,"allow_anonymous":false}`, `{"version":1,"minimum_version":"999.0.0"}`, profile.Location, nil, []string{}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			report := parsePolicyStore(file, []byte(tt.file), nil)
			report.merge(parsePolicyStore(profile, []byte(tt.profile), tt.profileErr))
			report.applyRemoteRestriction()
			if !report.Managed || report.Anonymous.Allowed || report.Anonymous.Store != tt.source || report.Pairing.Allowed ||
				report.Origins.Any || !reflect.DeepEqual(*report.Origins.Patterns, tt.origins) {
				t.Fatalf("unexpected effective policy: %+v", report)
			}
			wire := report.serverReport()
			if len(wire.Stores) != 2 || wire.Stores[1].Scope != "system" || wire.Stores[1].Policy != nil ||
				(wire.Stores[1].State == "untrusted") != tt.untrusted {
				t.Fatalf("unexpected wire stores: %+v", wire.Stores)
			}
		})
	}
}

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
	disabled := listeners.applyDevicePolicy(report, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if listeners.anonymous || !reflect.DeepEqual(listeners.extra, []string{"unix:///tmp/another.sock"}) ||
		!reflect.DeepEqual(listeners.origins, []string{"https://ALLOWED.example"}) {
		t.Fatalf("unexpected listener policy: %+v", listeners)
	}
	if report.serverReport().Stores[0].Policy != nil || report.Stores[0].Policy == nil {
		t.Fatal("raw policy was exposed to the wire or removed from the local report")
	}
	if runtime.GOOS == "darwin" && (len(disabled) != 3 || disabled[1].Name != "http://127.0.0.1:0" ||
		disabled[1].Key != "allow_remote_access" || disabled[1].Store != devicePolicyPath ||
		disabled[2].Setting != "websocket_origins") {
		t.Fatalf("unexpected disabled settings: %+v", disabled)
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

func TestMacOSDevicePolicyIsOnlyIncludedInDetailedStatus(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS device policy")
	}
	policy := parseDevicePolicy([]byte(`{"version":1,"allow_anonymous":false}`), nil)
	handler := control.Control{Methods: map[string]control.Method{
		"server.status": func(context.Context, json.RawMessage) (any, error) {
			return map[string]any{"pid": 1}, nil
		},
	}}
	installPolicyStatus(&handler, policy, nil)
	for _, args := range []json.RawMessage{nil, json.RawMessage("{}"), macOSStatusDetails} {
		value, err := handler.Methods["server.status"](context.Background(), args)
		if err != nil {
			t.Fatal(err)
		}
		_, present := value.(map[string]any)["device_policy"]
		if present != (string(args) == string(macOSStatusDetails)) {
			t.Fatalf("unexpected policy presence for %q: %v", args, present)
		}
	}
}
