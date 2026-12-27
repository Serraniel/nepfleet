// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Serraniel/nepfleet/internal/fleet"
)

func TestDecideUpdate(t *testing.T) {
	rebuilt := []imageUpdate{{Image: "a", Current: "1", Rebuilt: true}}
	newer := []imageUpdate{{Image: "a", Current: "1", Next: "2"}}
	both := append(append([]imageUpdate{}, rebuilt...), newer...)
	beyond := []imageUpdate{{Image: "a", Current: "1", Beyond: "9"}}
	for _, tc := range []struct {
		name    string
		mode    string
		updates []imageUpdate
		window  bool
		dirty   bool
		want    updateAction
	}{
		{"off", "off", both, true, false, updateNothing},
		{"current", "auto", nil, true, false, updateNothing},
		{"beyond the track is information only", "auto", beyond, true, false, updateNothing},
		{"notify never applies", "notify", rebuilt, true, false, updateNotify},
		{"a rebuilt tag applies", "auto", rebuilt, true, false, updateApply},
		{"a new tag needs a template update", "auto", newer, true, false, updateNotify},
		{"both: the rebuild applies", "auto", both, true, false, updateApply},
		{"outside the window", "auto", rebuilt, false, false, updateWait},
		{"uncommitted changes", "auto", rebuilt, true, true, updateWait},
	} {
		if got := decideUpdate(tc.mode, tc.updates, tc.window, tc.dirty); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A build that was rolled back waits; a newer build of the same tag doesn't.
func TestRejectedBuilds(t *testing.T) {
	dir := t.TempDir()
	bad := []imageUpdate{{Image: "alpine", Current: "3.23", Rebuilt: true, Digest: "sha256:b"}, {Image: "x", Current: "1", Next: "2"}}
	builds := rebuiltBuilds(bad)
	if builds != "alpine:3.23@sha256:b" {
		t.Fatalf("builds = %q", builds)
	}
	if rejectedBefore(dir, "s", builds) {
		t.Fatal("rejected before anything was recorded")
	}
	if _, err := notifiedOnce(dir, "s (rejected)", builds); err != nil {
		t.Fatal(err)
	}
	if !rejectedBefore(dir, "s", builds) {
		t.Error("the rolled back build is tried again")
	}
	newer := rebuiltBuilds([]imageUpdate{{Image: "alpine", Current: "3.23", Rebuilt: true, Digest: "sha256:c"}})
	if rejectedBefore(dir, "s", newer) || rejectedBefore(dir, "other", builds) {
		t.Error("a newer build, or another stack, waits too")
	}
	if rejectedBefore(dir, "s", "") {
		t.Error("nothing rebuilt counts as rejected")
	}
}

func TestNotifiedOnce(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		stack, summary string
		want           bool
	}{
		{"a", "x", true}, {"a", "x", false}, {"b", "x", true}, {"a", "y", true}, {"a", "y", false},
		// Waiting is said once too, apart from available (update.waiting).
		{"a (waiting)", "y", true}, {"a (waiting)", "y", false}, {"a", "y", false},
	} {
		got, err := notifiedOnce(dir, tc.stack, tc.summary)
		if err != nil || got != tc.want {
			t.Errorf("%+v: %v %v", tc, got, err)
		}
	}
	path := filepath.Join(dir, "updates", "notified.json")
	if left, _ := filepath.Glob(filepath.Join(dir, "updates", ".notified-*")); len(left) > 0 {
		t.Errorf("temporary files left: %v", left)
	}

	// A file that doesn't decode starts afresh.
	if err := os.WriteFile(path, []byte(`{"a": "y"`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := notifiedOnce(dir, "a", "y"); err != nil || !got {
		t.Errorf("corrupt file: %v %v", got, err)
	}
	// One that can't be read counts as said, not as new each round.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := notifiedOnce(dir, "c", "z"); err == nil || got {
		t.Errorf("unreadable file: %v %v", got, err)
	}
}

func TestUpdateSummary(t *testing.T) {
	got := updateSummary([]imageUpdate{{Image: "b", Current: "1", Next: "2"}, {Image: "a", Current: "3", Rebuilt: true}, {Image: "c"}})
	if got != "a:3 was rebuilt, b 1 → 2" {
		t.Error(got)
	}
}

func TestUpdateWindow(t *testing.T) {
	e := &env{fleet: &fleet.Fleet{}}
	now := time.Date(2026, 11, 7, 3, 30, 0, 0, time.UTC)
	if ok, err := e.inUpdateWindow(now); !ok || err != nil {
		t.Errorf("no window means any time: %v %v", ok, err)
	}
	e.fleet.Spec.Updates.Window = &fleet.QuietHours{From: "02:00", To: "05:00", Timezone: "UTC"}
	if ok, err := e.inUpdateWindow(now); !ok || err != nil {
		t.Errorf("inside: %v %v", ok, err)
	}
	if ok, err := e.inUpdateWindow(now.Add(6 * time.Hour)); ok || err != nil {
		t.Errorf("outside: %v %v", ok, err)
	}
}
