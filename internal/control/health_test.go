// SPDX-License-Identifier: AGPL-3.0-or-later

package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Serraniel/nepfleet/internal/remote"
)

// healthServer is a daemon with one remote, nas, NepFleet running there, and
// short waits except those under test.
func healthServer(t *testing.T, f *fakeRemote, probe ProbeFunc) (*Server, func(method, path string) *httptest.ResponseRecorder) {
	t.Helper()
	dir, err := os.MkdirTemp("", "ctl") // short: socket paths are limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	s := &Server{Dir: dir, Connector: f, RetryAfter: 10 * time.Millisecond, PollEvery: 10 * time.Millisecond,
		LockedRetry: time.Hour, PenaltyWait: time.Hour, RecheckEvery: 10 * time.Millisecond, Probe: probe}
	if err := s.Load(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.stopAll)
	h := s.Handler()
	do := func(method, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		body := ""
		if path == "/v1/remotes" && method == http.MethodPost {
			body = `{"address":"ssh://nas"}`
		}
		h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		return rec
	}
	if rec := do(http.MethodPost, "/v1/remotes"); rec.Code != http.StatusCreated {
		t.Fatal(rec.Body)
	}
	return s, do
}

func running(_ context.Context, tg remote.Target) (*remote.Report, error) {
	return &remote.Report{Kernel: "Linux", Target: tg.String(), NepFleetRunning: true}, nil
}

func viewOf(t *testing.T, do func(string, string) *httptest.ResponseRecorder) Remote {
	t.Helper()
	var all []Remote
	if err := json.Unmarshal(do(http.MethodGet, "/v1/remotes").Body.Bytes(), &all); err != nil || len(all) != 1 {
		t.Fatalf("remotes: %v %v", all, err)
	}
	return all[0]
}

func (f *fakeRemote) tries() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.attempts
}

// A locked key: one login, then nothing until the agent's keys change, not a
// login every few seconds that makes the server lock this computer out.
func TestLockedKeyNoRetryStorm(t *testing.T) {
	f := &fakeRemote{cut: make(chan struct{}), mintErr: &remote.LockedKeyError{Keys: []string{"/home/me/.ssh/id_rsa"}}}
	s, do := healthServer(t, f, running)
	if rec := do(http.MethodPost, "/v1/remotes/nas/connect"); rec.Code != http.StatusOK {
		t.Fatal(rec.Body)
	}
	waitFor(t, "the first try", func() bool { return f.tries() == 1 })
	// With the tunnels' own backoff (10ms, doubling) this would be 6 or more.
	time.Sleep(500 * time.Millisecond)
	if n := f.tries(); n != 1 {
		t.Errorf("%d logins with a locked key in half a second, want 1", n)
	}
	if got := viewOf(t, do); len(got.LockedKeys) == 0 {
		t.Errorf("the key isn't asked for: %+v", got)
	}

	// Keys added to the agent: one more try, at once.
	s.AgentKeysChanged()
	waitFor(t, "the try after the agent changed", func() bool { return f.tries() == 2 })

	// The server now cuts this computer off, right after the failed logins:
	// said as such, and left alone for the penalty.
	f.mu.Lock()
	f.mintErr = fmt.Errorf("nas: kex_exchange_identification: read: Connection reset by peer: %w", remote.ErrCutBeforeLogin)
	f.mu.Unlock()
	s.AgentKeysChanged()
	waitFor(t, "the penalty", func() bool {
		return strings.Contains(viewOf(t, do).TunnelError, "refusing this computer for a while after failed logins")
	})
	if e := viewOf(t, do).TunnelError; !strings.Contains(e, "tries again at ") {
		t.Errorf("no time to retry: %s", e)
	}
	n := f.tries()
	time.Sleep(300 * time.Millisecond)
	if f.tries() != n {
		t.Errorf("logins while the server cuts this computer off: %d, then %d", n, f.tries())
	}
}

// "Connected" never stands next to an old "last check failed": the failure
// goes once an SSH login works, and the check runs again by itself.
func TestStaleCheckErrorClearedWhenTunnelUp(t *testing.T) {
	var probes atomic.Int32
	var fails atomic.Bool
	probe := func(ctx context.Context, tg remote.Target) (*remote.Report, error) {
		probes.Add(1)
		if fails.Load() {
			return nil, fmt.Errorf("nas: kex_exchange_identification: read: Connection reset by peer: %w", remote.ErrCutBeforeLogin)
		}
		return running(ctx, tg)
	}
	f := &fakeRemote{cut: make(chan struct{})}
	s, do := healthServer(t, f, probe) // the add's check works
	fails.Store(true)
	rec := do(http.MethodPost, "/v1/remotes/nas/refresh")
	if got := viewOf(t, do); got.Error == "" {
		t.Fatalf("the failed check isn't shown: %d %s", rec.Code, rec.Body)
	}

	// The tunnel comes up: an SSH login worked after that check.
	fails.Store(false)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.recheckLoop(ctx)
	if rec := do(http.MethodPost, "/v1/remotes/nas/connect"); rec.Code != http.StatusOK {
		t.Fatal(rec.Body)
	}
	waitFor(t, "the tunnel", func() bool { return viewOf(t, do).Tunnel == TunnelUp })
	if got := viewOf(t, do); got.Error != "" {
		t.Errorf("connected, and still the old failure: %q", got.Error)
	}
	// And the check ran again, so the stored error is gone too.
	waitFor(t, "the check again", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.remotes[0].Error == "" && probes.Load() >= 3
	})
}

// A failed check is tried again in the background, waiting longer each time.
func TestFailedCheckRetried(t *testing.T) {
	var probes atomic.Int32
	probe := func(ctx context.Context, tg remote.Target) (*remote.Report, error) {
		if n := probes.Add(1); n == 2 || n == 3 { // the add's check works
			return nil, errors.New("nas: ssh: connect to host nas port 22: Connection refused")
		}
		return running(ctx, tg)
	}
	s, do := healthServer(t, &fakeRemote{cut: make(chan struct{})}, probe)
	do(http.MethodPost, "/v1/remotes/nas/refresh") // fails: a minute
	s.mu.Lock()
	h := s.healthLocked("nas")
	if h.recheckAt.IsZero() || time.Until(h.recheckAt) < 50*time.Second {
		t.Errorf("a failed check waits about a minute: %v", time.Until(h.recheckAt))
	}
	s.mu.Unlock()
	do(http.MethodPost, "/v1/remotes/nas/refresh") // fails again: two minutes
	s.mu.Lock()
	if w := s.healthLocked("nas").recheckWait; w != 2*time.Minute {
		t.Errorf("the wait doubles: %v", w)
	}
	s.healthLocked("nas").recheckAt = time.Now()
	s.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.recheckLoop(ctx)
	waitFor(t, "the background check", func() bool { return viewOf(t, do).Error == "" && probes.Load() >= 3 })
}
