package server

import (
	"context"
	"slices"
	"testing"
)

func TestDescribeHelpUsesRegisteredMethods(t *testing.T) {
	s := NewConfig(Config{})
	defer s.Close()
	value, err := s.ServeAPI(context.Background(), Request{Method: "help.all"})
	if err != nil {
		t.Fatal(err)
	}
	help := value.(HelpCatalog)
	i := slices.IndexFunc(help.Methods, func(m HelpMethod) bool { return m.Name == "server.pairing.open" })
	if i < 0 || !help.Methods[i].Local || len(help.Methods[i].InputSchema) == 0 {
		t.Fatalf("missing registered local method or schema")
	}
	if len(help.BlockTypes) != 0 {
		t.Fatalf("reported unconfigured block types")
	}
}
