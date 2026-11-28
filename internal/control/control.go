// SPDX-License-Identifier: AGPL-3.0-or-later

// Package control is the local control daemon: it runs on a workstation, keeps
// running when its clients (CLI, web UI, desktop, TUI) close, and owns the
// connections to remote fleets.
package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Serraniel/nepfleet/internal/remote"
)

// Remote is a machine the daemon knows.
type Remote struct {
	Name    string         `json:"name"`
	Address string         `json:"address"`
	Added   time.Time      `json:"added"`
	Checked time.Time      `json:"checked,omitzero"`
	Report  *remote.Report `json:"report,omitempty"`
	// Next is what fits this machine, from the last probe.
	Next string `json:"next,omitempty"`
	// Error is why the last probe failed (at Checked); Report stays from the
	// one before. It isn't shown once a later SSH login worked (Contact).
	Error string `json:"error,omitempty"`
	// Contact is the last working SSH login: a check, a token, the tunnel.
	Contact time.Time `json:"contact,omitzero"`
	// LockedKeys are keys with a passphrase that the last check or the tunnel
	// needed: unlocking them (POST /v1/keys/unlock) is the way in.
	LockedKeys []string `json:"lockedKeys,omitempty"`
	// Connect: keep a tunnel up, also after a restart of the daemon.
	Connect bool `json:"connect,omitempty"`
	// Tunnel and TunnelError are the tunnel's state now; not meaningful in the
	// saved file.
	Tunnel      string `json:"tunnel,omitempty"`
	TunnelError string `json:"tunnelError,omitempty"`
}

var nameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9_-]{0,61}[a-z0-9])?$`)

var dashes = regexp.MustCompile(`-+`)

// ProbeFunc looks at a machine; the daemon uses remote.Probe over SSH.
type ProbeFunc func(ctx context.Context, t remote.Target) (*remote.Report, error)

// Server is the daemon's state and API.
type Server struct {
	Dir     string // owner-only state directory
	Version string
	// Commit is the git commit the binary was built from: with an edge build
	// (always version "edge") it tells an updated binary from the running one.
	Commit string
	Probe  ProbeFunc
	// Stop, if set, ends Serve: POST /v1/stop calls it, so the next start runs
	// the binary installed now.
	Stop func()
	// Restart, if set, hands over to the binary installed now (POST
	// /v1/restart); ErrBusy while a setup runs.
	Restart func() error
	// Connector, if set, lets the daemon keep tunnels to remotes.
	Connector Connector
	// Setup prepares remotes and installs NepFleet on them, for clients.
	Setup Setup
	// Keys unlocks SSH keys with a passphrase.
	Keys Keys
	// Agent, if set, makes sure an SSH agent answers, starting a new one when
	// the one in use died (remote.Supervisor): before an unlock, and before a
	// tunnel connects.
	Agent func() error
	// Doctor runs nepfleet doctor on a remote over SSH (remote.Doctor).
	Doctor func(context.Context, remote.Target) ([]remote.DoctorCheck, error)
	// HostUpdates asks a remote's package manager what it has pending
	// (remote.CheckHostUpdates).
	HostUpdates func(context.Context, remote.Target) (*remote.HostUpdates, error)
	// RetryAfter and PollEvery tune the tunnels; tests shorten them.
	RetryAfter, PollEvery time.Duration
	// LockedRetry (after a refused login), PenaltyWait (while the server cuts
	// this computer off) and RecheckEvery (how often failed checks are looked
	// at) tune the waits in health.go; tests shorten them.
	LockedRetry, PenaltyWait, RecheckEvery time.Duration

	mu      sync.Mutex
	remotes []Remote
	tunnels map[string]*tunnel
	health  map[string]*remoteHealth
	started time.Time

	feedOnce  sync.Once
	feedState *feed

	httpMu      sync.Mutex
	httpSrv     *http.Server
	httpAddr    string
	httpOrigins atomic.Pointer[[]string]

	// The handover to the binary installed now (handoff.go).
	handingOff        atomic.Bool
	sockL             net.Listener
	httpL             net.Listener
	httpKept          *keptListener
	httpConns         *connTracker
	keptHTTP          net.Listener
	keptHTTPAddr      string
	inheritedHTTP     net.Listener
	inheritedHTTPAddr string
	handoffErr        atomic.Pointer[string]
	proxying          atomic.Int64
}

// Load reads the state, or starts empty.
func (s *Server) Load() error {
	s.started = time.Now().UTC()
	raw, err := os.ReadFile(filepath.Join(s.Dir, "remotes.json")) //nolint:gosec // the daemon's own directory
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, &s.remotes); err != nil {
		return fmt.Errorf("remotes.json: %w", err)
	}
	return nil
}

func (s *Server) save() error {
	raw, err := json.MarshalIndent(s.remotes, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.Dir, ".remotes-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(s.Dir, "remotes.json"))
}

// Handler is the API on the socket.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/info", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"version": s.Version, "commit": s.Commit, "pid": os.Getpid(), "started": s.started, "api": APILevel, "handoffError": s.handoffError()})
	})
	mux.HandleFunc("POST /v1/stop", s.stop)
	mux.HandleFunc("POST /v1/restart", s.restart)
	mux.HandleFunc("GET /v1/remotes", func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		out := make([]Remote, 0, len(s.remotes))
		for _, rem := range s.remotes {
			out = append(out, s.viewLocked(rem))
		}
		writeJSON(w, http.StatusOK, out)
	})
	mux.HandleFunc("GET /v1/events", s.eventsList)
	mux.HandleFunc("POST /v1/events/seen", s.eventsSeen)
	mux.HandleFunc("POST /v1/remotes", s.add)
	mux.HandleFunc("POST /v1/remotes/{name}/refresh", s.refresh)
	mux.HandleFunc("POST /v1/remotes/{name}/doctor", s.doctor)
	mux.HandleFunc("POST /v1/remotes/{name}/host-updates", s.hostUpdates)
	mux.HandleFunc("POST /v1/remotes/{name}/connect", s.connect)
	mux.HandleFunc("POST /v1/remotes/{name}/disconnect", s.disconnect)
	s.setupRoutes(mux)
	s.settingsRoutes(mux)
	s.keyRoutes(mux)
	mux.HandleFunc("/v1/remotes/{name}/api/{rest...}", s.apiProxy)
	mux.HandleFunc("DELETE /v1/remotes/{name}", func(w http.ResponseWriter, r *http.Request) {
		s.stopTunnel(r.PathValue("name"))
		s.mu.Lock()
		defer s.mu.Unlock()
		i := s.index(r.PathValue("name"))
		if i >= 0 {
			s.forgetFeed(r.PathValue("name"))
		}
		if i < 0 {
			fail(w, http.StatusNotFound, "no such remote")
			return
		}
		s.remotes = slices.Delete(s.remotes, i, i+1)
		if err := s.save(); err != nil {
			fail(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

func (s *Server) index(name string) int {
	return slices.IndexFunc(s.remotes, func(r Remote) bool { return r.Name == name })
}

func (s *Server) add(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name    string `json:"name"`
		Address string `json:"address"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, `send {"name": "...", "address": "ssh://..."}`)
		return
	}
	t, err := remote.ParseTarget(req.Address)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Name == "" {
		req.Name = nameFor(t.Host)
	}
	if !nameRe.MatchString(req.Name) {
		fail(w, http.StatusBadRequest, fmt.Sprintf("%q cannot be a remote's name: lowercase letters, digits, - and _", req.Name))
		return
	}
	s.mu.Lock()
	exists := s.index(req.Name) >= 0
	s.mu.Unlock()
	if exists {
		fail(w, http.StatusConflict, "a remote named "+req.Name+" exists")
		return
	}
	// A machine that can't be reached isn't added: a typo or an unknown host
	// key should show now.
	rep, err := s.Probe(r.Context(), t)
	if err != nil {
		failErr(w, http.StatusBadGateway, err)
		return
	}
	now := time.Now().UTC()
	rem := Remote{Name: req.Name, Address: t.String(), Added: now, Checked: now, Contact: now, Report: rep, Next: rep.Next()}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.index(req.Name) >= 0 {
		fail(w, http.StatusConflict, "a remote named "+req.Name+" exists")
		return
	}
	s.remotes = append(s.remotes, rem)
	if err := s.save(); err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, rem)
}

