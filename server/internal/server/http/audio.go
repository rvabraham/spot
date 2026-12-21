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
	"time"

	"github.com/rvabraham/spot/server/internal/netapi"
	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

const audioCreatorName = "com.superlogical.audio"

type audioBlock string

func (audioBlock) Close() error { return nil }

func audioCreator() session.Option {
	return session.WithCreators(session.NewCreator(audioCreatorName,
		func(_ context.Context, record session.BlockRecord) (session.BlockImplementation, error) {
			return audioBlock(strings.TrimPrefix(record.Flavor, audioCreatorName+".")), nil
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

func (b audioBlock) CallAPI(ctx context.Context, method string, args json.RawMessage) (any, error) {
	if method != "status" {
		return nil, &session.MethodNotFoundError{Method: method}
	}
	if err := netapi.DecodeArgs(args, &struct{}{}); err != nil {
		return nil, err
	}
	backend := "none"
	code, message := "unsupported", "This Spot build does not support audio on this platform."
	if runtime.GOOS == "linux" {
		backend = "pipe_source"
		if b == "speaker" {
			backend = "pipe_sink"
		}
		if localSoundServer(ctx) {
			code, message = "unsupported", "This Spot build does not support streaming to the local sound server."
		} else {
			code = "sound_server_unavailable"
			message = "No PipeWire or PulseAudio server is running for this account. Install PipeWire with its PulseAudio service and WirePlumber, start them for this account, and enable lingering so they keep running while you are logged out."
		}
	}
	result := map[string]any{
		"flavor": b, "backend": backend, "ready": false, "listening": false,
		"problems": []map[string]string{{"code": code, "message": message}},
	}
	if owner, _ := ctx.Value(audioOwnerKey{}).(string); owner != "" {
		result["source"] = map[string]any{"client_id": owner, "streaming": false}
	}
	return result, nil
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
