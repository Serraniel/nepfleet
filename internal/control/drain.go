// SPDX-License-Identifier: AGPL-3.0-or-later

package control

import (
	"context"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// keptListener stays open when the daemon hands over to the binary installed
// now: Close then only ends Accept, and the next daemon accepts on it. Clients
// connecting meanwhile wait in the backlog instead of being refused.
// stopAccepting ends Accept without that, for drain.
type keptListener struct {
	net.Listener
	s *Server

	draining atomic.Bool
	once     sync.Once
	stopped  chan struct{} // closed once Accept has ended for drain
}

func newKeptListener(l net.Listener, s *Server) *keptListener {
	return &keptListener{Listener: l, s: s, stopped: make(chan struct{})}
}

func (l *keptListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil && l.draining.Load() {
		// Not a temporary error: http.Server.Serve returns on it.
		l.once.Do(func() { close(l.stopped) })
		return nil, net.ErrClosed
	}
	return c, err
}

// stopAccepting ends Accept (and so Serve) while the listener stays open.
func (l *keptListener) stopAccepting() {
	l.draining.Store(true)
	l.wake()
}

// wake makes a waiting Accept return, by a deadline in the past.
func (l *keptListener) wake() {
	if d, ok := l.Listener.(interface{ SetDeadline(time.Time) error }); ok {
		_ = d.SetDeadline(time.Unix(1, 0))
	}
}

func (l *keptListener) Close() error {
	if l.s.handingOff.Load() {
		l.wake()
		return nil
	}
	return l.Listener.Close()
}

// connTracker counts the connections of a server that have a request to
// answer: active ones, and new ones whose request may be on the way.
type connTracker struct {
	mu    sync.Mutex
	conns map[net.Conn]connState
}

type connState struct {
	st    http.ConnState
	since time.Time
}

// silentNew is how long a new connection may send nothing before it no longer
// counts: clients send their request right away; browsers also open
// connections they may never use.
const silentNew = time.Second

func (t *connTracker) hook(c net.Conn, st http.ConnState) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.conns == nil {
		t.conns = map[net.Conn]connState{}
	}
	switch st {
	case http.StateClosed, http.StateHijacked:
		delete(t.conns, c)
	default:
		t.conns[c] = connState{st, time.Now()}
	}
}

// closeSilent closes the new connections that sent nothing for silentNew:
// Shutdown would wait for them for 5 seconds.
func (t *connTracker) closeSilent() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for c, s := range t.conns {
		if s.st == http.StateNew && time.Since(s.since) >= silentNew {
			_ = c.Close()
		}
	}
}

func (t *connTracker) busy() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := 0
	for _, c := range t.conns {
		if c.st == http.StateActive || c.st == http.StateNew && time.Since(c.since) < silentNew {
			n++
		}
	}
	return n
}

// drain shuts srv down without dropping a request: it stops taking
// connections, waits (until grace runs out) for the requests on those it has
// to be answered, and only then calls Shutdown, which closes the idle ones.
// Shutdown alone drops a request it reads after it started (net/http answers
// none then), which during a handover fails a call the next daemon would
// have answered.
func drain(srv *http.Server, l *keptListener, conns *connTracker, grace time.Duration) error {
	deadline := time.Now().Add(grace)
	l.stopAccepting()
	// Serve's last Accept has ended: every connection it took is counted.
	select {
	case <-l.stopped:
	case <-time.After(time.Until(deadline)):
	}
	for conns.busy() > 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	conns.closeSilent()
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	return srv.Shutdown(ctx)
}