func (s *Server) refresh(w http.ResponseWriter, r *http.Request) {
	rem, err := s.check(r.Context(), r.PathValue("name"))
	switch {
	case errors.Is(err, errNoRemote):
		fail(w, http.StatusNotFound, "no such remote")
	case err != nil:
		fail(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, rem)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// doctor runs nepfleet doctor on the remote, over SSH like a check: it works
// when the remote's API doesn't, which is when it's needed.
// target is the SSH target of the request's remote; on false, the error is
// written.
func (s *Server) target(w http.ResponseWriter, r *http.Request) (remote.Target, bool) {
	s.mu.Lock()
	i := s.index(r.PathValue("name"))
	var address string
	if i >= 0 {
		address = s.remotes[i].Address
	}
	s.mu.Unlock()
	if i < 0 {
		fail(w, http.StatusNotFound, "no such remote")
		return remote.Target{}, false
	}
	t, err := remote.ParseTarget(address)
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return remote.Target{}, false
	}
	return t, true
}

// hostUpdates is POST /v1/remotes/{name}/host-updates: what the machine's
// package manager has pending, asked over SSH; nothing is installed.
func (s *Server) hostUpdates(w http.ResponseWriter, r *http.Request) {
	if s.HostUpdates == nil {
		fail(w, http.StatusNotImplemented, "this daemon can't check host updates")
		return
	}
	t, ok := s.target(w, r)
	if !ok {
		return
	}
	h, err := s.HostUpdates(r.Context(), t)
	if err != nil {
		failErr(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, h)
}

func (s *Server) doctor(w http.ResponseWriter, r *http.Request) {
	if s.Doctor == nil {
		fail(w, http.StatusNotImplemented, "this daemon can't run the doctor")
		return
	}
	t, ok := s.target(w, r)
	if !ok {
		return
	}
	checks, err := s.Doctor(r.Context(), t)
	if err != nil {
		failErr(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, checks)
}

func fail(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// failErr is fail, naming the locked keys when one is why SSH refused.
func failErr(w http.ResponseWriter, code int, err error) {
	if keys := lockedKeys(err); len(keys) > 0 {
		writeJSON(w, code, map[string]any{"error": err.Error(), "lockedKeys": keys})
		return
	}
	fail(w, code, err.Error())
}

// lockedKeys are the keys a refused login needs unlocked, if that's the cause.
func lockedKeys(err error) []string {
	var locked *remote.LockedKeyError
	if errors.As(err, &locked) {
		return locked.Keys
	}
	return nil
}

// ErrRunning means a daemon already answers on the socket.
var ErrRunning = errors.New("the control daemon is already running")

// Listen opens the owner-only socket. A leftover socket of a dead daemon is
// replaced; one that answers is left alone.
func Listen(socket string) (net.Listener, error) {
	dir := filepath.Dir(socket)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// The directory is what keeps other users out: refuse one they can enter.
	fi, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	// (Windows has no such modes; a user's own application data is private.)
	if runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s must be private to you (chmod 700)", dir)
	}
	if fi, err := os.Lstat(socket); err == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("%s exists and is not a socket", socket)
		}
		if c, err := net.DialTimeout("unix", socket, time.Second); err == nil {
			_ = c.Close()
			return nil, ErrRunning
		}
		if err := os.Remove(socket); err != nil {
			return nil, err
		}
	}
	l, err := net.Listen("unix", socket)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(socket, 0o600); err != nil {
		_ = l.Close()
		return nil, err
	}
	return l, nil
}

// Serve runs the API until ctx ends: on the socket, and on the guarded loopback
// port for browsers if it was turned on.
func (s *Server) Serve(ctx context.Context, l net.Listener) error {
	var conns connTracker
	srv := &http.Server{Handler: s.SocketHandler(), ReadHeaderTimeout: 5 * time.Second, ConnState: conns.hook}
	errc := make(chan error, 1)
	s.sockL = l
	kept := newKeptListener(l, s)
	go func() { errc <- srv.Serve(kept) }()
	s.startSavedHTTP()
	defer s.stopHTTP()
	s.startSaved()
	defer s.stopAll()
	rctx, stopRechecks := context.WithCancel(ctx)
	defer stopRechecks()
	go s.recheckLoop(rctx)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		grace := 5 * time.Second
		if s.handingOff.Load() {
			grace = handoffGrace
		}
		// Every request taken is answered, also those read only now (see drain).
		if err := drain(srv, kept, &conns, grace); err != nil {
			log.Printf("control: %v", err)
			_ = srv.Close()
		}
		return nil
	}
}

// nameFor derives a remote's name from its host when none is given: an IP
// address or a name with dots isn't one, so other characters become "-"
// (203.0.113.10 becomes 203-0-113-10, nas.local becomes nas-local).
func nameFor(host string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.Trim(host, "[]")) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	name := dashes.ReplaceAllString(b.String(), "-")
	name = strings.Trim(name, "-_")
	if len(name) > 63 {
		name = strings.Trim(name[:63], "-_")
	}
	return name
}
