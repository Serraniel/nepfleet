// SPDX-License-Identifier: AGPL-3.0-or-later

package control

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/Serraniel/nepfleet/internal/remote"
)

// Servers count failed logins against the address they come from: OpenSSH
// 9.8 and later (PerSourcePenalties, on by default) reset its connections for
// up to 10 minutes, fail2ban and sshguard ban it. So a login that was refused
// isn't tried again soon: a locked key waits for an unlock or a change in the
// agent's keys (with a rare try in between), and a server that cuts us off is
// left alone for as long as it does that.
const (
	defaultLockedRetry = 15 * time.Minute
	defaultPenaltyWait = 10 * time.Minute
	recheckFirst       = time.Minute
	recheckLongest     = 30 * time.Minute
)

// remoteHealth is what the daemon remembers about reaching one machine.
type remoteHealth struct {
	authFailed  time.Time     // the last refused login
	recheckAt   time.Time     // when a failed check runs again; zero: none due
	recheckWait time.Duration // the last wait between failed checks
}

func (s *Server) healthLocked(name string) *remoteHealth {
	if s.health == nil {
		s.health = map[string]*remoteHealth{}
	}
	h := s.health[name]
	if h == nil {
		h = &remoteHealth{}
		s.health[name] = h
	}
	return h
}

func (s *Server) lockedRetry() time.Duration {
	if s.LockedRetry > 0 {
		return s.LockedRetry
	}
	return defaultLockedRetry
}

func (s *Server) penaltyWait() time.Duration {
	if s.PenaltyWait > 0 {
		return s.PenaltyWait
	}
	return defaultPenaltyWait
}

// sshOutcome notes what an SSH attempt to name ended with, and says how long
// to wait before the next one (0: the caller's own backoff) and, if it has a
// better one, the message to show.
func (s *Server) sshOutcome(name string, err error) (wait time.Duration, msg string) {
	if err == nil {
		return 0, ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.healthLocked(name)
	switch {
	case errors.Is(err, remote.ErrLoginRefused):
		// A locked key, or a key the machine doesn't know: trying again won't
		// help before something changes here, and each try counts there.
		h.authFailed = time.Now()
		return s.lockedRetry(), ""
	case errors.Is(err, remote.ErrCutBeforeLogin) && time.Since(h.authFailed) < 2*s.penaltyWait():
		at := time.Now().Add(s.penaltyWait())
		return s.penaltyWait(), fmt.Sprintf("%s: the server is refusing this computer for a while after failed logins (sshd PerSourcePenalties); NepFleet tries again at %s", name, at.Format("15:04"))
	case errors.Is(err, remote.ErrCutBeforeLogin):
		return 0, err.Error() + " (servers do this for a while after failed logins: sshd PerSourcePenalties, fail2ban)"
	}
	return 0, ""
}

// contact notes a working SSH login to name (a token minted, the tunnel up, a
// check): errors from before it are out of date, and a failed check runs again.
func (s *Server) contact(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(name)
	if i < 0 {
		return
	}
	s.remotes[i].Contact = time.Now().UTC()
	if s.remotes[i].Error != "" {
		s.healthLocked(name).recheckAt = time.Now()
	}
	if err := s.save(); err != nil {
		log.Printf("control: %s: %v", name, err)
	}
}

// check probes name and keeps the result: Report on success, Error (with the
// time in Checked) on failure, and when to try a failed check again.
func (s *Server) check(ctx context.Context, name string) (Remote, error) {
	s.mu.Lock()
	i := s.index(name)
	var address string
	if i >= 0 {
		address = s.remotes[i].Address
	}
	s.mu.Unlock()
	if i < 0 {
		return Remote{}, errNoRemote
	}
	t, err := remote.ParseTarget(address)
	if err != nil {
		return Remote{}, err
	}
	rep, perr := s.Probe(ctx, t)
	wait, msg := s.sshOutcome(name, perr)
	s.mu.Lock()
	defer s.mu.Unlock()
	if i = s.index(name); i < 0 {
		return Remote{}, errNoRemote
	}
	now := time.Now().UTC()
	h := s.healthLocked(name)
	s.remotes[i].Checked = now
	s.remotes[i].LockedKeys = lockedKeys(perr)
	if perr != nil {
		if msg == "" {
			msg = perr.Error()
		}
		s.remotes[i].Error = msg
		if wait == 0 {
			h.recheckWait = min(max(2*h.recheckWait, recheckFirst), recheckLongest)
			wait = h.recheckWait
		}
		h.recheckAt = now.Add(wait)
	} else {
		s.remotes[i].Report, s.remotes[i].Next, s.remotes[i].Error = rep, rep.Next(), ""
		s.remotes[i].Contact = now
		h.recheckAt, h.recheckWait = time.Time{}, 0
	}
	if err := s.save(); err != nil {
		return Remote{}, err
	}
	return s.viewLocked(s.remotes[i]), nil
}

func (s *Server) recheckEvery() time.Duration {
	if s.RecheckEvery > 0 {
		return s.RecheckEvery
	}
	return 15 * time.Second
}

// recheckLoop runs failed checks again when they are due, one at a time.
func (s *Server) recheckLoop(ctx context.Context) {
	if s.Probe == nil {
		return
	}
	s.mu.Lock()
	for _, r := range s.remotes {
		if r.Error != "" {
			s.healthLocked(r.Name).recheckAt = time.Now()
		}
	}
	s.mu.Unlock()
	t := time.NewTicker(s.recheckEvery())
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		var due []string
		s.mu.Lock()
		for _, r := range s.remotes {
			if h := s.healthLocked(r.Name); r.Error != "" && !h.recheckAt.IsZero() && !time.Now().Before(h.recheckAt) {
				due = append(due, r.Name)
			}
		}
		s.mu.Unlock()
		for _, name := range due {
			if ctx.Err() != nil {
				return
			}
			cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			_, _ = s.check(cctx, name)
			cancel()
		}
	}
}

// retryLocked has what waits for a key try again now: tunnels, and failed
// checks. A key was unlocked, or the agent's keys changed.
func (s *Server) retryLocked() {
	s.kickLocked()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.remotes {
		if h := s.healthLocked(r.Name); r.Error != "" && !h.authFailed.IsZero() {
			h.recheckAt = time.Now()
		}
	}
}

// AgentKeysChanged tells that the SSH agent's keys changed (added with
// ssh-add, say), so logins refused for a locked key may work now.
func (s *Server) AgentKeysChanged() { s.retryLocked() }
