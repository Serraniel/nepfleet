// SPDX-License-Identifier: AGPL-3.0-or-later

package signon_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/Serraniel/nepfleet/internal/signon"
)

// TestPocketIDReal runs the client against a real Pocket ID, 2 or 3:
// NEPFLEET_TEST_POCKETID_URL and NEPFLEET_TEST_POCKETID_KEY (its
// STATIC_API_KEY). It creates, updates and removes a client "nf-test".
func TestPocketIDReal(t *testing.T) {
	u, k := os.Getenv("NEPFLEET_TEST_POCKETID_URL"), os.Getenv("NEPFLEET_TEST_POCKETID_KEY")
	if u == "" || k == "" {
		t.Skip("no NEPFLEET_TEST_POCKETID_URL / _KEY")
	}
	ctx := context.Background()
	p := &signon.PocketID{URL: u, APIKey: k}
	c := client("one.example.test")
	c.ID, c.Name = "nf-test", "nf-test"
	_, _ = p.Remove(ctx, c)

	ch, err := p.Plan(ctx, c)
	if err != nil || !ch.Create {
		t.Fatalf("plan: %+v %v", ch, err)
	}
	if err := p.Ensure(ctx, c); err != nil {
		t.Fatalf("create: %v", err)
	}
	if ch, err := p.Plan(ctx, c); err != nil || !ch.Empty() {
		t.Fatalf("after create: %+v %v", ch, err)
	}
	c = client("two.example.test")
	c.ID, c.Name = "nf-test", "nf-test"
	if ch, err := p.Plan(ctx, c); err != nil || !ch.Update || ch.Secret {
		t.Fatalf("plan for new callbacks: %+v %v", ch, err)
	}
	if err := p.Ensure(ctx, c); err != nil {
		t.Fatalf("update: %v", err)
	}
	if ch, err := p.Plan(ctx, c); err != nil || !ch.Empty() {
		t.Fatalf("after update: %+v %v", ch, err)
	}
	// An error comes back readable.
	bad := c
	bad.Callbacks = []string{"not a url"}
	if err := p.Ensure(ctx, bad); err == nil {
		t.Error("an invalid callback was taken")
	} else if strings.Contains(err.Error(), "{") {
		t.Errorf("raw error body: %v", err)
	} else {
		t.Logf("refused as expected: %v", err)
	}
	if removed, err := p.Remove(ctx, c); err != nil || !removed {
		t.Fatalf("remove: %v %v", removed, err)
	}
	if ch, err := p.Plan(ctx, c); err != nil || !ch.Create {
		t.Fatalf("after remove: %+v %v", ch, err)
	}
}
