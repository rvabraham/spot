package session

import (
	"errors"
	"strings"
	"testing"

	"github.com/rvabraham/spot/server/internal/layout"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func TestDecodeRecord(t *testing.T) {
	const id = "session:00000000-0000-7000-8000-000000000001"
	record, err := DecodeRecord([]byte(`{"version":1,"session_id":"` + id + `","view_revision":12}`))
	if err != nil || record.SessionID.String() != id || record.ViewRevision != 12 {
		t.Fatalf("DecodeRecord() = %+v, %v", record, err)
	}
	if _, err := DecodeRecord([]byte(`{"version":2,"session_id":123}`)); !errors.Is(err, ErrNewerRecord) {
		t.Fatalf("future record should fail version check before ID decoding: %v", err)
	}
	if _, err := DecodeRecord([]byte(`{"version":0}`)); err == nil ||
		err.Error() != "session record has version 0, but this build reads only version 1" {
		t.Fatalf("old record error = %v", err)
	}
	if _, err := DecodeRecord([]byte(`{"version":1,"session_id":123}`)); err == nil ||
		!strings.HasPrefix(err.Error(), "decoding session record: ") {
		t.Fatalf("invalid record error = %v", err)
	}
}

func TestNodeRecordPrune(t *testing.T) {
	record, err := DecodeRecord([]byte(`{"version":1,"windows":[{"tiled":{"root":{"split":{
		"direction":"vertical","ratio":0.25,
		"before":{"block_id":"block:00000000-0000-7000-8000-000000000001"},
		"after":{"block_id":"block:00000000-0000-7000-8000-000000000002"}
	}}}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	root := record.Windows[0].Tiled.Root
	if root.count() != 2 || root.Split.direction() != layout.Vertical {
		t.Fatalf("unexpected root: %+v", root)
	}
	want := root.Split.After.BlockID
	pruned := root.prune(func(id apitypes.BlockID) bool { return id == want })
	if pruned.count() != 1 || pruned.BlockID != want || pruned.Split != nil || root.count() != 2 {
		t.Fatalf("unexpected pruned root: %+v", pruned)
	}
}
