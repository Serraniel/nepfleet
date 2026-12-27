// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"encoding/base64"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/Serraniel/nepfleet/internal/auth"
)

func TestUserPasskeys(t *testing.T) {
	state := t.TempDir()
	store := &auth.UserStore{Dir: filepath.Join(state, "api")}
	ada, _ := auth.NewUser("Ada")
	if err := store.Add(ada, false); err != nil {
		t.Fatal(err)
	}
	one, two := []byte("passkey-number-one"), []byte("other-passkey-two")
	for _, id := range [][]byte{one, two} {
		if err := store.AddCredential(ada.ID, webauthn.Credential{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.LockCredential(ada.ID, one); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if err := cmdUser([]string{"passkeys", "Ada", "--state", state}, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), auth.CredentialName(one)) || !strings.Contains(out.String(), "LOCKED") || strings.Count(out.String(), "\n") != 2 {
		t.Errorf("list:\n%s", out.String())
	}
	out.Reset()
	if err := cmdUser([]string{"remove-passkey", "Ada", base64.RawURLEncoding.EncodeToString(one), "--state", state}, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	u, _ := store.ByID(ada.ID)
	if len(u.Credentials) != 1 || len(u.Locked) != 0 {
		t.Errorf("after removing: %+v", u)
	}
	if err := cmdUser([]string{"passkeys", "Bob", "--state", state}, &out, &errOut); err == nil {
		t.Error("an unknown user")
	}
}

func TestUserRoles(t *testing.T) {
	state := t.TempDir()
	store := &auth.UserStore{Dir: filepath.Join(state, "api")}
	// Ada was stored before roles: admin. Bob came through the identity
	// provider later: read.
	ada, _ := auth.NewUser("Ada")
	if err := store.Add(ada, false); err != nil {
		t.Fatal(err)
	}
	if _, err := store.EnsureExternal([]byte("bob"), "Bob"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := cmdUser([]string{"list", "--state", state}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Ada                      admin") || !strings.Contains(out.String(), "Bob                      read") {
		t.Errorf("list:\n%s", out.String())
	}
	if err := cmdUser([]string{"role", "Ada", "read", "--state", state}, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "last admin") {
		t.Errorf("the last admin to read: %v", err)
	}
	if err := cmdUser([]string{"role", "Bob", "admin", "--stack", "web", "--state", state}, io.Discard, io.Discard); err == nil {
		t.Error("an admin limited to stacks")
	}
	if err := cmdUser([]string{"role", "Bob", "apply", "--stack", "web, db", "--state", state}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	all, _ := store.List()
	if bob := all[1]; bob.Role != auth.ScopeApply || strings.Join(bob.Stacks, ",") != "web,db" {
		t.Errorf("Bob: %q %v", bob.Role, bob.Stacks)
	}
	if err := cmdUser([]string{"role", "Bob", "admin", "--state", state}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	// With Bob an admin too, Ada may step down.
	if err := cmdUser([]string{"role", "Ada", "edit", "--state", state}, io.Discard, io.Discard); err != nil {
		t.Errorf("Ada to edit with another admin: %v", err)
	}
	if err := cmdUser([]string{"role", "Bob", "owner", "--state", state}, io.Discard, io.Discard); err == nil {
		t.Error("an unknown role")
	}
	// Bob is the only admin now: removing him would leave Ada, who can't
	// manage people.
	if err := cmdUser([]string{"remove", "Bob", "--state", state}, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "last admin") {
		t.Errorf("removing the last admin: %v", err)
	}
	if err := cmdUser([]string{"remove", "Ada", "--state", state}, io.Discard, io.Discard); err != nil {
		t.Errorf("removing a non-admin: %v", err)
	}
	// The very last person may go: setup opens again.
	if err := cmdUser([]string{"remove", "Bob", "--state", state}, io.Discard, io.Discard); err != nil {
		t.Errorf("removing the last person: %v", err)
	}
}

// Changes at once can't leave the server without an admin: the check is
// under the store's lock.
func TestLastAdminUnderConcurrency(t *testing.T) {
	for range 20 {
		store := &auth.UserStore{Dir: t.TempDir()}
		for _, n := range []string{"Ada", "Bob"} {
			u, _ := auth.NewUser(n)
			u.Role = auth.ScopeAdmin
			if err := store.Add(u, false); err != nil {
				t.Fatal(err)
			}
		}
		var wg sync.WaitGroup
		wg.Go(func() { _ = store.SetRole("Ada", auth.ScopeRead, nil) })
		wg.Go(func() { _ = store.Remove("Bob") })
		wg.Wait()
		all, _ := store.List()
		if !slices.ContainsFunc(all, func(u auth.User) bool { return u.EffectiveRole() == auth.ScopeAdmin }) {
			t.Fatalf("no admin left: %+v", all)
		}
	}
}

// The first person through an identity provider runs the server.
func TestFirstExternalUserIsAdmin(t *testing.T) {
	store := &auth.UserStore{Dir: t.TempDir()}
	u, err := store.EnsureExternal([]byte("one"), "One")
	if err != nil || u.Role != auth.ScopeAdmin {
		t.Fatalf("first: %+v %v", u, err)
	}
	u, err = store.EnsureExternal([]byte("two"), "Two")
	if err != nil || u.Role != auth.ScopeRead {
		t.Fatalf("second: %+v %v", u, err)
	}
	// Coming back keeps the role they were given.
	if err := store.SetRole("Two", auth.ScopeEdit, nil); err != nil {
		t.Fatal(err)
	}
	if u, _ := store.EnsureExternal([]byte("two"), "Two"); u.Role != auth.ScopeEdit {
		t.Errorf("returning: %q", u.Role)
	}
}
