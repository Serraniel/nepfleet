// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/Serraniel/nepfleet/internal/auth"
)

// RemovalPlan is what removing a stack does, as nepfleet remove shows it
// before asking. Its ID goes back with the request, so what runs is what
// was reviewed.
type RemovalPlan struct {
	ID    string `json:"id"`
	Stack string `json:"stack"`
	Mode  string `json:"mode"`
	// Directory is the stack's folder in the fleet repository; it is removed
	// in one commit, and history keeps it.
	Directory string `json:"directory"`
	// Containers are the stack's containers (Compose) or services (Swarm)
	// on this host.
	Containers []string `json:"containers"`
	// Volumes are the stack's volumes on this host. They are kept unless the
	// data is deleted too.
	Volumes []RemovalVolume `json:"volumes"`
	// WorkDir is the stack's working directory on the server's host. Its
	// rendered files (compose.yaml, .env, …) are deleted; WorkData is the
	// rest, by top-level entry ("config/"): what bind mounts hold and
	// containers wrote. That is data: kept unless the data is deleted too,
	// and not in the backup.
	WorkDir  string   `json:"workDir"`
	WorkData []string `json:"workData"`
	// Backup: a backup is taken by default, because a volume is marked
	// backup: true. BackupUnavailable says why none can be taken.
	Backup            bool   `json:"backup"`
	BackupUnavailable string `json:"backupUnavailable,omitempty"`
	// BackupFolder is where the archive goes, on the server's host.
	BackupFolder string `json:"backupFolder"`
	// DNS are the stack's names whose A and AAAA records Caddy keeps, at
	// DNSProvider: deleted if they point at this host alone.
	DNS         []string `json:"dns"`
	DNSProvider string   `json:"dnsProvider,omitempty"`
	// DNSManual are names NepFleet doesn't delete records of, with why: to
	// check, and delete by hand where they point at this host.
	DNSManual []string `json:"dnsManual"`
	// Monitors are the Uptime Kuma monitors from the stack's labels; AutoKuma
	// deletes them when the containers are gone, and the removal checks.
	Monitors []string `json:"monitors"`
	// Tokens are the stack's own API tokens, revoked.
	Tokens []string `json:"tokens"`
	// SignOnClient is the stack's client in the fleet's identity provider,
	// deleted if NepFleet made it.
	SignOnClient string `json:"signOnClient,omitempty"`
	// Blocked are reasons force overrides: other stacks need this system
	// stack. Refused are reasons nothing overrides.
	Blocked []string `json:"blocked"`
	Refused []string `json:"refused"`
	// Warnings don't stop the removal but are worth reading first: a fleet
	// that syncs from origin, files git ignores, a token store that can't be
	// read.
	Warnings []string `json:"warnings"`
	// Steps are what the removal does, in order, with the defaults.
	Steps []string `json:"steps"`
}

// RemovalVolume is one of the stack's volumes.
type RemovalVolume struct {
	Name string `json:"name"`
	// Key is its name in the compose file.
	Key string `json:"key"`
	// Backup: the template keeps it in backups (plain stacks: always).
	Backup bool `json:"backup"`
}

// RemoveRequest removes a stack whose removal plan was reviewed. Deleting
// the data needs the stack's name in Confirm.
type RemoveRequest struct {
	Plan       string `json:"plan"`
	SkipBackup bool   `json:"skipBackup,omitempty"`
	DeleteData bool   `json:"deleteData,omitempty"`
	Confirm    string `json:"confirm,omitempty"`
	// Force removes a system stack that other stacks need (RemovalPlan.Blocked).
	Force bool `json:"force,omitempty"`
}

// RemovalReport is what a removal did, the result of its job.
type RemovalReport struct {
	// Commit removed the stack's directory ("" if it didn't get that far).
	Commit string `json:"commit,omitempty"`
	// Backup is the archive to restore from: nepfleet restore --archive.
	Backup string `json:"backup,omitempty"`
	// Removed and Kept are one line each: what went, and what stays and why
	// (volumes, DNS records, monitors).
	Removed  []string `json:"removed"`
	Kept     []string `json:"kept"`
	Warnings []string `json:"warnings"`
}

// RefusedError is a removal that the plan refuses, with why (409).
type RefusedError struct{ Reason string }

func (e RefusedError) Error() string { return e.Reason }

func registerRemove(mux *http.ServeMux, o Options, l *limiter, js *jobs) {
	mux.HandleFunc("GET /api/v1/stacks/{name}/removal", requireAuth(o, l, auth.ScopeEdit, forStack(auth.ScopeEdit, func(w http.ResponseWriter, r *http.Request, name string) {
		if o.RemovalPlan == nil {
			http.Error(w, "no fleet", http.StatusServiceUnavailable)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		defer cancel()
		p, err := o.RemovalPlan(ctx, name)
		if writeErr(w, err) {
			return
		}
		writeJSON(w, p)
	})))
	mux.HandleFunc("DELETE /api/v1/stacks/{name}", requireAuth(o, l, auth.ScopeEdit, forStack(auth.ScopeEdit, func(w http.ResponseWriter, r *http.Request, name string) {
		if o.StartRemove == nil {
			http.Error(w, "no fleet", http.StatusServiceUnavailable)
			return
		}
		if !mayChangeAccess(w, r, o) {
			return
		}
		var req RemoveRequest
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil || req.Plan == "" {
			http.Error(w, `send {"plan": "<id of the reviewed removal plan>", "skipBackup": false, "deleteData": false, "confirm": "<stack name, to delete the data>"}`, http.StatusBadRequest)
			return
		}
		t, _ := TokenFrom(r.Context())
		// Deleting data can't be undone: for a token, only an admin one.
		if req.DeleteData && t.ID != "session" && t.Scope != auth.ScopeAdmin {
			http.Error(w, "deleting a stack's data needs an admin token, or signing in", http.StatusForbidden)
			return
		}
		if req.DeleteData && req.Confirm != name {
			http.Error(w, "type the stack's name to delete its data too", http.StatusConflict)
			return
		}
		run, err := o.StartRemove(r.Context(), name, req, t.Name)
		var refused RefusedError
		var invalid InvalidError
		switch {
		case errors.Is(err, ErrBusy), errors.Is(err, ErrPlanChanged), errors.As(err, &refused):
			http.Error(w, err.Error(), http.StatusConflict)
			return
		case errors.As(err, &invalid):
			http.Error(w, invalid.Reason, http.StatusUnprocessableEntity)
			return
		case writeErr(w, err):
			return
		}
		logf("api: %q removes %s (data deleted: %v, token %s)", t.Name, name, req.DeleteData, t.ID)
		job := js.startWithResult("remove", name, t.Name, func(l *jobLog) (any, error) {
			rep, err := run(l)
			return rep, err
		})
		w.Header().Set("Location", "/api/v1/jobs/"+job.ID)
		w.WriteHeader(http.StatusAccepted)
		writeJSON(w, job)
	})))
}

// RemoveFunc is Options.StartRemove's job: it logs to log and reports what
// it did, also when it fails partway.
type RemoveFunc func(log io.Writer) (RemovalReport, error)
