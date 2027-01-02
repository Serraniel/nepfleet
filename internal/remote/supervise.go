// SPDX-License-Identifier: AGPL-3.0-or-later

package remote

import (
	"fmt"
	"os"
	"sync"
	"time"
)

// Supervisor keeps an SSH agent answering for a process that runs for long
// (the control daemon): the session's, or one of its own in Dir. When the one
// in use stops answering (killed, out of memory), Ensure starts a new one of
// its own in Dir and points SSH_AUTH_SOCK at it, so whatever the process runs
// next finds it. Keys unlocked in the old one are gone; ssh then reports them
// locked, and clients ask for them again.
type Supervisor struct {
	Dir string

	mu   sync.Mutex
	sock string
	pid  int    // of our own agent, 0 for the session's
	stop func() // ends our own agent, nil for the session's
}

// Use starts supervising an agent that runs already: the session's (pid 0,
// stop nil), or one of ours with its stop.
func (s *Supervisor) Use(sock string, pid int, stop func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sock, s.pid, s.stop = sock, pid, stop
	_ = os.Setenv("SSH_AUTH_SOCK", sock)
}

// Agent is the agent in use: its socket, and its pid if it is our own.
func (s *Supervisor) Agent() (sock string, pid int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sock, s.pid
}

// Ensure makes sure an agent answers. It says what stopped answering when it
// had to start a new one ("" when nothing changed).
func (s *Supervisor) Ensure() (replaced string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sock != "" && answers(s.sock) {
		return "", nil
	}
	switch {
	case s.stop != nil:
		replaced = "NepFleet's own SSH agent"
		s.stop() // reaps it, and removes its socket and pid file
	case s.sock != "":
		replaced = "the session's SSH agent"
	}
	sock, pid, stop, err := StartOwnAgent(s.Dir)
	if err != nil {
		s.sock, s.pid, s.stop = "", 0, nil
		return replaced, fmt.Errorf("starting an SSH agent: %w", err)
	}
	s.sock, s.pid, s.stop = sock, pid, stop
	_ = os.Setenv("SSH_AUTH_SOCK", sock)
	return replaced, nil
}

// busyWait is how long an agent that is there but doesn't answer (the machine
// swaps) gets before it counts as hung and is replaced. A variable for tests.
var busyWait = 30 * time.Second

// answers says whether the agent on sock answers, giving a busy one busyWait:
// only one that is gone, or hangs that long, is replaced, with its keys.
func answers(sock string) bool {
	deadline := time.Now().Add(busyWait)
	for {
		err := dialAgent(sock)
		if err == nil {
			return true
		}
		if agentGone(err) || !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(time.Second)
	}
}

// Stop ends our own agent, if one is in use.
func (s *Supervisor) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stop != nil {
		s.stop()
		s.stop = nil
	}
}
