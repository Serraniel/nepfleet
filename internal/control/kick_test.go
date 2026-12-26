// SPDX-License-Identifier: AGPL-3.0-or-later

package control

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Serraniel/nepfleet/internal/remote"
)

// A tunnel down for a locked key tries again as soon as a key is unlocked,
// not after its wait.
func TestUnlockRetriesTunnel(t *testing.T) {
	dir, err := os.MkdirTemp("", "ctl") // short: socket paths are limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	f := &fakeRemote{cut: make(chan struct{}), mintErr: &remote.LockedKeyError{Keys: []string{"/home/me/.ssh/id_rsa"}}}
	// Retries wait an hour, so only the kick can bring the tunnel up in time;
	// checks are quick, or the first one (5s by default) races waitFor.
	s := &Server{Dir: dir, Connector: f, RetryAfter: time.Hour, PollEvery: 10 * time.Millisecond,
		Probe: func(_ context.Context, tg remote.Target) (*remote.Report, error) {
			return &remote.Report{Kernel: "Linux", Target: tg.String(), NepFleetRunning: true}, nil
		}}
	s.Keys = Keys{Askpass: "/usr/bin/nepfleet", Unlock: func(*http.Request, string, string, string) error { return nil }}
	// The agent is looked after before each try and each unlock.
	var agentChecks atomic.Int32
	var agentErr atomic.Pointer[error]
	s.Agent = func() error {
		agentChecks.Add(1)
		if e := agentErr.Load(); e != nil {
			return *e
		}
		return nil
	}
	if err := s.Load(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.stopAll)
	h := s.Handler()
	do := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		return rec
	}
	if rec := do(http.MethodPost, "/v1/remotes", `{"address":"ssh://nas"}`); rec.Code != http.StatusCreated {
		t.Fatal(rec.Body)
	}
	if rec := do(http.MethodPost, "/v1/remotes/nas/connect", ""); rec.Code != http.StatusOK {
		t.Fatal(rec.Body)
	}
	tunnelState := func() string {
		s.mu.Lock()
		tn := s.tunnels["nas"]
		s.mu.Unlock()
		state, _ := tn.status()
		return state
	}
	waitFor(t, "the locked key", func() bool {
		return strings.Contains(do(http.MethodGet, "/v1/remotes", "").Body.String(), "lockedKeys")
	})
	f.mu.Lock()
	f.mintErr = nil
	f.mu.Unlock()
	if rec := do(http.MethodPost, "/v1/keys/unlock", `{"path":"/home/me/.ssh/id_rsa","passphrase":"right"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("unlock: %d %s", rec.Code, rec.Body)
	}
	waitFor(t, "the tunnel", func() bool { return tunnelState() == TunnelUp })
	if n := agentChecks.Load(); n < 3 { // two tries and the unlock
		t.Errorf("the agent was checked %d times", n)
	}
	// No agent can be started: the unlock says so, not "no SSH agent runs".
	noAgent := errors.New("NepFleet couldn't start an SSH agent")
	agentErr.Store(&noAgent)
	if rec := do(http.MethodPost, "/v1/keys/unlock", `{"path":"/home/me/.ssh/id_rsa","passphrase":"right"}`); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "couldn't start an SSH agent") {
		t.Errorf("unlock without an agent: %d %s", rec.Code, rec.Body)
	}
}
