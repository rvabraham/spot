package poller

import (
	"errors"
	"sync"
	"syscall"
)

const (
	process  = 1
	readable = 2
)

type key struct {
	id   int
	kind uint8
}

type registration struct {
	fn      func()
	closeFD int
	token   byte
}

type poller struct {
	mu      sync.Mutex
	entries map[key]*registration
	broken  error
	start   sync.Once
	fd      int
}

var shared poller

func (p *poller) take(k key, token *byte) *registration {
	p.mu.Lock()
	defer p.mu.Unlock()
	r := p.entries[k]
	if r == nil || &r.token != token {
		return nil
	}
	delete(p.entries, k)
	return r
}

func (p *poller) fail(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.broken = err
	for _, r := range p.entries {
		r.close()
	}
	p.entries = nil
	_ = syscall.Close(p.fd)
}

func (r *registration) close() {
	if r.closeFD >= 0 {
		_ = syscall.Close(r.closeFD)
	}
}

func (p *poller) ensureStartedLocked() error {
	p.start.Do(func() {
		fd, err := syscall.Kqueue()
		if err != nil {
			p.broken = err
			return
		}
		syscall.CloseOnExec(fd)
		p.fd = fd
		p.entries = make(map[key]*registration)
		go p.run()
	})
	return p.broken
}

func WatchProcess(pid int, fn func()) (func(), error) {
	return shared.watchProcess(pid, fn)
}

func (p *poller) watchProcess(pid int, fn func()) (func(), error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.ensureStartedLocked(); err != nil {
		return nil, err
	}
	k := key{pid, process}
	if p.entries[k] != nil {
		return nil, syscall.EEXIST
	}
	r := &registration{fn: fn, closeFD: -1}
	if err := p.apply(pid, syscall.EVFILT_PROC, syscall.EV_ADD|syscall.EV_ONESHOT, syscall.NOTE_EXIT, &r.token); err != nil {
		return nil, err
	}
	p.entries[k] = r
	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.entries[k] == r {
			delete(p.entries, k)
			_ = p.apply(pid, syscall.EVFILT_PROC, syscall.EV_DELETE, 0, nil)
		}
	}, nil
}

func WatchReadable(fd int, fn func()) (func(), error) {
	return shared.watchReadable(fd, fn)
}

func (p *poller) watchReadable(fd int, fn func()) (func(), error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.ensureStartedLocked(); err != nil {
		return nil, err
	}
	syscall.ForkLock.RLock()
	dup, err := syscall.Dup(fd)
	if err == nil {
		syscall.CloseOnExec(dup)
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, err
	}
	r := &registration{fn: fn, closeFD: dup}
	if err := p.apply(dup, syscall.EVFILT_READ, syscall.EV_ADD|syscall.EV_ONESHOT, 0, &r.token); err != nil {
		r.close()
		return nil, err
	}
	p.entries[key{dup, readable}] = r
	return func() { p.unwatchReadable(dup, r) }, nil
}

func (p *poller) unwatchReadable(fd int, r *registration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	k := key{fd, readable}
	if p.entries[k] == r {
		delete(p.entries, k)
		_ = p.apply(fd, syscall.EVFILT_READ, syscall.EV_DELETE, 0, nil)
		r.close()
	}
}

func (p *poller) apply(id, filter, flags int, fflags uint32, token *byte) error {
	var event syscall.Kevent_t
	syscall.SetKevent(&event, id, filter, flags)
	event.Fflags = fflags
	event.Udata = token
	for {
		_, err := syscall.Kevent(p.fd, []syscall.Kevent_t{event}, nil, nil)
		if !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}

func (p *poller) run() {
	var events [64]syscall.Kevent_t
	for {
		n, err := syscall.Kevent(p.fd, nil, events[:], nil)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			p.fail(err)
			return
		}
		for _, event := range events[:n] {
			if event.Flags&syscall.EV_ERROR != 0 {
				continue
			}
			k := key{id: int(event.Ident)}
			switch event.Filter {
			case syscall.EVFILT_PROC:
				k.kind = process
			case syscall.EVFILT_READ:
				k.kind = readable
			default:
				continue
			}
			if r := p.take(k, event.Udata); r != nil {
				r.close()
				r.fn()
			}
		}
	}
}
