package http

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rvabraham/spot/server/internal/session"
)

type audioDevice struct {
	flavor string
	mu     sync.Mutex
	users  int
	module string
	anchor *os.File
	busy   bool
}

func (d *audioDevice) retain() {
	d.mu.Lock()
	d.users++
	d.mu.Unlock()
}

func (d *audioDevice) release() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.users--
	if d.users == 0 {
		d.unload()
	}
}

func (d *audioDevice) unload() {
	if d.anchor == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, _ = pulse(ctx, "unload-module", d.module)
	_ = d.anchor.Close()
	_ = os.RemoveAll(filepath.Dir(d.anchor.Name()))
	d.anchor, d.module = nil, ""
}

func (d *audioDevice) description() string {
	if d.flavor == "microphone" {
		return "Spot Microphone"
	}
	return "Spot Speaker"
}

func pulse(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "pactl", args...).Output()
}

func (d *audioDevice) status(ctx context.Context) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.statusLocked(ctx)
}

func (d *audioDevice) statusLocked(ctx context.Context) (bool, error) {
	kind, rate, channels := "source", "16000", "1"
	if d.flavor == "speaker" {
		kind, rate, channels = "sink", "48000", "2"
	}
	name := "spot_" + d.flavor
	if d.anchor != nil {
		data, err := pulse(ctx, "list", "short", kind+"s")
		if err != nil {
			return false, err
		}
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 3 && fields[1] == name {
				return fields[len(fields)-1] == "RUNNING", nil
			}
		}
		if d.busy {
			return false, errors.New("the sound server removed the device")
		}
		d.unload()
	}
	dir, err := os.MkdirTemp("", "spot-audio-")
	if err != nil {
		return false, err
	}
	path := filepath.Join(dir, "pcm")
	args := []string{"load-module", "module-pipe-" + kind, kind + "_name=" + name,
		"file=" + strconv.Quote(path), "format=s16le", "rate=" + rate, "channels=" + channels,
		kind + "_properties=\"device.description='" + d.description() + "' priority.session=2500\""}
	if kind == "sink" {
		args = append(args, "use_system_clock_for_timing=yes")
	}
	output, err := pulse(ctx, args...)
	if err != nil {
		_ = os.RemoveAll(dir)
		return false, err
	}
	module := strings.TrimSpace(string(output))
	file, err := openAudioFIFO(path)
	if err != nil {
		_, _ = pulse(ctx, "unload-module", module)
		_ = os.RemoveAll(dir)
		return false, err
	}
	d.module, d.anchor = module, file
	return false, nil
}

func (d *audioDevice) reserve(ctx context.Context) (*os.File, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if d.users == 0 {
		return nil, session.ErrBlockNotFound
	}
	if d.busy {
		return nil, errors.New("the audio device already has a stream")
	}
	if _, err := d.statusLocked(ctx); err != nil {
		return nil, err
	}
	file, err := openAudioFIFO(d.anchor.Name())
	if err == nil {
		d.busy = true
	}
	return file, err
}

func (b *audioBlock) stream(ctx context.Context, block *session.Block, owner string, stream *dataStream, notify func()) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	file, err := b.device.reserve(ctx)
	if err != nil {
		return err
	}
	defer func() {
		_ = file.Close()
		b.device.mu.Lock()
		b.device.busy = false
		b.device.mu.Unlock()
	}()
	b.mu.Lock()
	if block.Owner() != owner {
		b.mu.Unlock()
		return errors.New("the client no longer owns the audio block")
	}
	b.owner, b.stop = owner, cancel
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.owner, b.stop = "", nil
		b.mu.Unlock()
		if ctx.Err() == nil {
			notify()
		}
	}()
	stop := context.AfterFunc(ctx, func() {
		_ = file.Close()
		stream.reader.CancelRead(ctx.Err())
		stream.conn.CloseNow()
	})
	defer stop()
	notify()
	if b.flavor == "microphone" {
		return audioCopy(file, stream, 640)
	}
	ended := make(chan error, 1)
	go func() {
		_, err := io.Copy(io.Discard, stream)
		ended <- err
		_ = file.Close()
	}()
	err = copySpeakerPCM(stream, file)
	select {
	case receiveErr := <-ended:
		return receiveErr
	default:
		return err
	}
}

func copySpeakerPCM(dst io.Writer, src io.Reader) error {
	var pcm [3840]byte
	for {
		n, err := src.Read(pcm[:])
		for _, sampleByte := range pcm[:n] {
			if sampleByte != 0 {
				if _, writeErr := dst.Write(pcm[:n]); writeErr != nil {
					return writeErr
				}
				break
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
