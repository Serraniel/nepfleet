// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"net/http"
	"time"

	"github.com/Serraniel/nepfleet/internal/auth"
)

// StackVerify is how what Docker runs of a stack compares with the fleet
// repository, as nepfleet verify reports it.
type StackVerify struct {
	Stack     string    `json:"stack"`
	CheckedAt time.Time `json:"checkedAt"`
	// Commit is the repository's, Dirty that it has uncommitted changes,
	// which were compared too.
	Commit string `json:"commit,omitempty"`
	Dirty  bool   `json:"dirty,omitempty"`
	// Clean: it runs as the repository says. False with Unchecked too.
	Clean    bool            `json:"clean"`
	Findings []VerifyFinding `json:"findings"`
	// Unchecked says which of Caddy, Homepage and Uptime Kuma couldn't be
	// asked whether they acted on the stack's labels, and why.
	Unchecked []string `json:"unchecked,omitempty"`
}

// VerifyFinding is one difference. Detail names what differs, never a value.
type VerifyFinding struct {
	Service string `json:"service,omitempty"`
	Kind    string `json:"kind"`
	Detail  string `json:"detail"`
}

// VerifyFunc compares a stack (Options.Verify). Errors: ErrNotFound, ErrBusy,
// UnplannableError.
type VerifyFunc func(ctx context.Context, stack string) (*StackVerify, error)

func registerVerify(mux *http.ServeMux, o Options, l *limiter) {
	mux.HandleFunc("GET /api/v1/stacks/{name}/verify", requireAuth(o, l, auth.ScopeRead, forStack(auth.ScopeRead, func(w http.ResponseWriter, r *http.Request, name string) {
		if o.Verify == nil {
			http.Error(w, "no fleet", http.StatusServiceUnavailable)
			return
		}
		v, err := o.Verify(r.Context(), name)
		if writeErr(w, err) {
			return
		}
		writeJSON(w, v)
	})))
}
