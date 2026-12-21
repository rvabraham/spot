package http

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/rvabraham/spot/server/internal/script/lualib"
)

func TestPluginProcess(t *testing.T) {
	if os.Getenv("SPOT_TEST_PLUGIN_PROCESS") == "1" {
		in := os.NewFile(3, "requests")
		out := os.NewFile(4, "replies")
		read, write := json.NewDecoder(in), json.NewEncoder(out)
		var hello pluginMessage
		if os.Getenv("REX_PLUGIN_PIPES") != "3,4" || read.Decode(&hello) != nil || hello["type"] != "hello" {
			os.Exit(2)
		}
		_ = write.Encode(pluginMessage{"type": "welcome", "api_revision": 57, "version": "test", "creators": []any{}})
		for {
			var msg pluginMessage
			if read.Decode(&msg) != nil {
				os.Exit(3)
			}
			switch msg["type"] {
			case "test":
				_ = write.Encode(pluginMessage{"type": "reply", "id": msg["id"], "result": msg["value"]})
			case "stopping":
			case "shutdown":
				if msg["grace_ms"] == 1000.0 {
					os.Exit(0)
				}
				os.Exit(4)
			default:
				os.Exit(5)
			}
		}
	}
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("external block plugins require inherited pipes")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	decl := lualib.PluginDeclaration{Command: []string{exe, "-test.run=^TestPluginProcess$"}, Env: []string{"SPOT_TEST_PLUGIN_PROCESS=1"}}
	p, welcome, err := startPlugin(context.Background(), decl, pluginMessage{"type": "hello"}, io.Discard, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.shutdown(time.Second, true)
	if welcome.Version != "test" || welcome.Revision != 57 {
		t.Fatalf("welcome: %+v", welcome)
	}
	for _, value := range []string{"first", "second"} {
		raw, err := p.request(context.Background(), time.Second, pluginMessage{"type": "test", "value": value})
		var got string
		if err != nil || json.Unmarshal(raw, &got) != nil || got != value {
			t.Fatalf("request %q: %s, %v", value, raw, err)
		}
	}
	p.shutdown(time.Second, true)
	if !p.cmd.ProcessState.Success() {
		t.Fatalf("child: %s", p.cmd.ProcessState)
	}
}
