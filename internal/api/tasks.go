// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"errors"
	"net/http"
	"regexp"
	"time"

	"github.com/Serraniel/nepfleet/internal/auth"
)

// TaskInfo is one of a stack's scheduled tasks (spec.tasks), with its last run.
type TaskInfo struct {
	Name     string    `json:"name"`
	Service  string    `json:"service"`
	Command  []string  `json:"command"`
	Schedule string    `json:"schedule"`
	Next     time.Time `json:"next"`
	Last     *TaskRun  `json:"last,omitempty"`
}

// TaskRun is what a task's run did.
type TaskRun struct {
	Started  time.Time `json:"started"`
	Duration string    `json:"duration"`
	OK       bool      `json:"ok"`
	Exit     int       `json:"exit"`
	Error    string    `json:"error,omitempty"`
	// Output is the end of what it printed.
	Output string `json:"output"`
	By     string `json:"by"`
}

var taskName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

func registerTasks(mux *http.ServeMux, o Options, l *limiter, js *jobs) {
	// Their output can hold anything the command prints: as logs, edit.
	mux.HandleFunc("GET /api/v1/stacks/{name}/tasks", requireAuth(o, l, auth.ScopeEdit, forStack(auth.ScopeEdit, func(w http.ResponseWriter, r *http.Request, name string) {
		if o.Tasks == nil {
			http.Error(w, "no fleet", http.StatusServiceUnavailable)
			return
		}
		ts, err := o.Tasks(r.Context(), name)
		if writeErr(w, err) {
			return
		}
		writeJSON(w, ts)
	})))
	// Running one is like restarting a service: apply.
	mux.HandleFunc("POST /api/v1/stacks/{name}/tasks/{task}/run", requireAuth(o, l, auth.ScopeApply, forStack(auth.ScopeApply, func(w http.ResponseWriter, r *http.Request, name string) {
		if o.StartTask == nil {
			http.Error(w, "no fleet", http.StatusServiceUnavailable)
			return
		}
		task := r.PathValue("task")
		if !taskName.MatchString(task) {
			http.Error(w, "not a task name", http.StatusBadRequest)
			return
		}
		t, _ := TokenFrom(r.Context())
		run, err := o.StartTask(r.Context(), name, task, t.Name)
		switch {
		case errors.Is(err, ErrBusy):
			http.Error(w, "the task is running already", http.StatusConflict)
			return
		case writeErr(w, err):
			return
		}
		logf("api: %q runs task %s of %s (token %s)", t.Name, task, name, t.ID)
		job := js.start("task", name, t.Name, func(l *jobLog) error { return run(l) })
		w.Header().Set("Location", "/api/v1/jobs/"+job.ID)
		w.WriteHeader(http.StatusAccepted)
		writeJSON(w, job)
	})))
}
