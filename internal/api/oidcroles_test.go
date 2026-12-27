// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Serraniel/nepfleet/internal/auth"
)

func TestOIDCRoleMappings(t *testing.T) {
	o := &OIDC{Issuer: "https://id.example.test", ClientID: "c", ClientSecret: "s",
		RedirectURL: "https://api.example.test" + oidcCallback, Allow: []string{"group:fleet"}}
	for _, bad := range []string{"group:ops", "group:ops=owner", "=apply", "group:=apply", "group:ops=admin=x"} {
		o.Roles = []string{bad}
		if err := o.CheckOIDC(); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	o.Roles = []string{"group:ops=apply", "group:admins=admin", "ada@example.test=edit", "sub:x1=read"}
	if err := o.CheckOIDC(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		c    oidcClaims
		want string
	}{
		{oidcClaims{Groups: []string{"ops"}}, "apply"},
		{oidcClaims{Groups: []string{"ops", "admins"}}, "admin"}, // the highest wins
		{oidcClaims{Email: "Ada@example.test", EmailVerified: true, Groups: []string{"ops"}}, "edit"},
		{oidcClaims{Email: "ada@example.test"}, ""}, // unverified
		{oidcClaims{Subject: "x1"}, "read"},
		{oidcClaims{Groups: []string{"fleet"}}, ""},
	} {
		got, ok := o.roleFor(tc.c)
		if got != tc.want || ok != (tc.want != "") {
			t.Errorf("%+v: %q %v, want %q", tc.c, got, ok, tc.want)
		}
	}
	if !o.wantsGroups() {
		t.Error("group mappings need the groups scope")
	}
	if (&OIDC{Allow: []string{"a@example.test"}, Roles: []string{"sub:x=edit"}}).wantsGroups() {
		t.Error("no group anywhere: no groups scope")
	}
}

// The provider's groups set the role at every sign-in.
func TestOIDCSignInTakesTheRole(t *testing.T) {
	h := newOIDCHarness(t, "group:fleet")
	h.a.OIDC.Roles = []string{"group:ops=apply", "group:admins=admin"}
	signIn := func(groups ...string) *http.Cookie {
		t.Helper()
		h.p.claims = map[string]any{"sub": "bob", "preferred_username": "bob", "groups": append([]string{"fleet"}, groups...)}
		loc, state := h.begin(oidcUI)
		rec := h.finish(loc, state)
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("sign-in: %d %s", rec.Code, rec.Body)
		}
		return sessionCookie(t, rec)
	}
	role := func(c *http.Cookie) string {
		t.Helper()
		body := h.get("/api/v1/auth/status", c).Body.String()
		_, rest, _ := strings.Cut(body, `"role":"`)
		r, _, _ := strings.Cut(rest, `"`)
		return r
	}
	// Someone else runs the server, so Bob isn't the first person.
	ada, _ := auth.NewUser("Ada")
	ada.Role = auth.ScopeAdmin
	if err := h.a.Users.Add(ada, false); err != nil {
		t.Fatal(err)
	}
	if got := role(signIn()); got != auth.ScopeRead {
		t.Errorf("no mapping fits: %q, want read", got)
	}
	if got := role(signIn("ops")); got != auth.ScopeApply {
		t.Errorf("in ops: %q", got)
	}
	session := signIn("ops", "admins")
	if got := role(session); got != auth.ScopeAdmin {
		t.Errorf("in ops and admins: %q", got)
	}
	// Out of admins at the provider: from the next sign-in, apply again; a
	// session from before follows at once, as roles are read per request.
	signIn("ops")
	if got := role(session); got != auth.ScopeApply {
		t.Errorf("an older session after leaving admins: %q", got)
	}
	// An admin set on the server for someone no mapping fits stays.
	if err := h.a.Users.SetRole("bob", auth.ScopeEdit, []string{"web"}); err != nil {
		t.Fatal(err)
	}
	signIn()
	if users, _ := h.a.Users.List(); users[1].Role != auth.ScopeEdit || len(users[1].Stacks) != 1 {
		t.Errorf("a role from the server without a mapping: %+v", users[1])
	}
}
