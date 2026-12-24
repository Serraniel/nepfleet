// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Serraniel/nepfleet/internal/auth"
)

func TestVerifyEndpoint(t *testing.T) {
	store := &auth.Store{Dir: t.TempDir()}
	read, _, _ := store.Create("read", auth.ScopeRead, nil, time.Hour)
	db, _, _ := store.Create("db", auth.ScopeRead, []string{"db"}, time.Hour)
	h := Handler(Options{Tokens: store, Verify: func(_ context.Context, stack string) (*StackVerify, error) {
		switch stack {
		case "busy":
			return nil, ErrBusy
		case "broken":
			return nil, &UnplannableError{Reason: "the input DOMAIN isn't set"}
		case "web":
			return &StackVerify{Stack: stack, Findings: []VerifyFinding{{Service: "web", Kind: "health", Detail: "is stopped"}}}, nil
		}
		return nil, ErrNotFound
	}})
	for _, tc := range []struct {
		token, stack string
		code         int
		body         string
	}{
		{read, "web", http.StatusOK, `"clean":false,"findings":[{"service":"web","kind":"health","detail":"is stopped"}]`},
		{read, "busy", http.StatusServiceUnavailable, "another"},
		{read, "broken", http.StatusUnprocessableEntity, "the input DOMAIN isn't set"},
		{read, "gone", http.StatusNotFound, ""},
		{db, "web", http.StatusNotFound, ""}, // a token for another stack
		{"", "web", http.StatusUnauthorized, ""},
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/stacks/"+tc.stack+"/verify", nil)
		if tc.token != "" {
			req.Header.Set("Authorization", "Bearer "+tc.token)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.body) {
			t.Errorf("%s: %d %s, want %d with %q", tc.stack, rec.Code, rec.Body, tc.code, tc.body)
		}
	}
}
