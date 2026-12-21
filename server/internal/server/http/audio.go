package http

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/rvabraham/spot/server/internal/netapi"
	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

const audioCreatorName = "com.superlogical.audio"

type audioBlock struct {
	ctx    context.Context
	flavor string
	device *audioDevice
	mu     sync.Mutex
	owner  string
	stop   context.CancelFunc
}

func (b *audioBlock) Close() error {
	b.device.release()
	return nil
}

func audioCreator() session.Option {
	microphone, speaker := &audioDevice{flavor: "microphone"}, &audioDevice{flavor: "speaker"}
	return session.WithCreators(session.NewCreator(audioCreatorName,
		func(ctx context.Context, record session.BlockRecord) (session.BlockImplementation, error) {
			flavor := strings.TrimPrefix(record.Flavor, audioCreatorName+".")
			device := microphone
			if flavor == "speaker" {
				device = speaker
			}
			device.retain()
			return &audioBlock{ctx: ctx, flavor: flavor, device: device}, nil
		}, session.CreatorInfo{Title: "Audio"},
		map[string]session.CreatorFlavor{
			audioCreatorName + ".microphone": {Title: "Microphone"},
			audioCreatorName + ".speaker":    {Title: "Speaker"},
		}, nil))
}

func (s *SessionControl) audioStatus(ctx context.Context, sess *session.Session, id apitypes.BlockID, args json.RawMessage) (any, error) {
	const method = audioCreatorName + ".status"
	if id.IsZero() {
		return nil, &netapi.CodeError{Code: "bad_request", Err: fmt.Errorf("block_id is required")}
	}
	block, ok := sess.Block(id)
	if !ok {
		return nil, &netapi.CodeError{Code: "not_found", Err: fmt.Errorf("block %s not found", id)}
	}
	if block.CreatorName() != audioCreatorName {
		return nil, &netapi.CodeError{Code: "conflict", Err: fmt.Errorf("%s is for %s blocks, but block %s is a %s block", method, audioCreatorName, id, block.CreatorName())}
	}
	if scope, _ := ctx.Value(connectionKey{}).(*connectionScope); scope == nil || scope.attached[sess.ID()] != sess {
		return nil, &netapi.CodeError{Code: "conflict", Err: fmt.Errorf("stream is not attached to session %s", sess.ID())}
	}
	return callBlockMethod(context.WithValue(ctx, audioOwnerKey{}, block.Owner()), sess, id, audioCreatorName, "status", args)
}

type audioOwnerKey struct{}

func (b *audioBlock) CallAPI(ctx context.Context, method string, args json.RawMessage) (any, error) {
	if method != "status" {
		return nil, &session.MethodNotFoundError{Method: method}
	}
	if err := netapi.DecodeArgs(args, &struct{}{}); err != nil {
		return nil, err
	}
	owner, _ := ctx.Value(audioOwnerKey{}).(string)
	return b.status(ctx, owner), nil
}

func (b *audioBlock) status(ctx context.Context, owner string) map[string]any {
	backend := "none"
	ready, active := false, false
	code, message := "unsupported", "This Spot build does not support audio on this platform."
	if runtime.GOOS == "linux" {
		backend = "pipe_source"
		if b.flavor == "speaker" {
			backend = "pipe_sink"
		}
		if localSoundServer(ctx) {
			var err error
			active, err = b.device.status(ctx)
			if err == nil {
				ready = true
			} else {
				code, message = "unsupported", fmt.Sprintf("Could not open the audio device: %v", err)
			}
		} else {
			code = "sound_server_unavailable"
			message = "No PipeWire or PulseAudio server is running for this account. Install PipeWire with its PulseAudio service and WirePlumber, start them for this account, and enable lingering so they keep running while you are logged out."
		}
	}
	result := map[string]any{
		"flavor": b.flavor, "backend": backend, "ready": ready, "listening": active && b.flavor == "microphone",
	}
	if ready {
		result["device"] = b.device.description()
	} else {
		result["problems"] = []map[string]string{{"code": code, "message": message}}
	}
	if b.flavor == "speaker" && active {
		result["playing"] = true
	}
	if owner != "" {
		b.mu.Lock()
		result["source"] = map[string]any{"client_id": owner, "streaming": b.owner == owner}
		b.mu.Unlock()
	}
	return result
}

func (b *audioBlock) SessionEvent(_ context.Context, event apitypes.SessionEventPayload) {
	change, ok := event.(apitypes.BlockOwnerChanged)
	if !ok {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stop != nil && b.owner != change.Owner {
		b.stop()
	}
}

func localSoundServer(ctx context.Context) bool {
	var sockets []string
	if configured, ok := strings.CutPrefix(os.Getenv("PULSE_SERVER"), "unix:"); ok {
		sockets = append(sockets, configured)
	}
	if runtimeDir := os.Getenv("XDG_RUNTIME_DIR"); runtimeDir != "" {
		sockets = append(sockets, filepath.Join(runtimeDir, "pulse", "native"))
	}
	dialer := net.Dialer{Timeout: 100 * time.Millisecond}
	for _, path := range sockets {
		conn, err := dialer.DialContext(ctx, "unix", path)
		if err == nil {
			_ = conn.Close()
			return true
		}
	}
	return false
}
