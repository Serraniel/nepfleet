// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Serraniel/nepfleet/internal/auth"
)

// A token limited to some stacks doesn't learn the names of others from a reference.
func TestStackUsesFollowTheToken(t *testing.T) {
	tokens := &auth.Store{Dir: t.TempDir()}
	limited, _, err := tokens.Create("limited", auth.ScopeRead, []string{"web", "db"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	h := Handler(Options{Tokens: tokens, Stacks: func() ([]StackInfo, error) {
		return []StackInfo{{Name: "web", Uses: []StackRef{
			{Key: "DB_URL", From: "db", Value: "URL"},
			{Key: "SECRET_THING", From: "hidden", Secret: "KEY"},
		}}, {Name: "hidden"}, {Name: "db"}}, nil
	}})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/stacks", nil)
	req.Header.Set("Authorization", "Bearer "+limited)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var got []StackInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(rec.Code, err)
	}
	if len(got) != 2 || len(got[0].Uses) != 1 || got[0].Uses[0].From != "db" {
		t.Errorf("%+v", got)
	}
}

// One stack, with its problems; another the token doesn't cover isn't there.
func TestOneStack(t *testing.T) {
	tokens := &auth.Store{Dir: t.TempDir()}
	limited, _, err := tokens.Create("limited", auth.ScopeRead, []string{"sure"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	problem := StackProblem{Kind: ProblemMissingInput, Message: "m", Inputs: []ProblemInput{{Name: "ADMIN_EMAIL", Title: "Admin e-mail"}}}
	h := Handler(Options{Tokens: tokens, Stacks: func() ([]StackInfo, error) {
		return []StackInfo{
			{Name: "sure", Problems: []StackProblem{problem}, Uses: []StackRef{{Key: "K", From: "hidden", Value: "V"}}},
			{Name: "hidden"},
		}, nil
	}})
	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+limited)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := get("/api/v1/stacks/sure")
	var got StackInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(rec.Code, err)
	}
	if got.Name != "sure" || len(got.Problems) != 1 || got.Problems[0].Inputs[0].Name != "ADMIN_EMAIL" || len(got.Uses) != 0 {
		t.Errorf("%+v", got)
	}
	for _, p := range []string{"/api/v1/stacks/hidden", "/api/v1/stacks/nothing"} {
		if code := get(p).Code; code != http.StatusNotFound {
			t.Errorf("%s: %d", p, code)
		}
	}
}

// A plan that fails for a reason the owner fixes says it, with the problems;
// an internal error stays in the log.
func TestPlanErrors(t *testing.T) {
	tokens := &auth.Store{Dir: t.TempDir()}
	tok, _, err := tokens.Create("ui", auth.ScopeRead, nil, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	problem := StackProblem{Kind: ProblemMissingInput, Message: "m", Inputs: []ProblemInput{{Name: "ADMIN_EMAIL", Title: "Admin e-mail"}}}
	var planErr error
	h := Handler(Options{Tokens: tokens, Plan: func(context.Context, string, bool) (any, error) { return nil, planErr }})
	plan := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/stacks/sure/plan", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	planErr = &UnplannableError{Reason: "sure: ADMIN_EMAIL is required", Problems: []StackProblem{problem}}
	rec := plan()
	var body struct {
		Error    string         `json:"error"`
		Problems []StackProblem `json:"problems"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("%d %v: %s", rec.Code, err, rec.Body)
	}
	if body.Error != "sure: ADMIN_EMAIL is required" || len(body.Problems) != 1 || body.Problems[0].Inputs[0].Name != "ADMIN_EMAIL" {
		t.Errorf("%+v", body)
	}

	planErr = InvalidError{Reason: "bad value"}
	if rec := plan(); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "bad value") {
		t.Errorf("invalid: %d %s", rec.Code, rec.Body)
	}

	planErr = errors.New("open /srv/fleet/stacks/sure/values.secret.yaml: permission denied")
	if rec := plan(); rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "/srv") {
		t.Errorf("internal: %d %s", rec.Code, rec.Body)
	}
}

// Listing stacks: a stack.yaml with a mistake is said, as 422; a fleet that
// can't be read is a generic 500. The same for one stack and for metrics.
func TestStacksErrors(t *testing.T) {
	tokens := &auth.Store{Dir: t.TempDir()}
	tok, _, err := tokens.Create("ui", auth.ScopeRead, nil, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	var stacksErr error
	h := Handler(Options{Tokens: tokens, Stacks: func() ([]StackInfo, error) { return nil, stacksErr }})
	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	for _, path := range []string{"/api/v1/stacks", "/api/v1/stacks/sure", "/metrics"} {
		stacksErr = FleetError{Reason: "stacks/sure/stack.yaml: spec.target is required"}
		if rec := get(path); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "spec.target is required") {
			t.Errorf("%s, invalid: %d %s", path, rec.Code, rec.Body)
		}
		stacksErr = errors.New("open /srv/fleet/stacks: permission denied")
		if rec := get(path); rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "/srv") {
			t.Errorf("%s, internal: %d %s", path, rec.Code, rec.Body)
		}
	}
}
