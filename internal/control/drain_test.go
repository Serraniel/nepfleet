// SPDX-License-Identifier: AGPL-3.0-or-later

package control

import (
	"bufio"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// A request that arrives after the server began to stop, on a connection it
// had already taken, is still answered. http.Server.Shutdown alone drops it
// (EOF), which during a handover failed a call to the daemon.
func TestDrainAnswersRequestReadAfterStopBegan(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{}
	kept := newKeptListener(ln, s)
	var conns connTracker
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, ConnState: conns.hook,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })}
	go func() { _ = srv.Serve(kept) }()
	defer func() { _ = ln.Close() }()

	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	waitFor(t, "the connection taken", func() bool { return conns.busy() == 1 })

	drained := make(chan error, 1)
	go func() { drained <- drain(srv, kept, &conns, 5*time.Second) }()
	waitFor(t, "accepting to stop", func() bool {
		select {
		case <-kept.stopped:
			return true
		default:
			return false
		}
	})

	// Only now the request: the server is stopping.
	if _, err := c.Write([]byte("GET / HTTP/1.1\r\nHost: control\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	res, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatalf("the request was dropped: %v", err)
	}
	defer func() { _ = res.Body.Close() }()
	var body strings.Builder
	_, _ = bufio.NewReader(res.Body).WriteTo(&body)
	if res.StatusCode != http.StatusOK || body.String() != "ok" {
		t.Errorf("answer: %d %q", res.StatusCode, body.String())
	}
	select {
	case err := <-drained:
		if err != nil {
			t.Errorf("drain: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("drain didn't end after the request was answered")
	}
}

// A connection that never sends a request doesn't hold a stop up for long.
func TestDrainDoesNotWaitForSilentConnection(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	kept := newKeptListener(ln, &Server{})
	var conns connTracker
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, ConnState: conns.hook, Handler: http.NotFoundHandler()}
	go func() { _ = srv.Serve(kept) }()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	waitFor(t, "the connection taken", func() bool { return conns.busy() == 1 })
	start := time.Now()
	if err := drain(srv, kept, &conns, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 3*silentNew {
		t.Errorf("a silent connection held the stop up for %v", d)
	}
}
