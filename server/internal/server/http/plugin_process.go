package http

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/rvabraham/spot/server/internal/netapi"
	"github.com/rvabraham/spot/server/internal/script/lualib"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type pluginMessage map[string]any

type pluginReply struct {
	Type     string           `json:"type"`
	ID       uint64           `json:"id"`
	Result   json.RawMessage  `json:"result"`
	BlockID  apitypes.BlockID `json:"block_id"`
	StreamID uint64           `json:"stream_id"`
	Count    uint64           `json:"count"`
	Error    *struct {
		Code, Message string
	} `json:"error"`
}

type pluginWelcome struct {
	Type     string          `json:"type"`
	Revision int             `json:"api_revision"`
	Version  string          `json:"version"`
	Creators json.RawMessage `json:"creators"`
}

type pluginProcess struct {
	cmd      *exec.Cmd
	input    *os.File
	output   *os.File
	done     chan struct{}
	readDone chan struct{}
	ready    chan pluginWelcome
	writeMu  sync.Mutex
	mu       sync.Mutex
	next     uint64
	pending  map[uint64]chan pluginReply
}

func startPlugin(ctx context.Context, decl lualib.PluginDeclaration, hello pluginMessage, stderr io.Writer, receive func(pluginReply)) (*pluginProcess, pluginWelcome, error) {
	in, send, err := os.Pipe()
	if err != nil {
		return nil, pluginWelcome{}, err
	}
	defer in.Close()
	recv, out, err := os.Pipe()
	if err != nil {
		send.Close()
		return nil, pluginWelcome{}, err
	}
	defer out.Close()
	cmd := exec.Command(decl.Command[0], decl.Command[1:]...)
	cmd.Env = append(append(os.Environ(), decl.Env...), "REX_PLUGIN_PIPES=3,4")
	cmd.ExtraFiles = []*os.File{in, out}
	cmd.Stderr = stderr
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		send.Close()
		recv.Close()
		return nil, pluginWelcome{}, err
	}
	p := &pluginProcess{cmd: cmd, input: send, output: recv, done: make(chan struct{}), readDone: make(chan struct{}),
		ready: make(chan pluginWelcome, 1), pending: make(map[uint64]chan pluginReply)}
	go func() {
		_ = cmd.Wait()
		close(p.done)
		_ = send.Close()
		_ = recv.Close()
	}()
	go p.read(receive)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err = p.send(ctx, hello); err == nil {
		select {
		case welcome := <-p.ready:
			if welcome.Revision > 0 && welcome.Revision <= PreviewRevision {
				return p, welcome, nil
			}
			err = fmt.Errorf("unsupported plugin API revision %d", welcome.Revision)
		case <-p.readDone:
			err = errors.New("plugin exited before welcome")
		case <-ctx.Done():
			err = ctx.Err()
		}
	}
	_ = cmd.Process.Kill()
	<-p.done
	return nil, pluginWelcome{}, err
}

func (p *pluginProcess) read(receive func(pluginReply)) {
	defer close(p.readDone)
	scan := bufio.NewScanner(p.output)
	scan.Buffer(make([]byte, 4096), 4<<20)
	welcomed := false
	for scan.Scan() {
		var msg pluginReply
		if err := json.Unmarshal(scan.Bytes(), &msg); err != nil {
			return
		}
		if !welcomed {
			var welcome pluginWelcome
			if msg.Type != "welcome" || json.Unmarshal(scan.Bytes(), &welcome) != nil {
				return
			}
			welcomed = true
			p.ready <- welcome
			continue
		}
		if msg.Type == "reply" {
			p.mu.Lock()
			ch := p.pending[msg.ID]
			delete(p.pending, msg.ID)
			p.mu.Unlock()
			if ch != nil {
				ch <- msg
			}
		} else if receive != nil {
			receive(msg)
		}
	}
}

func (p *pluginProcess) send(ctx context.Context, msg pluginMessage) error {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline := time.Now().Add(time.Second)
	if end, ok := ctx.Deadline(); ok && end.Before(deadline) {
		deadline = end
	}
	if err := p.input.SetWriteDeadline(deadline); err != nil {
		return err
	}
	if err := json.NewEncoder(p.input).Encode(msg); err != nil {
		_ = p.cmd.Process.Kill()
		return err
	}
	return nil
}

func (p *pluginProcess) request(ctx context.Context, timeout time.Duration, msg pluginMessage) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ch := make(chan pluginReply, 1)
	p.mu.Lock()
	p.next++
	id := p.next
	p.pending[id] = ch
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.pending, id)
		p.mu.Unlock()
	}()
	msg["id"], msg["timeout_ms"] = id, timeout.Milliseconds()
	if err := p.send(ctx, msg); err != nil {
		return nil, err
	}
	select {
	case reply := <-ch:
		if reply.Error != nil {
			return nil, &netapi.CodeError{Code: apitypes.ErrorCode(reply.Error.Code), Err: errors.New(reply.Error.Message)}
		}
		return reply.Result, nil
	case <-p.readDone:
		return nil, errors.New("plugin exited before reply")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (p *pluginProcess) shutdown(grace time.Duration, stopping bool) {
	ctx, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	if stopping {
		_ = p.send(ctx, pluginMessage{"type": "stopping"})
	}
	_ = p.send(ctx, pluginMessage{"type": "shutdown", "grace_ms": grace.Milliseconds()})
	select {
	case <-p.done:
	case <-ctx.Done():
		_ = p.cmd.Process.Kill()
		<-p.done
	}
}
