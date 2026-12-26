// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Serraniel/nepfleet/internal/auth"
)

// ContainerDetails is what one needs to see why a container misbehaves
// (Compose only: a swarm task may run on another node).
type ContainerDetails struct {
	Name     string `json:"name"`
	Service  string `json:"service"`
	Image    string `json:"image"`
	ImageID  string `json:"imageId"`
	State    string `json:"state"`
	ExitCode int    `json:"exitCode"`
	// OOMKilled: the kernel ended it for using more memory than it may.
	OOMKilled bool   `json:"oomKilled"`
	Error     string `json:"error,omitempty"` // why Docker couldn't start it
	Started   string `json:"started,omitempty"`
	Finished  string `json:"finished,omitempty"`
	Restarts  int    `json:"restarts"`
	// RestartPolicy is no, always, unless-stopped or on-failure.
	RestartPolicy string `json:"restartPolicy,omitempty"`
	User          string `json:"user,omitempty"`
	// Command is the entrypoint with its arguments.
	Command []string `json:"command"`
	// Env are the names of its environment variables, never the values.
	Env []string `json:"env"`
	// Health is empty without a health check; HealthLog are its last runs.
	Health    string           `json:"health,omitempty"`
	HealthLog []HealthRun      `json:"healthLog"`
	Mounts    []ContainerMount `json:"mounts"`
	Networks  []ContainerNet   `json:"networks"`
	// Ports are the published ones, as "127.0.0.1:8080->80/tcp".
	Ports []string `json:"ports"`
	// MemoryLimit is in bytes; 0 is none.
	MemoryLimit int64 `json:"memoryLimit"`
	// Usage is what it uses now; missing when it isn't running.
	Usage *ContainerUsage `json:"usage,omitempty"`
}

// HealthRun is one run of a health check.
type HealthRun struct {
	Start    string `json:"start"`
	ExitCode int    `json:"exitCode"`
	Output   string `json:"output"`
}

// ContainerMount is a volume or bind mount of a container.
type ContainerMount struct {
	Type        string `json:"type"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
	ReadOnly    bool   `json:"readOnly"`
}

// ContainerNet is a network a container is on.
type ContainerNet struct {
	Name    string   `json:"name"`
	IP      string   `json:"ip,omitempty"`
	Aliases []string `json:"aliases"`
}

// ContainerUsage is docker stats' answer, in its words ("12.5MiB / 1GiB").
type ContainerUsage struct {
	CPU       string `json:"cpu"`
	Memory    string `json:"memory"`
	NetIO     string `json:"netIO"`
	BlockIO   string `json:"blockIO"`
	Processes string `json:"processes"`
}

// ExecRequest is a command to run in a container.
type ExecRequest struct {
	// Command is the argv; no shell is added.
	Command []string `json:"command"`
	// Timeout in seconds, 1 to 90 (default 30).
	Timeout int `json:"timeout,omitempty"`
}

// ExecResult is what the command did.
type ExecResult struct {
	ExitCode int `json:"exitCode"`
	// Output is stdout and stderr, at most 1 MB.
	Output string `json:"output"`
	// TimedOut: NepFleet stopped waiting. Docker can't end a command it
	// started this way, so it may still run in the container.
	TimedOut bool `json:"timedOut"`
}

// InspectFunc describes one container of a stack (Options.Inspect).
type InspectFunc func(ctx context.Context, stack, container string) (ContainerDetails, error)

// ExecFunc runs a command in a running container of a stack (Options.Exec).
type ExecFunc func(ctx context.Context, stack, container string, command []string) (ExecResult, error)

// Limits of one exec.
const (
	defaultExecTimeout = 30
	maxExecTimeout     = 90 // proxies such as Cloudflare give up after 100 s
	maxExecArgs        = 100
)

// execSlots bounds the commands running at once.
var execSlots = make(chan struct{}, 8)

func registerDebug(mux *http.ServeMux, o Options, l *limiter) {
	// Edit scope, as for logs: health check output and arguments can hold
	// what reading secrets would show.
	mux.HandleFunc("GET /api/v1/stacks/{name}/containers/{container}/inspect", requireAuth(o, l, auth.ScopeEdit, forStack(auth.ScopeEdit, func(w http.ResponseWriter, r *http.Request, name string) {
		if o.Inspect == nil {
			http.Error(w, "no fleet", http.StatusServiceUnavailable)
			return
		}
		container := r.PathValue("container")
		if !serviceName.MatchString(container) {
			http.Error(w, ErrNotFound.Error(), http.StatusNotFound)
			return
		}
		d, err := o.Inspect(r.Context(), name, container)
		if debugErr(w, err) {
			return
		}
		writeJSON(w, d)
	})))
	// Edit scope: whoever may change a stack's files can already run anything
	// in its containers. Off unless the server allows it (--allow-exec).
	mux.HandleFunc("POST /api/v1/stacks/{name}/containers/{container}/exec", requireAuth(o, l, auth.ScopeEdit, forStack(auth.ScopeEdit, func(w http.ResponseWriter, r *http.Request, name string) {
		if o.Exec == nil {
			http.Error(w, "running commands in containers is off on this server: start serve with --allow-exec", http.StatusForbidden)
			return
		}
		t, _ := TokenFrom(r.Context())
		if t.ID == "session" && !o.Accounts.recentlyVerified(r) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"verify":true,"message":"confirm it's you with a passkey, then run it again"}` + "\n"))
			return
		}
		container := r.PathValue("container")
		if !serviceName.MatchString(container) {
			http.Error(w, ErrNotFound.Error(), http.StatusNotFound)
			return
		}
		var req ExecRequest
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil || len(req.Command) == 0 || len(req.Command) > maxExecArgs || req.Command[0] == "" ||
			slices.ContainsFunc(req.Command, func(a string) bool { return strings.ContainsRune(a, 0) }) {
			http.Error(w, `send {"command": ["sh", "-c", "…"], "timeout": 30}`, http.StatusBadRequest)
			return
		}
		if req.Timeout == 0 {
			req.Timeout = defaultExecTimeout
		}
		if req.Timeout < 1 || req.Timeout > maxExecTimeout {
			http.Error(w, "timeout is 1 to 90 seconds", http.StatusBadRequest)
			return
		}
		select {
		case execSlots <- struct{}{}:
			defer func() { <-execSlots }()
		default:
			w.Header().Set("Retry-After", "10")
			http.Error(w, "too many commands run at once", http.StatusServiceUnavailable)
			return
		}
		extendDeadlines(w, (maxExecTimeout+30)*time.Second)
		// Only the program's name: arguments may hold secrets.
		logf("api: %q runs %q in %s/%s (token %s)", t.Name, req.Command[0], name, container, t.ID)
		ctx, cancel := context.WithTimeout(r.Context(), time.Duration(req.Timeout)*time.Second)
		defer cancel()
		res, err := o.Exec(ctx, name, container, req.Command)
		if debugErr(w, err) {
			return
		}
		writeJSON(w, res)
	})))
}

func debugErr(w http.ResponseWriter, err error) bool {
	if errors.Is(err, ErrNotSupported) {
		http.Error(w, "only for Compose stacks: a swarm task may run on another node", http.StatusUnprocessableEntity)
		return true
	}
	return writeErr(w, err)
}

// extendDeadlines gives a slow answer more time than the server's timeouts,
// which are for short ones. The read deadline counts too: once it passes,
// net/http takes the client for gone and cancels the request.
func extendDeadlines(w http.ResponseWriter, d time.Duration) {
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(d))
	_ = rc.SetWriteDeadline(time.Now().Add(d))
}
