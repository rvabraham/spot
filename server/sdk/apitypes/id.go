package apitypes

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
)

type (
	BlockID   struct{ typedID[blockIDKind] }
	WindowID  struct{ typedID[windowIDKind] }
	LayerID   struct{ typedID[layerIDKind] }
	SplitID   struct{ typedID[splitIDKind] }
	SessionID struct{ typedID[sessionIDKind] }
)

type (
	blockIDKind   struct{}
	windowIDKind  struct{}
	layerIDKind   struct{}
	splitIDKind   struct{}
	sessionIDKind struct{}
)

func (blockIDKind) Prefix() string   { return "block" }
func (windowIDKind) Prefix() string  { return "window" }
func (layerIDKind) Prefix() string   { return "layer" }
func (splitIDKind) Prefix() string   { return "split" }
func (sessionIDKind) Prefix() string { return "session" }

type typedID[K interface{ Prefix() string }] struct {
	uuid [16]byte
}

func (id typedID[K]) String() string {
	var kind K
	u := id.uuid
	var s [36]byte
	hex.Encode(s[:8], u[:4])
	hex.Encode(s[9:13], u[4:6])
	hex.Encode(s[14:18], u[6:8])
	hex.Encode(s[19:23], u[8:10])
	hex.Encode(s[24:], u[10:])
	s[8], s[13], s[18], s[23] = '-', '-', '-', '-'
	return kind.Prefix() + ":" + string(s[:])
}

func (id typedID[K]) IsZero() bool { return id.uuid == [16]byte{} }

func (id typedID[K]) MarshalJSON() ([]byte, error) {
	if id.IsZero() {
		return []byte("null"), nil
	}
	return json.Marshal(id.String())
}

func (id *typedID[K]) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*id = typedID[K]{}
		return nil
	}
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	var kind K
	prefix := kind.Prefix() + ":"
	uuid, ok := strings.CutPrefix(value, prefix)
	if !ok {
		return fmt.Errorf("%s ID must start with %q: %q", kind.Prefix(), prefix, value)
	}
	// ? Standalone parser for canonical UUIDs, not the dependency's extended forms.
	if len(uuid) != 36 || strings.Count(uuid, "-") != 4 || uuid[8] != '-' || uuid[13] != '-' || uuid[18] != '-' || uuid[23] != '-' {
		return fmt.Errorf("invalid %s ID UUID: %q", kind.Prefix(), uuid)
	}
	var result typedID[K]
	if _, err := hex.Decode(result.uuid[:], []byte(strings.ReplaceAll(uuid, "-", ""))); err != nil {
		return fmt.Errorf("invalid %s ID UUID: %w", kind.Prefix(), err)
	}
	*id = result
	return nil
}

var uuidClock struct {
	sync.Mutex
	last int64
}

// ? Standalone equivalent of the dependency's UUIDv7 clock and random-byte path.
func newTypedID[K interface{ Prefix() string }]() typedID[K] {
	var id typedID[K]
	if _, err := rand.Read(id.uuid[:]); err != nil {
		panic(err)
	}
	uuidClock.Lock()
	ns := time.Now().UnixNano()
	ms := ns / int64(time.Millisecond)
	tick := ms<<12 | (ns-ms*int64(time.Millisecond))>>8
	if tick <= uuidClock.last {
		tick = uuidClock.last + 1
	}
	uuidClock.last = tick
	uuidClock.Unlock()
	stamp := uint64(tick >> 12)
	for j := 5; j >= 0; j-- {
		id.uuid[j] = byte(stamp)
		stamp >>= 8
	}
	id.uuid[6] = 0x70 | byte(tick>>8)&0x0f
	id.uuid[7] = byte(tick)
	id.uuid[8] = 0x80 | id.uuid[8]&0x3f
	return id
}

func NewSessionID() SessionID { return SessionID{newTypedID[sessionIDKind]()} }

func NewBlockID() BlockID { return BlockID{newTypedID[blockIDKind]()} }

func NewWindowID() WindowID { return WindowID{newTypedID[windowIDKind]()} }

func NewSplitID() SplitID { return SplitID{newTypedID[splitIDKind]()} }

func NewLayerID() LayerID { return LayerID{newTypedID[layerIDKind]()} }
