// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !windows

package remote

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func gone(pid int) bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }

// A dead agent is replaced by a new one in the same place, and the old one is
// reaped; the session's agent dying is said, not silently swapped.
func TestSupervisorReplacesDeadAgent(t *testing.T) {
	if _, err := exec.LookPath("ssh-agent"); err != nil {
		t.Skip("ssh-agent isn't installed")
	}
	dir, err := os.MkdirTemp("", "sup") // short: socket paths are limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("SSH_AUTH_SOCK", "")
	s := &Supervisor{Dir: dir}
	t.Cleanup(s.Stop)

	if replaced, err := s.Ensure(); err != nil || replaced != "" {
		t.Fatalf("first: %q %v", replaced, err)
	}
	sock, pid := s.Agent()
	if !AgentReachable(sock) || pid == 0 || os.Getenv("SSH_AUTH_SOCK") != sock {
		t.Fatalf("own agent: %s %d, SSH_AUTH_SOCK %s", sock, pid, os.Getenv("SSH_AUTH_SOCK"))
	}
	if replaced, err := s.Ensure(); err != nil || replaced != "" {
		t.Fatalf("while it answers nothing changes: %q %v", replaced, err)
	}

	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	for range 100 {
		if !AgentReachable(sock) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	replaced, err := s.Ensure()
	if err != nil || replaced != "NepFleet's own SSH agent" {
		t.Fatalf("after it died: %q %v", replaced, err)
	}
	sock2, pid2 := s.Agent()
	if sock2 != sock || pid2 == pid || !AgentReachable(sock2) {
		t.Errorf("new agent: %s %d (was %s %d)", sock2, pid2, sock, pid)
	}
	if !gone(pid) {
		t.Errorf("the dead agent %d wasn't reaped", pid)
	}

	// The session's agent dies: ours takes over, and Ensure says so.
	session := filepath.Join(dir, "session")
	ssock, spid, sstop, err := StartOwnAgent(session)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sstop)
	s.Stop()
	s.Use(ssock, 0, nil)
	_ = syscall.Kill(spid, syscall.SIGKILL)
	sstop() // reaps it
	if replaced, err := s.Ensure(); err != nil || replaced != "the session's SSH agent" {
		t.Fatalf("after the session's died: %q %v", replaced, err)
	}
	if sock3, _ := s.Agent(); sock3 != sock || os.Getenv("SSH_AUTH_SOCK") != sock {
		t.Errorf("not our own agent now: %s", sock3)
	}
}

// An agent that is there but slow to answer (the machine swaps) keeps its
// keys: it is only replaced when it stays silent for busyWait.
func TestSupervisorKeepsBusyAgent(t *testing.T) {
	if _, err := exec.LookPath("ssh-agent"); err != nil {
		t.Skip("ssh-agent isn't installed")
	}
	dir, err := os.MkdirTemp("", "sup")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("SSH_AUTH_SOCK", "")
	s := &Supervisor{Dir: dir}
	t.Cleanup(s.Stop)
	if _, err := s.Ensure(); err != nil {
		t.Fatal(err)
	}
	sock, pid := s.Agent()

	dial, wait := dialAgent, busyWait
	t.Cleanup(func() { dialAgent, busyWait = dial, wait })
	busyWait = 3 * time.Second
	slow := &net.OpError{Op: "dial", Net: "unix", Err: os.ErrDeadlineExceeded}
	calls := 0
	dialAgent = func(sock string) error {
		if calls++; calls <= 2 {
			return slow
		}
		return dial(sock)
	}
	if replaced, err := s.Ensure(); err != nil || replaced != "" {
		t.Fatalf("a busy agent was replaced: %q %v", replaced, err)
	}
	if sock2, pid2 := s.Agent(); sock2 != sock || pid2 != pid {
		t.Errorf("agent changed: %s %d (was %s %d)", sock2, pid2, sock, pid)
	}

	// Silent for longer than busyWait: hung, replaced (the new agent, in the
	// same place, answers once that time is over).
	start := time.Now()
	dialAgent = func(sock string) error {
		if time.Since(start) < busyWait+500*time.Millisecond {
			return slow
		}
		return dial(sock)
	}
	replaced, err := s.Ensure()
	if err != nil || replaced != "NepFleet's own SSH agent" {
		t.Fatalf("a hung agent: %q %v", replaced, err)
	}
	if took := time.Since(start); took < busyWait {
		t.Errorf("replaced after %s, before busyWait", took)
	}
}

// Only "nothing listens" and "no socket" mean the agent is gone.
func TestAgentGone(t *testing.T) {
	dir, err := os.MkdirTemp("", "gone")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	if err := dialAgent(sock); !agentGone(err) {
		t.Errorf("no socket: %v", err)
	}
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	if err := dialAgent(sock); err != nil {
		t.Errorf("listening: %v", err)
	}
	// Closing a unix listener removes its socket; leave a file nobody serves.
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = l.Close()
	if err := dialAgent(sock); !agentGone(err) {
		t.Errorf("nothing listens: %v", err)
	}
	if agentGone(&net.OpError{Op: "dial", Net: "unix", Err: os.ErrDeadlineExceeded}) || agentGone(syscall.EAGAIN) {
		t.Error("a busy agent counts as gone")
	}
}
