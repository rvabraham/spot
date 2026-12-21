package server

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func TestDataInbound(t *testing.T) {
	t.Run("attach and read", func(t *testing.T) {
		var in dataInbound
		in.attach(strings.NewReader("payload"))
		got, err := io.ReadAll(&in)
		if err != nil || string(got) != "payload" {
			t.Fatalf("read %q, %v", got, err)
		}
		in.closeRead()
	})
	t.Run("failure", func(t *testing.T) {
		var in dataInbound
		want := errors.New("stream failed")
		in.fail(want)
		if _, err := in.Read(make([]byte, 1)); !errors.Is(err, want) {
			t.Fatalf("read error = %v", err)
		}
	})
}
