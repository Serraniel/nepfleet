// SPDX-License-Identifier: AGPL-3.0-or-later

// Package api serves the optional HTTP API used by nepfleet-ui.
//
// /healthz, /api/v1/info, /api/v1/openapi.yaml and /api/v1/schemas/* are open; everything else needs
// a bearer token (internal/auth) with a fitting scope, or a person's session.
// openapi.yaml describes it all.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Serraniel/nepfleet/internal/auth"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"time"
)

// Info is returned by GET /api/v1/info so a frontend can identify a backend.
type Info struct {
	Name       string `json:"name"`
	Version    string `json:"version"`
	APIVersion string `json:"apiVersion"`
}

// StackInfo is a stack as GET /api/v1/stacks lists it.
type StackInfo struct {
	Name     string `json:"name"`
	Target   string `json:"target"`
	Mode     string `json:"mode"`
	Apply    string `json:"apply"`
	Template string `json:"template,omitempty"` // source/name@version
	Updates  string `json:"updates"`
	// URL is where its web UI is, if its settings say.
	URL string `json:"url,omitempty"`
	// Links are other places to look at it, such as its logs.
	Links []StackLink `json:"links,omitempty"`
	// Uses are the values it takes from other stacks: names only, never values.
	Uses []StackRef `json:"uses,omitempty"`
	// State is running, unhealthy, partial or stopped, from this host's containers;
	// empty for stacks on other hosts, swarm stacks, and ones not applied.
	State string `json:"state,omitempty"`
	// Problems keep it from being planned or updated, from the last plan or
	// reconcile round while its files are unchanged since. None when it's fine
	// or nothing looked yet.
	Problems []StackProblem `json:"problems,omitempty"`
}

// The kinds of StackProblem.
const (
	// ProblemMissingInput: required inputs have no value (Inputs names them).
	ProblemMissingInput = "missing-input"
	// ProblemTemplate: the template can't be used, e.g. it's invalid or needs
	// a newer NepFleet.
	ProblemTemplate = "template"
	// ProblemPlan: any other reason it can't be planned.
	ProblemPlan = "plan"
	// ProblemUpdateBlocked: a template update waits for a person's decision.
	ProblemUpdateBlocked = "update-blocked"
)

// StackProblem is something a person has to fix for a stack.
type StackProblem struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
	// Inputs are the missing ones, for kind missing-input.
	Inputs []ProblemInput `json:"inputs,omitempty"`
}

// UnplannableError is a stack that can't be planned for a reason its owner
// fixes (a required input without a value, a template it can't use): the
// reason is told to the client, with the problems as GET /api/v1/stacks lists
// them, as 422. Internal errors (I/O, decrypting) stay in the server's log.
type UnplannableError struct {
	Reason   string
	Problems []StackProblem
}

func (e *UnplannableError) Error() string { return e.Reason }

// FleetError is a fleet repository that doesn't validate, such as a
// stack.yaml with a mistake: its owner fixes it in the files, so the reason
// is told, as 422. A repository that can't be read is an internal error.
type FleetError struct{ Reason string }

func (e FleetError) Error() string { return e.Reason }

// ProblemInput names an input of a stack's template.
type ProblemInput struct {
	Name  string `json:"name"`
	Title string `json:"title,omitempty"`
}

// StackRef is one value a stack takes from another, as {from, value|secret}.
type StackRef struct {
	// Key is the name of the value in this stack.
	Key  string `json:"key"`
	From string `json:"from"`
	// Value or Secret names what's taken.
	Value  string `json:"value,omitempty"`
	Secret string `json:"secret,omitempty"`
}

// StackLink is a place to look at a stack.
type StackLink struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// HistoryEntry is one commit that touched a stack.
type HistoryEntry struct {
	Commit  string `json:"commit"`
	Date    string `json:"date"` // RFC 3339
	Author  string `json:"author"`
	Subject string `json:"subject"`
	// Applied marks the revision running now.
	Applied bool `json:"applied,omitempty"`
	// KnownGood marks a revision that ran stably.
	KnownGood bool `json:"knownGood,omitempty"`
}

// ErrNotFound is what Plan and History return for an unknown stack.
var ErrNotFound = errors.New("no such stack")

