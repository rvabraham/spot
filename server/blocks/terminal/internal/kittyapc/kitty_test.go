package kittyapc

import (
	"bytes"
	"testing"
)

func TestInspectAndRewriteTransmission(t *testing.T) {
	control := []byte("\x1b_Ga=t,t=f,f=24,s=1,v=1,i=123;")
	if got := Decide(control[:len(control)-1]); got != NeedMore {
		t.Fatalf("incomplete control: %v", got)
	}
	if got := Decide(control); got != Hold {
		t.Fatalf("file transfer: %v", got)
	}
	raw := append(bytes.Clone(control), "L3RtcC9h\x1b\\"...)
	tx, ok := Inspect(raw)
	if !ok || tx.Medium != 'f' || string(tx.Payload) != "L3RtcC9h" || !tx.Compressible() {
		t.Fatalf("inspect: %+v, %v", tx, ok)
	}
	out := tx.AppendDirectQuery(nil, []byte("eHl6"), true)
	query, ok := Inspect(out)
	if !ok || query.Control.byteValue('a', 0) != 'q' || query.Medium != 'd' || query.Compressible() {
		t.Fatalf("query rewrite: %q", out)
	}
	if got := string(tx.AppendErrorResponse(nil, "EINVAL: invalid data")); got != "\x1b_Gi=123;EINVAL: invalid data\x1b\\" {
		t.Fatalf("error response %q", got)
	}
	quiet, ok := Inspect(tx.AppendQuiet(nil))
	if !ok || !quiet.SuppressesErrors() || len(quiet.AppendErrorResponse(nil, "error")) != 0 {
		t.Fatal("suppressed transfer emitted an error")
	}
}

func TestMalformedControlIsNotRewritten(t *testing.T) {
	for _, value := range []string{"i=4294967296", "i=_1", "i=1_", "aa=t", "t=f,o=x"} {
		if _, ok := Inspect([]byte("\x1b_G" + value + ";x\x1b\\")); ok {
			t.Fatalf("unexpectedly inspected %q", value)
		}
	}
}
