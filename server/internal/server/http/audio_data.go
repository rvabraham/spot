package http

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/rvabraham/spot/server/internal/localendpoint"
	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

const MicrophoneProtocol = "rex.data.audio.microphone.pcm16k.v1"
const SpeakerProtocol = "rex.data.audio.speaker.pcm48k.stereo.v1"

func isAudioProtocol(protocol string) bool {
	return protocol == MicrophoneProtocol || protocol == SpeakerProtocol
}

func OpenAudio(ctx, streamCtx context.Context, endpoint, protocol, ticket string, headers http.Header) (*BytesClient, error) {
	return openAudio(ctx, streamCtx, endpoint, protocol, ticket, headers, nil)
}

func OpenUnixAudio(ctx, streamCtx context.Context, socket, protocol, ticket string) (*BytesClient, error) {
	return openAudio(ctx, streamCtx, "ws://localhost/api/data", protocol, ticket, nil,
		localHTTPClient(localendpoint.Endpoint{Network: "unix", Address: socket}))
}

func openAudio(ctx, streamCtx context.Context, endpoint, protocol, ticket string, headers http.Header, httpClient *http.Client) (*BytesClient, error) {
	if !isAudioProtocol(protocol) {
		return nil, errors.New("invalid audio subprotocol")
	}
	key, err := base64.RawURLEncoding.DecodeString(ticket)
	if err != nil || len(key) != 16 {
		return nil, errors.New("invalid data ticket format")
	}
	client, err := openDataClient(ctx, endpoint, append([]byte{1}, key...), protocol, headers, httpClient)
	if err != nil {
		return nil, err
	}
	client.ctx = streamCtx
	client.grace = 0
	return client, nil
}

func (scope *connectionScope) issueAudioData(sess *session.Session, id apitypes.BlockID, ref, protocol string) (fileTicketResult, error) {
	if ref != "audio" {
		return fileTicketResult{}, errors.New("not_supported: unknown audio data ref")
	}
	block, ok := sess.Block(id)
	if !ok {
		return fileTicketResult{}, session.ErrBlockNotFound
	}
	if block.Owner() != scope.id {
		return fileTicketResult{}, errors.New("conflict: client does not own the audio block")
	}
	var audio *audioBlock
	if err := sess.WithBlockImplementation(id, func(impl session.BlockImplementation) error {
		audio, _ = impl.(*audioBlock)
		if audio == nil || (audio.flavor == "microphone") != (protocol == MicrophoneProtocol) {
			return errors.New("not_supported: audio subprotocol does not match the block")
		}
		return nil
	}); err != nil {
		return fileTicketResult{}, err
	}
	ticket, err := scope.data.issue(dataTicket{
		owner: scope.id, ttl: blockDataTicketTTL, longLived: true, protocol: protocol,
		transfer: func(ctx context.Context, stream *dataStream) error {
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			stopOwner := context.AfterFunc(scope.ctx, cancel)
			defer stopOwner()
			stopBlock := context.AfterFunc(audio.ctx, cancel)
			defer stopBlock()
			notify := func() {
				value := audio.status(ctx, block.Owner())
				payload, err := json.Marshal(value)
				if err == nil {
					sess.PublishBlockEvent(id, audioCreatorName, "status_changed", payload)
				}
			}
			return audio.stream(ctx, block, scope.id, stream, notify)
		},
	})
	return fileTicketResult{ticket, blockDataTicketTTL.Milliseconds()}, err
}

func audioCopy(dst io.Writer, src io.Reader, frameSize int) error {
	_, err := io.CopyBuffer(dst, struct{ io.Reader }{src}, make([]byte, frameSize))
	return err
}
