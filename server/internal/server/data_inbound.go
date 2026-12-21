package server

import (
	"errors"
	"io"
	"sync"
)

type dataInbound struct {
	lateInput  func()
	mu         sync.Mutex
	readMu     sync.Mutex
	cond       sync.Cond
	r          io.Reader
	eof        bool
	err        error
	readClosed bool
}

func (in *dataInbound) attach(r io.Reader) {
	in.mu.Lock()
	if in.r != nil || in.eof || in.err != nil || in.readClosed {
		closed := in.readClosed
		in.mu.Unlock()
		if r != nil && closed {
			releaseDataInput(r, nil)
		} else if r != nil {
			go drainDataInput(r, nil)
		}
		return
	}
	in.r, in.eof = r, r == nil
	in.cond.Broadcast()
	in.mu.Unlock()
}

// ? A reader error ends this fixture input; the native path also classifies transport errors.
func (in *dataInbound) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	in.readMu.Lock()
	defer in.readMu.Unlock()
	in.mu.Lock()
	if in.cond.L == nil {
		in.cond.L = &in.mu
	}
	for !in.readClosed && in.err == nil && !in.eof && in.r == nil {
		in.cond.Wait()
	}
	if in.readClosed {
		in.mu.Unlock()
		return 0, io.EOF
	}
	if in.err != nil {
		err := in.err
		in.mu.Unlock()
		return 0, err
	}
	if in.eof {
		in.mu.Unlock()
		return 0, io.EOF
	}
	r := in.r
	in.mu.Unlock()

	n, err := r.Read(p)
	if err == nil {
		return n, nil
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.readClosed {
		return n, io.EOF
	}
	if errors.Is(err, io.EOF) {
		in.eof = true
		in.r = nil
		go drainDataInput(r, in.late)
	} else if in.err == nil {
		in.err = err
	}
	in.cond.Broadcast()
	return n, err
}

func (in *dataInbound) fail(err error) {
	in.mu.Lock()
	if !in.eof && in.err == nil {
		in.err = err
		in.cond.Broadcast()
	}
	in.mu.Unlock()
}

func (in *dataInbound) late() {
	in.mu.Lock()
	closed := in.readClosed
	in.mu.Unlock()
	if closed && in.lateInput != nil {
		in.lateInput()
	}
}

func (in *dataInbound) closeRead() {
	in.mu.Lock()
	wasClosed := in.readClosed
	r, eof, failed := in.r, in.eof, in.err != nil
	in.readClosed = true
	in.cond.Broadcast()
	in.mu.Unlock()
	if wasClosed || failed || r == nil {
		return
	}
	if !eof {
		releaseDataInput(r, &in.readMu)
	} else if canceler, ok := r.(interface{ CancelRead(error) }); ok {
		canceler.CancelRead(io.EOF)
	}
}

// ? Use io.EOF as the cancellation cause without the native data protocol error types.
func releaseDataInput(r io.Reader, readMu *sync.Mutex) {
	if canceler, ok := r.(interface{ CancelRead(error) }); ok {
		canceler.CancelRead(io.EOF)
		return
	}
	go func() {
		if readMu != nil {
			readMu.Lock()
			defer readMu.Unlock()
		}
		drainDataInput(r, nil)
	}()
}

func drainDataInput(r io.Reader, onData func()) {
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		if n > 0 && onData != nil {
			onData()
			onData = nil
		}
		if err != nil {
			return
		}
	}
}
