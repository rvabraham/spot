package http

import (
	"context"
	"errors"
	"io"
	"regexp"
	"time"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

const blockDataTicketTTL = 60 * time.Second

// ? Fixture refs are bounded ASCII names.
var blockDataRef = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9:_./-]{0,127}$`)

func connectBlockData(ctx context.Context, sess *session.Session, args struct {
	blockTarget
	Ref         string `json:"data_ref_id"`
	Subprotocol string `json:"subprotocol"`
}) (any, error) {
	if args.BlockID.IsZero() || !blockDataRef.MatchString(args.Ref) {
		return nil, errors.New("bad_request: block_id and valid data_ref_id are required")
	}
	scope, _ := ctx.Value(connectionKey{}).(*connectionScope)
	if scope == nil || scope.data == nil || scope.attached[args.SessionID] != sess {
		return nil, errors.New("conflict: client is not attached")
	}
	return scope.issueBlockData(sess, args.BlockID, args.Ref, args.Subprotocol)
}

func (scope *connectionScope) issueBlockData(sess *session.Session, block apitypes.BlockID, ref, protocol string) (fileTicketResult, error) {
	switch protocol {
	case TerminalProtocol:
		return scope.issueTerminalData(sess, block, ref)
	case MicrophoneProtocol, SpeakerProtocol:
		return scope.issueAudioData(sess, block, ref, protocol)
	case "", BytesProtocol, pluginBytesProtocol:
	default:
		return fileTicketResult{}, errors.New("not_supported: unknown data subprotocol")
	}
	if entry, ok := scope.dropRefs[ref]; ok {
		if entry.block != block || entry.session != sess.ID() {
			return fileTicketResult{}, errors.New("not_supported: unknown block data ref")
		}
		delete(scope.dropRefs, ref)
		return scope.issueDropData(entry)
	}
	if err := sess.HasBlockData(block); err != nil {
		return fileTicketResult{}, err
	}
	longLived, pluginStream := false, false
	err := sess.WithBlockImplementation(block, func(impl session.BlockImplementation) error {
		if plugin, ok := impl.(*pluginBlock); ok {
			if !plugin.supportsData() {
				return session.ErrBlockNotFound
			}
			longLived = true
			pluginStream = true
		} else if protocol == pluginBytesProtocol {
			return session.ErrBlockNotFound
		}
		if tunnel, ok := impl.(*tunnelBlock); ok {
			longLived = true
			tunnel.mu.Lock()
			defer tunnel.mu.Unlock()
			return tunnel.validateStream(scope.id, ref)
		}
		return nil
	})
	if err != nil {
		return fileTicketResult{}, err
	}
	ticket, err := scope.data.issue(dataTicket{
		owner: scope.id, ttl: blockDataTicketTTL, longLived: longLived, protocol: protocol, pluginStream: pluginStream,
		transfer: func(ctx context.Context, stream *dataStream) error {
			ctx = context.WithValue(ctx, tunnelClientKey{}, scope.id)
			ctx = context.WithValue(ctx, pluginStreamKey{}, pluginStreamRequest{client: scope.id, protocol: protocol, nonce: stream.nonce})
			return sess.ServeBlockData(ctx, block, ref, func(ctx context.Context) io.ReadWriter {
				stream.ctx = ctx
				return stream
			})
		},
	})
	return fileTicketResult{ticket, blockDataTicketTTL.Milliseconds()}, err
}