// Options configure the API server.
type Options struct {
	Info Info
	// Tokens authenticate requests; nil refuses everything but the open
	// endpoints.
	Tokens *auth.Store
	// Accounts lets people sign in with passkeys; nil means tokens only.
	Accounts *Accounts
	// TrustedProxies are reverse proxies whose X-Forwarded-For names the
	// client (for the lockout after failed logins).
	TrustedProxies []*net.IPNet
	// Plan is what applying a stack would change (deploy.Plan, secrets
	// masked).
	Plan func(ctx context.Context, stack string, updateLock bool) (any, error)
	// StartApply checks that the stack's plan still has the ID the client
	// reviewed (and that destructive changes are confirmed) and returns the
	// apply to run in the background. Errors: ErrNotFound, ErrBusy,
	// ErrPlanChanged, ErrNeedsConfirm.
	StartApply func(ctx context.Context, stack, planID string, confirmDestructive, updateLock bool, by string) (func(log io.Writer) error, error)
	// StartRollback returns a rollback to a commit of the stack's own history,
	// to run in the background.
	StartRollback func(ctx context.Context, stack, commit string, confirmDestructive bool, by string) (func(log io.Writer) error, error)
	// Templates is the catalogue of every template source of the fleet.
	Templates func(ctx context.Context) (any, error)
	// Events returns events newer than the ID, at most limit, as far as allow
	// lets through.
	Events func(after int64, limit int, allow func(stack string) bool) (any, error)
	// History lists the last n commits of a stack, newest first.
	History func(ctx context.Context, stack string, n int) ([]HistoryEntry, error)
	// Stacks lists the fleet's stacks.
	Stacks func() ([]StackInfo, error)
	// Updates is what the registries have for a stack's images: newer tags in
	// and beyond each track, and tags rebuilt since lock.yaml pinned them.
	Updates func(ctx context.Context, stack string) ([]ImageUpdate, error)
	// Containers lists a stack's containers (Compose) or tasks (Swarm).
	Containers ContainersFunc
	// Verify compares what Docker runs of a stack with the repository.
	Verify VerifyFunc
	// ServiceAction restarts, stops or starts one service of a stack.
	ServiceAction ServiceActionFunc
	// Logs returns the last lines of one of a stack's containers.
	Logs LogsFunc
	// FollowLogs streams one of a stack's containers' output as it comes.
	FollowLogs FollowLogsFunc
	// Inspect describes one of a stack's containers, to debug it.
	Inspect InspectFunc
	// Exec runs a command in one of a stack's containers (nil: not allowed).
	Exec ExecFunc
	// MCP serves the Model Context Protocol at /api/v1/mcp, for AI agents.
	MCP bool
	// Maintenance lists the maintenance windows of the fleet's Uptime Kuma
	// instances.
	Maintenance func(ctx context.Context) ([]KumaMaintenance, error)
	// KeyBackup encrypts the server's age key to recipients (age --armor) and
	// records the backup, as nepfleet key backup. ErrNoKeyFile when it can't.
	KeyBackup func(ctx context.Context, recipients []string, by string) ([]byte, error)
	// Mirror is how the pushes to spec.mirrors went; with run, it pushes first
	// (nepfleet mirror).
	Mirror func(ctx context.Context, run bool) ([]MirrorStatus, error)
	// AddMirror adds a mirror to spec.mirrors, with a deploy key it makes
	// (ssh) or the token (https) stored encrypted, and commits that.
	AddMirror func(ctx context.Context, req MirrorAdd, kind MirrorKind, by string) (MirrorAdded, error)
	// RemoveMirror takes a mirror out of spec.mirrors, with the secrets the
	// app stored for it, and commits that. ErrNoMirror when there is none.
	RemoveMirror func(ctx context.Context, id, by string) (string, error)
	// StartUpdates runs updates apply (now: also outside the update window);
	// like StartApply, it answers the run to start as a job.
	StartUpdates func(ctx context.Context, now bool, by string) (func(log io.Writer) error, error)
	// ComposeProjects lists the Compose projects of the server's Docker;
	// ImportCompose imports one as a stack, adopted and committed as by.
	ComposeProjects func(ctx context.Context) ([]ComposeProject, error)
	ImportCompose   func(ctx context.Context, req ImportCompose, by string) (ImportResult, error)
	// Backups lists the archives a stack can be restored from; StartRestore
	// restores its volumes from one, answering the run to start as a job.
	Backups      func(ctx context.Context, stack string) (Backups, error)
	StartRestore func(ctx context.Context, stack, archive string, volumes []string, by string) (func(log io.Writer) error, error)
	// Tasks lists a stack's scheduled tasks; StartTask runs one now, as a job
	// (ErrNotFound for an unknown task, ErrBusy while it runs already).
	Tasks     func(ctx context.Context, stack string) ([]TaskInfo, error)
	StartTask func(ctx context.Context, stack, task, by string) (func(log io.Writer) error, error)
	// RemovalPlan is what removing a stack does; StartRemove checks the
	// request against it (ErrPlanChanged, RefusedError, ErrBusy) and answers
	// the removal to run as a job.
	RemovalPlan func(ctx context.Context, stack string) (RemovalPlan, error)
	StartRemove func(ctx context.Context, stack string, req RemoveRequest, by string) (RemoveFunc, error)
	// Match is which templates of a source run a plain stack's images.
	Match func(ctx context.Context, stack, source string) (TemplateMatches, error)
	// Render is what a stack renders to, secrets masked, as nepfleet render.
	Render func(ctx context.Context, stack string) ([]RenderedFile, error)
	// EgressAllow adds to a stack's egress allow list and commits it as by,
	// without applying. Errors: InvalidError, ErrBusy, ErrUncommitted.
	EgressAllow func(ctx context.Context, stack string, add []string, by string) (EgressAllowResult, error)
	// Egress is what a stack's egress sidecars recorded or refused.
	Egress func(ctx context.Context, stack string) (*StackEgress, error)
	// SyncStatus is where the fleet repository stands against its origin;
	// SyncNow starts a sync in the background (nil: sync is off). SyncSecret
	// verifies forges' webhook signatures (empty: webhooks are refused).
	SyncStatus func() SyncStatus
	SyncNow    func()
	SyncSecret string
	// FleetRemote says whether the fleet repository has a git remote, and
	// its URL without credentials ("" when it can't be shown safely).
	FleetRemote func() (url string, ok bool, err error)
	// NewStack creates and commits a stack from a template, without applying
	// it. Errors: ErrStackExists, InvalidError, ErrBusy.
	NewStack func(ctx context.Context, req NewStack, by string) (NewStackResult, error)
	// SBOM is a stack's CycloneDX document, or with stack "" the fleet's
	// over the stacks allow lets through; contents also lists what's in the
	// images (slower).
	SBOM func(ctx context.Context, stack string, allow func(string) bool, contents bool) (any, error)
	// Doctor checks the server's host, as nepfleet doctor and doctor --security.
	Doctor func(ctx context.Context) (DoctorReport, error)
	// DNSRecords turns on Caddy's DNS records for a zone and commits it.
	DNSRecords func(ctx context.Context, zone, by string) (DNSRecordsResult, error)
	// IngressIPv6 checks that the ingress network can be given IPv6 and
	// starts recreating it so, in the background. Errors: InvalidError (it
	// can't, or has IPv6), ErrBusy.
	IngressIPv6 func(ctx context.Context, by string) error
	// Channels names fleet.yaml's notification channels; TestChannel sends
	// one a test message (ErrNoChannel for an unknown name).
	Channels    func() ([]string, error)
	TestChannel func(ctx context.Context, name string) error
	// Deliveries is each channel's last send attempt (nil: not kept).
	Deliveries func() (map[string]ChannelDelivery, error)
	// SetChannel adds or replaces a channel: its shoutrrr URL stored
	// encrypted, a route of events at minSeverity and above if none sends
	// to it, committed. RemoveChannel deletes it (ErrNoChannel if unknown).
	// Both return the commit; errors: InvalidError, ErrBusy, ErrUncommitted.
	SetChannel func(ctx context.Context, name, url, minSeverity, by string) (string, error)
	// Routes lists, and SetRoutes replaces, notifications.routes.
	Routes        RoutesFunc
	SetRoutes     SetRoutesFunc
	RemoveChannel func(ctx context.Context, name, by string) (string, error)
	// Mail reads fleet.yaml's spec.mail, without the password. SetMail
	// writes it, and the password (encrypted in fleet.secret.yaml) as
	// MailUpdate says, in one commit; RemoveMail deletes both (ErrNoMail
	// when there are none). Errors: InvalidError, ErrBusy, ErrUncommitted.
	// TestMail sends a test mail to an address with the saved settings
	// (ErrNoMail); its errors never contain the password.
	Mail       func(ctx context.Context) (MailSettings, error)
	SetMail    func(ctx context.Context, m MailUpdate, by string) (commit string, err error)
	RemoveMail func(ctx context.Context, by string) (commit string, err error)
	TestMail   func(ctx context.Context, to string) error
	// SignOn reads fleet.yaml's spec.signOn and each stack's sign-on mode.
	// SetSignOn names a provider stack (InvalidError when it isn't one
	// NepFleet supports), RemoveSignOn clears it (ErrNoSignOn). StackSignOn
	// and SetStackSignOn read and write a stack's spec.signOn. Writes commit
	// as by; errors: InvalidError, ErrBusy, ErrUncommitted, ErrNotFound.
	SignOn         func(ctx context.Context) (SignOnSettings, error)
	SetSignOn      func(ctx context.Context, provider, by string) (commit string, err error)
	RemoveSignOn   func(ctx context.Context, by string) (commit string, err error)
	StackSignOn    func(ctx context.Context, stack string) (StackSignOn, error)
	SetStackSignOn func(ctx context.Context, stack string, u StackSignOnUpdate, by string) (commit string, err error)
	// Features are the opt-in system stacks and the stacks providing them.
	Features func() ([]Feature, error)
	// SecretKeys lists the keys of a stack's encrypted values, or of the
	// fleet's with stack "". SetSecret stores one encrypted and commits it as
	// by; a nil value removes it (ErrNoSecret when there is none). Values are
	// never read back.
	SecretKeys func(ctx context.Context, stack string) ([]string, error)
	SetSecret  func(ctx context.Context, stack, key string, value *string, by string) (commit string, err error)
	// StackInputs lists a stack's template inputs and whether each is set;
	// SetInputs sets several in one commit (secret ones encrypted).
	StackInputs func(ctx context.Context, stack string) ([]StackInput, error)
	SetInputs   func(ctx context.Context, stack string, values map[string]string, by string) (commit string, err error)
	// StackFiles lists a stack's editable files, without encrypted values (edit scope:
	// files/ may hold plain configuration a read token shouldn't see).
	StackFiles func(ctx context.Context, stack string) ([]StackFile, error)
	// EditStack writes and commits a change to a stack's files, without
	// applying it. Errors: ErrStale, ErrBadPath, InvalidError, ErrBusy.
	EditStack func(ctx context.Context, stack string, e StackEdit, by string, stacks []string) (EditResult, error)
	// Alert sends an alert from another tool to the fleet's notification
	// channels, with their dedup and quiet hours.
	Alert func(ctx context.Context, a Alert) error
	// AllowedOrigins are the frontends allowed to call this backend from a
	// browser. Empty means same-origin only. "*" is never accepted.
	AllowedOrigins []string
}

