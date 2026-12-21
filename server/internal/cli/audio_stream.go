package cli

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	control "github.com/rvabraham/spot/server/internal/server/http"
	"github.com/spf13/cobra"
)

type audioStreamOptions struct {
	path     string
	wait     bool
	duration time.Duration
	input    io.Reader
}

func (t *endpoint) openAudioStream(ctx context.Context, protocol, ticket string) (*control.BytesClient, error) {
	dialCtx, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()
	if socket, ok := strings.CutPrefix(t.server, "unix://"); ok {
		return control.OpenUnixAudio(dialCtx, ctx, socket, protocol, ticket)
	}
	endpoint, err := t.url("/api/data")
	if err != nil {
		return nil, err
	}
	return control.OpenAudio(dialCtx, ctx, endpoint.String(), protocol, ticket, t.controlOptions())
}

func waitAudioTick(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func sendMicrophone(cmd *cobra.Command, stream *control.BytesClient, src io.Reader) error {
	start := time.Now()
	var buffer [640]byte
	var total int64
	for {
		n, err := io.ReadFull(src, buffer[:])
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return err
		}
		if n%2 != 0 {
			return errors.New("microphone PCM ended with an incomplete sample")
		}
		if n != 0 {
			delay := time.Until(start.Add(audioDuration(total, 32000)))
			if delay > 0 {
				if err := waitAudioTick(cmd.Context(), delay); err != nil {
					return err
				}
			}
			if _, err := stream.Write(buffer[:n]); err != nil {
				return err
			}
			total += int64(n)
		}
		if err != nil {
			break
		}
	}
	if err := stream.CloseWrite(); err != nil {
		return err
	}
	if _, err := io.Copy(io.Discard, stream); err != nil {
		return err
	}
	cmd.PrintErrf("played %.1fs into Spot Microphone in %.1fs\n", audioDuration(total, 32000).Seconds(), time.Since(start).Seconds())
	return nil
}

func audioDuration(n, bytesPerSecond int64) time.Duration {
	return time.Duration(n/bytesPerSecond)*time.Second + time.Duration(n%bytesPerSecond)*time.Second/time.Duration(bytesPerSecond)
}

func recordSpeaker(cmd *cobra.Command, stream *control.BytesClient, opts *audioStreamOptions) error {
	cmd.PrintErrf("recording Spot Speaker for %s…\n", opts.duration)
	timer := time.AfterFunc(opts.duration, func() { _ = stream.CloseWrite() })
	defer timer.Stop()
	n, err := writeSpeakerWAV(opts.path, stream)
	if err != nil {
		return err
	}
	cmd.PrintErrf("saved %.1fs of Spot Speaker to %s\n", audioDuration(n, 192000).Seconds(), opts.path)
	return nil
}

func writeSpeakerWAV(path string, stream io.Reader) (int64, error) {
	var firstFrame [4]byte
	if _, err := io.ReadFull(stream, firstFrame[:]); err != nil {
		switch err {
		case io.EOF:
			return 0, errors.New("the stream ended with aborted")
		case io.ErrUnexpectedEOF:
			return 0, errors.New("speaker PCM ended with an incomplete sample")
		default:
			return 0, err
		}
	}
	file, err := os.Create(path)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	if _, err := file.Write(waveHeader(0)); err != nil {
		return 0, err
	}
	if _, err := file.Write(firstFrame[:]); err != nil {
		return 0, err
	}
	const maxWavePCM = (1<<32 - 1 - 36) &^ 3
	n, err := io.Copy(file, io.LimitReader(stream, maxWavePCM-int64(len(firstFrame))))
	if err != nil {
		return 0, err
	}
	n += int64(len(firstFrame))
	if n%4 != 0 {
		return 0, errors.New("speaker PCM ended with an incomplete sample")
	}
	if _, err := file.WriteAt(waveHeader(uint32(n)), 0); err != nil {
		return 0, err
	}
	return n, file.Close()
}

func waveHeader(bytes uint32) []byte {
	h := []byte("RIFF\x00\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x02\x00\x80\xbb\x00\x00\x00\xee\x02\x00\x04\x00\x10\x00data\x00\x00\x00\x00")
	binary.LittleEndian.PutUint32(h[4:], 36+bytes)
	binary.LittleEndian.PutUint32(h[40:], bytes)
	return h
}

func openMicrophoneWAV(path string) (io.Reader, func() error, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	input, err := microphoneWAV(file)
	if err != nil {
		_ = file.Close()
		return nil, nil, fmt.Errorf("%s %w", path, err)
	}
	return input, file.Close, nil
}

func microphoneWAV(file io.ReadSeeker) (io.Reader, error) {
	var header [12]byte
	invalid := errors.New("is not a WAV file")
	if _, err := io.ReadFull(file, header[:]); err != nil || string(header[:4]) != "RIFF" || string(header[8:]) != "WAVE" {
		return nil, invalid
	}
	var format bool
	for {
		var chunk [8]byte
		if _, err := io.ReadFull(file, chunk[:]); err != nil {
			return nil, invalid
		}
		size := int64(binary.LittleEndian.Uint32(chunk[4:]))
		switch string(chunk[:4]) {
		case "fmt ":
			var fields [16]byte
			if size < int64(len(fields)) {
				return nil, invalid
			}
			if _, err := io.ReadFull(file, fields[:]); err != nil {
				return nil, invalid
			}
			u16, u32 := binary.LittleEndian.Uint16, binary.LittleEndian.Uint32
			if u16(fields[:]) != 1 || u16(fields[2:]) != 1 || u32(fields[4:]) != 16000 || u16(fields[14:]) != 16 {
				return nil, errors.New("must contain 16 kHz mono signed 16-bit PCM")
			}
			format = true
			size -= int64(len(fields))
		case "data":
			if !format || size%2 != 0 {
				return nil, invalid
			}
			return io.LimitReader(file, size), nil
		}
		if _, err := file.Seek(size+size%2, io.SeekCurrent); err != nil {
			return nil, invalid
		}
	}
}
