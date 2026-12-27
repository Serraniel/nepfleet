// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Serraniel/nepfleet/internal/auth"
)

// A person's role is their session's scope, read on every request.
func TestPeopleHaveRoles(t *testing.T) {
	l := newLoginHarness(t)
	saved := 0
	l.h = Handler(Options{Accounts: l.a, AllowedOrigins: []string{testOrigin}, Tokens: &auth.Store{Dir: t.TempDir()},
		Stacks: func() ([]StackInfo, error) { return []StackInfo{{Name: "web"}, {Name: "db"}}, nil },
		EditStack: func(context.Context, string, StackEdit, string, []string) (EditResult, error) {
			saved++
			return EditResult{Commit: "c1"}, nil
		}})
	session := l.setup()
	status := func() (role string, stacks []string) {
		t.Helper()
		var s struct {
			Role   string   `json:"role"`
			Stacks []string `json:"stacks"`
		}
		rec := l.do(http.MethodGet, "/api/v1/auth/status", "", session, testOrigin)
		if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
			t.Fatal(err)
		}
		return s.Role, s.Stacks
	}
	if role, _ := status(); role != auth.ScopeAdmin {
		t.Errorf("the first person: role %q, want admin", role)
	}
	edit := `{"files":{"compose.yaml":"services: {}\n"},"base":{}}`

	// The only admin can't step down, here or by being removed.
	if rec := l.do(http.MethodPut, "/api/v1/users/Ada/role", `{"role":"read"}`, session, testOrigin); rec.Code != http.StatusConflict {
		t.Errorf("the last admin stepping down: %d %s", rec.Code, rec.Body)
	}
	if rec := l.do(http.MethodPut, "/api/v1/users/Ada/role", `{"role":"admin","stacks":["web"]}`, session, testOrigin); rec.Code != http.StatusBadRequest {
		t.Errorf("an admin limited to stacks: %d %s", rec.Code, rec.Body)
	}
	if rec := l.do(http.MethodPut, "/api/v1/users/Ada/role", `{"role":"owner"}`, session, testOrigin); rec.Code != http.StatusBadRequest {
		t.Errorf("an unknown role: %d %s", rec.Code, rec.Body)
	}
	if rec := l.do(http.MethodPut, "/api/v1/users/Nobody/role", `{"role":"read"}`, session, testOrigin); rec.Code != http.StatusNotFound {
		t.Errorf("an unknown person: %d %s", rec.Code, rec.Body)
	}

	// With a second admin (through the identity provider, then promoted on
	// the server), Ada can become an editor of web only.
	bob, err := l.a.Users.EnsureExternal([]byte("bob-id"), "Bob")
	if err != nil || bob.EffectiveRole() != auth.ScopeRead {
		t.Fatalf("a new person through the identity provider: %v %v", bob, err)
	}
	if err := l.a.Users.SetRole("Bob", auth.ScopeAdmin, nil); err != nil {
		t.Fatal(err)
	}
	if rec := l.do(http.MethodPut, "/api/v1/users/Ada/role", `{"role":"edit","stacks":["web"]}`, session, testOrigin); rec.Code != http.StatusNoContent {
		t.Fatalf("Ada to edit on web: %d %s", rec.Code, rec.Body)
	}
	if role, stacks := status(); role != auth.ScopeEdit || len(stacks) != 1 || stacks[0] != "web" {
		t.Errorf("after the change: %q %v", role, stacks)
	}
	if rec := l.do(http.MethodPut, "/api/v1/stacks/web/files", edit, session, testOrigin); rec.Code != http.StatusOK {
		t.Errorf("an editor of web edits web: %d %s", rec.Code, rec.Body)
	}
	// Stacks outside a limit don't exist for it, as for tokens.
	if rec := l.do(http.MethodPut, "/api/v1/stacks/db/files", edit, session, testOrigin); rec.Code != http.StatusNotFound {
		t.Errorf("an editor of web edits db: %d %s", rec.Code, rec.Body)
	}
	if rec := l.do(http.MethodGet, "/api/v1/users", "", session, testOrigin); rec.Code != http.StatusForbidden {
		t.Errorf("an editor lists people: %d", rec.Code)
	}
	var stacks []StackInfo
	if err := json.Unmarshal(l.do(http.MethodGet, "/api/v1/stacks", "", session, testOrigin).Body.Bytes(), &stacks); err != nil || len(stacks) != 1 {
		t.Errorf("an editor of web sees %v (%v)", stacks, err)
	}

	// Read only: looking, no editing.
	if err := l.a.Users.SetRole("Ada", auth.ScopeRead, nil); err != nil {
		t.Fatal(err)
	}
	if rec := l.do(http.MethodPut, "/api/v1/stacks/web/files", edit, session, testOrigin); rec.Code != http.StatusForbidden && rec.Code != http.StatusNotFound {
		t.Errorf("a reader edits: %d %s", rec.Code, rec.Body)
	}
	if rec := l.do(http.MethodGet, "/api/v1/stacks", "", session, testOrigin); rec.Code != http.StatusOK {
		t.Errorf("a reader looks: %d %s", rec.Code, rec.Body)
	}
	if rec := l.do(http.MethodPost, "/api/v1/tokens", `{"name":"ci","scope":"read","days":1}`, session, testOrigin); rec.Code != http.StatusForbidden {
		t.Errorf("a reader makes a token: %d %s", rec.Code, rec.Body)
	}
	if saved != 1 {
		t.Errorf("saved %d edits, want 1", saved)
	}
	// People stored before roles keep what they had: everything.
	if (&auth.User{}).EffectiveRole() != auth.ScopeAdmin {
		t.Error("a user without a stored role must stay admin")
	}
}