// Handler returns the API's http.Handler.
func Handler(o Options) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /api/v1/info", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, o.Info)
	})
	mux.HandleFunc("GET /api/v1/openapi.yaml", serveOpenAPI)
	mux.HandleFunc("GET /api/v1/schemas/{file}", serveSchema)
	l := newLimiter()
	mux.HandleFunc("GET /api/v1/stacks", requireAuth(o, l, auth.ScopeRead, func(w http.ResponseWriter, r *http.Request) {
		if o.Stacks == nil {
			http.Error(w, "no fleet", http.StatusServiceUnavailable)
			return
		}
		all, err := o.Stacks()
		if writeErr(w, err) {
			return
		}
		t, _ := TokenFrom(r.Context())
		out := []StackInfo{}
		for _, s := range all {
			if t.Allows(auth.ScopeRead, s.Name) {
				// A stack this token doesn't cover stays unnamed here too.
				s.Uses = slices.DeleteFunc(slices.Clone(s.Uses), func(u StackRef) bool {
					return !t.Allows(auth.ScopeRead, u.From)
				})
				out = append(out, s)
			}
		}
		writeJSON(w, out)
	}))
	mux.HandleFunc("GET /api/v1/stacks/{name}", requireAuth(o, l, auth.ScopeRead, forStack(auth.ScopeRead, func(w http.ResponseWriter, r *http.Request, name string) {
		if o.Stacks == nil {
			http.Error(w, "no fleet", http.StatusServiceUnavailable)
			return
		}
		all, err := o.Stacks()
		if writeErr(w, err) {
			return
		}
		i := slices.IndexFunc(all, func(s StackInfo) bool { return s.Name == name })
		if i < 0 {
			http.Error(w, ErrNotFound.Error(), http.StatusNotFound)
			return
		}
		s := all[i]
		t, _ := TokenFrom(r.Context())
		s.Uses = slices.DeleteFunc(slices.Clone(s.Uses), func(u StackRef) bool {
			return !t.Allows(auth.ScopeRead, u.From)
		})
		writeJSON(w, s)
	})))
	mux.HandleFunc("GET /api/v1/stacks/{name}/plan", requireAuth(o, l, auth.ScopeRead, forStack(auth.ScopeRead, func(w http.ResponseWriter, r *http.Request, name string) {
		if o.Plan == nil {
			http.Error(w, "no fleet", http.StatusServiceUnavailable)
			return
		}
		p, err := o.Plan(r.Context(), name, r.URL.Query().Get("updateLock") == "true")
		if writeErr(w, err) {
			return
		}
		writeJSON(w, p)
	})))
	mux.HandleFunc("GET /api/v1/templates", requireAuth(o, l, auth.ScopeRead, func(w http.ResponseWriter, r *http.Request) {
		if o.Templates == nil {
			http.Error(w, "no fleet", http.StatusServiceUnavailable)
			return
		}
		c, err := o.Templates(r.Context())
		if writeErr(w, err) {
			return
		}
		writeJSON(w, c)
	}))
	mux.HandleFunc("GET /metrics", requireAuth(o, l, auth.ScopeMetrics, serveMetrics(o)))
	mux.HandleFunc("GET /api/v1/events/stream", requireAuth(o, l, auth.ScopeRead, streamEvents(o)))
	mux.HandleFunc("GET /api/v1/events", requireAuth(o, l, auth.ScopeRead, func(w http.ResponseWriter, r *http.Request) {
		if o.Events == nil {
			http.Error(w, "no events", http.StatusServiceUnavailable)
			return
		}
		q := r.URL.Query()
		after, _ := strconv.ParseInt(q.Get("after"), 10, 64)
		limit := 100
		if n, err := strconv.Atoi(q.Get("limit")); err == nil && n > 0 && n <= 500 {
			limit = n
		}
		t, _ := TokenFrom(r.Context())
		// Events about the whole host are for tokens that cover everything.
		allow := func(stack string) bool {
			if stack == "" {
				return len(t.Stacks) == 0
			}
			return t.Allows(auth.ScopeRead, stack)
		}
		ev, err := o.Events(after, limit, allow)
		if writeErr(w, err) {
			return
		}
		writeJSON(w, ev)
	}))
	js := newJobs()
	registerRestore(mux, o, l, js)
	registerTasks(mux, o, l, js)
	registerRemove(mux, o, l, js)
	mux.HandleFunc("POST /api/v1/stacks/{name}/apply", requireAuth(o, l, auth.ScopeApply, forStack(auth.ScopeApply, func(w http.ResponseWriter, r *http.Request, name string) {
		if o.StartApply == nil {
			http.Error(w, "no fleet", http.StatusServiceUnavailable)
			return
		}
		var req struct {
			Plan               string `json:"plan"`
			ConfirmDestructive bool   `json:"confirmDestructive"`
			// UpdateLock applies a plan made with ?updateLock=true: newer digests
			// and the template source's current commit.
			UpdateLock bool `json:"updateLock"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil || req.Plan == "" {
			http.Error(w, `send {"plan": "<id of the reviewed plan>"}`, http.StatusBadRequest)
			return
		}
		t, _ := TokenFrom(r.Context())
		run, err := o.StartApply(r.Context(), name, req.Plan, req.ConfirmDestructive, req.UpdateLock, t.Name)
		switch {
		case errors.Is(err, ErrBusy), errors.Is(err, ErrPlanChanged), errors.Is(err, ErrNeedsConfirm):
			http.Error(w, err.Error(), http.StatusConflict)
			return
		case writeErr(w, err):
			return
		}
		logf("api: %s applies %s (token %s)", t.Name, name, t.ID)
		job := js.start("apply", name, t.Name, func(l *jobLog) error { return run(l) })
		w.Header().Set("Location", "/api/v1/jobs/"+job.ID)
		w.WriteHeader(http.StatusAccepted)
		writeJSON(w, job)
	})))
	mux.HandleFunc("POST /api/v1/updates/run", requireAuth(o, l, auth.ScopeApply, func(w http.ResponseWriter, r *http.Request) {
		if o.StartUpdates == nil {
			http.Error(w, "no fleet", http.StatusServiceUnavailable)
			return
		}
		t, _ := TokenFrom(r.Context())
		if len(t.Stacks) > 0 {
			http.Error(w, "updates run over the whole fleet: this needs a token not limited to stacks", http.StatusForbidden)
			return
		}
		var req struct {
			Now bool `json:"now"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			http.Error(w, `send {"now": true|false}, or nothing`, http.StatusBadRequest)
			return
		}
		run, err := o.StartUpdates(r.Context(), req.Now, t.Name)
		switch {
		case errors.Is(err, ErrBusy):
			http.Error(w, err.Error(), http.StatusConflict)
			return
		case writeErr(w, err):
			return
		}
		logf("api: %s runs updates (token %s)", t.Name, t.ID)
		job := js.start("updates", "", t.Name, func(l *jobLog) error { return run(l) })
		w.Header().Set("Location", "/api/v1/jobs/"+job.ID)
		w.WriteHeader(http.StatusAccepted)
		writeJSON(w, job)
	}))
	mux.HandleFunc("POST /api/v1/stacks/{name}/rollback", requireAuth(o, l, auth.ScopeApply, forStack(auth.ScopeApply, func(w http.ResponseWriter, r *http.Request, name string) {
		if o.StartRollback == nil {
			http.Error(w, "no fleet", http.StatusServiceUnavailable)
			return
		}
		var req struct {
			Commit             string `json:"commit"`
			ConfirmDestructive bool   `json:"confirmDestructive"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil || !fullCommit.MatchString(req.Commit) {
			http.Error(w, `send {"commit": "<full commit ID from the history>"}`, http.StatusBadRequest)
			return
		}
		t, _ := TokenFrom(r.Context())
		run, err := o.StartRollback(r.Context(), name, req.Commit, req.ConfirmDestructive, t.Name)
		switch {
		case errors.Is(err, ErrBusy), errors.Is(err, ErrNotInHistory):
			http.Error(w, err.Error(), http.StatusConflict)
			return
		case writeErr(w, err):
			return
		}
		logf("api: %s rolls %s back to %s (token %s)", t.Name, name, req.Commit, t.ID)
		job := js.start("rollback", name, t.Name, func(l *jobLog) error { return run(l) })
		w.Header().Set("Location", "/api/v1/jobs/"+job.ID)
		w.WriteHeader(http.StatusAccepted)
		writeJSON(w, job)
	})))
	registerAlerts(mux, o, l)
	registerUpdates(mux, o, l)
	registerContainers(mux, o, l)
	registerVerify(mux, o, l)
	registerLogs(mux, o, l)
	registerDebug(mux, o, l)
	registerMCP(mux, o, l)
	registerMaintenance(mux, o, l)
	registerEdit(mux, o, l)
	registerSync(mux, o, l)
	registerNewStack(mux, o, l)
	registerSecrets(mux, o, l)
	registerInputs(mux, o, l)
	registerFeatures(mux, o, l)
	registerChannels(mux, o, l)
	registerMail(mux, o, l)
	registerSignOn(mux, o, l)
	registerRoutes(mux, o, l)
	registerTokens(mux, o, l)
	registerSBOM(mux, o, l)
	registerDoctor(mux, o, l)
	registerDNSRecords(mux, o, l)
	registerIngressIPv6(mux, o, l)
	registerUsers(mux, o, l)
	registerRender(mux, o, l)
	registerMatch(mux, o, l)
	registerImport(mux, o, l)
	registerKeyBackup(mux, o, l)
	registerMirror(mux, o, l)
	registerEgress(mux, o, l)
	mux.HandleFunc("GET /api/v1/jobs/{id}", requireAuth(o, l, auth.ScopeRead, func(w http.ResponseWriter, r *http.Request) {
		job, ok := js.get(r.PathValue("id"))
		t, _ := TokenFrom(r.Context())
		// A fleet-wide job (no stack) names every stack: not for a limited token.
		if !ok || !t.Allows(auth.ScopeRead, job.Stack) || (job.Stack == "" && len(t.Stacks) > 0) {
			http.Error(w, "no such job", http.StatusNotFound)
			return
		}
		writeJSON(w, job)
	}))
	mux.HandleFunc("GET /api/v1/stacks/{name}/history", requireAuth(o, l, auth.ScopeRead, forStack(auth.ScopeRead, func(w http.ResponseWriter, r *http.Request, name string) {
		if o.History == nil {
			http.Error(w, "no fleet", http.StatusServiceUnavailable)
			return
		}
		n := 20
		if v := r.URL.Query().Get("n"); v != "" {
			if i, err := strconv.Atoi(v); err == nil && i > 0 && i <= 200 {
				n = i
			}
		}
		h, err := o.History(r.Context(), name, n)
		if writeErr(w, err) {
			return
		}
		if h == nil {
			h = []HistoryEntry{}
		}
		writeJSON(w, h)
	})))
	if o.Accounts != nil {
		o.Accounts.routes(mux, l, o, o.sessionOrigins())
	}
	return secure(cors(o.AllowedOrigins, mux))
}

// fullCommit is a whole commit ID: never a ref or an option for git.
var fullCommit = regexp.MustCompile(`^[0-9a-f]{40}$`)

// stackName mirrors fleet's rule for stack names.
var stackName = regexp.MustCompile(`^[a-z0-9]([a-z0-9_-]{0,61}[a-z0-9])?$`)

// forStack passes on requests about one stack the token covers. Others get
// 404, the same as an unknown stack, so a limited token learns nothing
// about the rest of the fleet.
func forStack(scope string, next func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		t, _ := TokenFrom(r.Context())
		if !stackName.MatchString(name) || !t.Allows(scope, name) {
			http.Error(w, ErrNotFound.Error(), http.StatusNotFound)
			return
		}
		next(w, r, name)
	}
}

// writeErr answers an error without internals (paths, git output), which
// go to the server's log. It reports whether there was one.
func writeErr(w http.ResponseWriter, err error) bool {
	var unplannable *UnplannableError
	var invalid InvalidError
	var fleetErr FleetError
	switch {
	case err == nil:
		return false
	case errors.Is(err, ErrNotFound):
		http.Error(w, ErrNotFound.Error(), http.StatusNotFound)
	case errors.Is(err, ErrBusy):
		w.Header().Set("Retry-After", "10")
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
	case errors.As(err, &unplannable):
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_ = json.NewEncoder(w).Encode(struct {
			Error    string         `json:"error"`
			Problems []StackProblem `json:"problems,omitempty"`
		}{unplannable.Reason, unplannable.Problems})
	case errors.As(err, &invalid):
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
	case errors.As(err, &fleetErr):
		http.Error(w, "the fleet repository doesn't validate: "+fleetErr.Reason, http.StatusUnprocessableEntity)
	default:
		// I/O, decrypting, git: details with paths, for the server's log only.
		logf("api: %v", err)
		http.Error(w, "the stack cannot be read; see the server log", http.StatusInternalServerError)
	}
	return true
}

// CheckOrigin accepts an exact origin (scheme, host, optional port), which is
// all a browser sends. "*" and anything with a path would silently match
// nothing, or too much.
func CheckOrigin(o string) error {
	u, err := url.Parse(o)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("%q is not an exact origin such as https://ui.example.org", o)
	}
	return nil
}

// sessionOrigins may use a session: the allowed origins and the passkey origins.
func (o Options) sessionOrigins() []string {
	out := slices.Clone(o.AllowedOrigins)
	if o.Accounts != nil && o.Accounts.WebAuthn != nil {
		out = append(out, o.Accounts.WebAuthn.Config.RPOrigins...)
	}
	return out
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// Server wraps Handler with conservative timeouts.
func Server(addr string, o Options) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           Handler(o),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
}

func secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		if r.TLS != nil {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

func cors(allowed []string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && origin != "*" && slices.Contains(allowed, origin) {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Credentials", "true")
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE")
			h.Set("Access-Control-Max-Age", "600")
			h.Add("Vary", "Origin")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
