// SPDX-License-Identifier: AGPL-3.0-or-later

package auth

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTokens(t *testing.T) {
	now := time.Date(2026, 11, 7, 8, 0, 0, 0, time.UTC)
	s := &Store{Dir: t.TempDir(), Now: func() time.Time { return now }}
	secret, tok, err := s.Create("ci", ScopeApply, []string{"web"}, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(secret, Prefix) || len(secret) < 40 {
		t.Errorf("secret = %q", secret)
	}
	got, err := s.Check(secret)
	if err != nil || got.ID != tok.ID {
		t.Fatalf("check: %+v %v", got, err)
	}
	if !got.Allows(ScopeRead, "web") || !got.Allows(ScopeApply, "web") || got.Allows(ScopeAdmin, "") || got.Allows(ScopeRead, "db") {
		t.Errorf("scopes: %+v", got)
	}
	for _, bad := range []string{"", "nft_", secret + "x", strings.TrimPrefix(secret, Prefix), strings.Repeat("a", 200)} {
		if _, err := s.Check(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	// The secret is not stored, and the files are owner-only.
	for _, f := range []string{"tokens.json", "token.key"} {
		raw, err := os.ReadFile(filepath.Join(s.Dir, f))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), secret) {
			t.Errorf("%s holds the secret", f)
		}
		if fi, _ := os.Stat(filepath.Join(s.Dir, f)); fi.Mode().Perm() != 0o600 {
			t.Errorf("%s is %v", f, fi.Mode().Perm())
		}
	}
	now = now.Add(25 * time.Hour)
	if _, err := s.Check(secret); err == nil {
		t.Error("an expired token must fail")
	}
	if err := s.Revoke(tok.ID); err != nil {
		t.Fatal(err)
	}
	if all, _ := s.List(); len(all) != 0 {
		t.Errorf("after revoke: %v", all)
	}
	if _, _, err := s.Create("x", "root", nil, time.Hour); err == nil {
		t.Error("an unknown scope must fail")
	}
	if _, _, err := s.Create("x", ScopeRead, nil, 0); err == nil {
		t.Error("a token without expiry must fail")
	}
}

func TestTokenKeyAndAdmin(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	if _, _, err := s.Create("x", ScopeAdmin, []string{"web"}, time.Hour); err == nil {
		t.Error("an admin token limited to stacks must be refused")
	}
	secret, _, err := s.Create("x", ScopeRead, nil, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir, "token.key"), []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Create("y", ScopeRead, nil, time.Hour); err == nil {
		t.Error("a damaged key must not be replaced")
	}
	if b, _ := os.ReadFile(filepath.Join(s.Dir, "token.key")); string(b) != "short" {
		t.Error("the damaged key was overwritten")
	}
	if _, err := s.Check(secret); err == nil {
		t.Error("check with a damaged key must fail")
	}
}

func TestNotifyScope(t *testing.T) {
	notify, read, apply, admin := Token{Scope: ScopeNotify}, Token{Scope: ScopeRead}, Token{Scope: ScopeApply}, Token{Scope: ScopeAdmin}
	for _, c := range []struct {
		t     Token
		scope string
		want  bool
	}{
		{notify, ScopeNotify, true}, {admin, ScopeNotify, true},
		{read, ScopeNotify, false}, {apply, ScopeNotify, false},
		{notify, ScopeRead, false}, {notify, ScopeApply, false}, {notify, ScopeAdmin, false},
		{Token{Scope: "bogus"}, ScopeRead, false},
	} {
		if got := c.t.Allows(c.scope, ""); got != c.want {
			t.Errorf("%s token for %s: %v", c.t.Scope, c.scope, got)
		}
	}
	s := &Store{Dir: t.TempDir()}
	if _, _, err := s.Create("dozzle", ScopeNotify, []string{"web"}, time.Hour); err == nil {
		t.Error("a notify token limited to stacks must be refused")
	}
	if _, _, err := s.Create("dozzle", ScopeNotify, nil, time.Hour); err != nil {
		t.Error(err)
	}
}

func TestMetricsScope(t *testing.T) {
	metrics, notify, read, admin := Token{Scope: ScopeMetrics}, Token{Scope: ScopeNotify}, Token{Scope: ScopeRead}, Token{Scope: ScopeAdmin}
	limited := Token{Scope: ScopeRead, Stacks: []string{"web"}}
	for _, c := range []struct {
		t            Token
		scope, stack string
		want         bool
	}{
		{metrics, ScopeMetrics, "", true}, {metrics, ScopeMetrics, "db", true},
		{read, ScopeMetrics, "db", true}, {admin, ScopeMetrics, "", true},
		{limited, ScopeMetrics, "", true}, {limited, ScopeMetrics, "web", true}, {limited, ScopeMetrics, "db", false},
		{notify, ScopeMetrics, "", false}, {Token{Scope: "bogus"}, ScopeMetrics, "", false},
		// It reads nothing but metrics.
		{metrics, ScopeRead, "", false}, {metrics, ScopeRead, "web", false}, {metrics, ScopeNotify, "", false},
		{metrics, ScopeApply, "", false}, {metrics, ScopeAdmin, "", false},
	} {
		if got := c.t.Allows(c.scope, c.stack); got != c.want {
			t.Errorf("%s token %v for %s on %q: %v", c.t.Scope, c.t.Stacks, c.scope, c.stack, got)
		}
	}
	s := &Store{Dir: t.TempDir()}
	if _, _, err := s.Create("prometheus", ScopeMetrics, []string{"web"}, time.Hour); err == nil {
		t.Error("a metrics token limited to stacks must be refused")
	}
	if _, _, err := s.Create("prometheus", ScopeMetrics, nil, time.Hour); err != nil {
		t.Error(err)
	}
}
