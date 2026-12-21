package cli

import (
	"strings"
	"testing"
)

func TestLaunchdServerPlist(t *testing.T) {
	got, err := launchdServerPlist("com.rvabraham.spot.server.example", []string{"/path & name/spot", "server", "run"}, []string{"PATH=/bin", "TEST=first", "TEST=<last>"}, "/tmp/a&b.log")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"<key>Label</key><string>com.rvabraham.spot.server.example</string>",
		"<string>/path &amp; name/spot</string>",
		"<key>PATH</key><string>/bin</string>",
		"<key>TEST</key><string>&lt;last&gt;</string>",
		"<key>StandardOutPath</key><string>/tmp/a&amp;b.log</string>",
		"<key>StandardErrorPath</key><string>/tmp/a&amp;b.log</string>",
		"<key>RunAtLoad</key><true/>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("plist missing %q", want)
		}
	}
	if strings.Contains(got, "first") || strings.Contains(got, "KeepAlive") {
		t.Fatalf("unexpected plist contents: %s", got)
	}
}
