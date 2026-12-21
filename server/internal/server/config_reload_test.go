package server

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestConfigReloadKeepsLastGoodBindings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "init.lua")
	loader := NewConfigLoader(path)
	s := NewConfig(Config{ConfigLoader: loader})
	t.Cleanup(func() { _ = s.Close() })
	ctx := context.Background()
	reload := func(source string) ServerConfigReloadOutput {
		t.Helper()
		if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
		result, err := s.ServeAPI(ctx, Request{Method: "server.config_reload", Local: true})
		if err != nil {
			t.Fatal(err)
		}
		return result.(ServerConfigReloadOutput)
	}
	if _, err := s.ServeAPI(ctx, Request{Method: "server.config_reload"}); err == nil {
		t.Fatal("remote reload accepted")
	}
	first := reload(`rex.bind("ctrl+a", "test.action")`)
	before := s.configStatus()
	failed := reload("rex.bind(")
	result, err := s.ServeAPI(ctx, Request{Method: "server.status"})
	if err != nil {
		t.Fatal(err)
	}
	after := result.(ServerStatusOutput).Config
	if first.Generation != 1 || failed.Generation != 2 || len(failed.Diagnostics) != 1 ||
		after.Generation != 2 || before.Hash == "" || before.Hash != after.Hash || loader.runtime.BindingCount() != 1 {
		t.Fatalf("first=%+v failed=%+v before=%+v after=%+v", first, failed, before, after)
	}
}
