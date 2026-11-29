// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/Serraniel/nepfleet/internal/notify"
	"github.com/Serraniel/nepfleet/internal/remote"
)

func names(evs []notify.Event) []string {
	var out []string
	for _, e := range evs {
		out = append(out, e.Name+" "+e.Subject)
	}
	return out
}

func TestHostWatcherPeers(t *testing.T) {
	w := newHostWatcher("b")
	now := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return now.Add(time.Duration(m) * time.Minute) }
	// c misses checks; a is down too, so b is the first host up and reports.
	for m := range 2 {
		if got := w.peers(map[string]bool{"a": false, "c": false}, at(m)); len(got) != 0 {
			t.Fatalf("minute %d: %v", m, names(got))
		}
	}
	got := w.peers(map[string]bool{"a": false, "c": false}, at(2))
	if strings.Join(names(got), ",") != "host.unreachable a,host.unreachable c" {
		t.Fatalf("unreachable: %v", names(got))
	}
	if got[0].Severity != notify.Error || got[0].Title != "a is unreachable" || !strings.Contains(got[0].Message, "seen from b") {
		t.Errorf("event: %+v", got[0])
	}
	// One per outage, however long.
	for m := 3; m < 120; m++ {
		if got := w.peers(map[string]bool{"a": false, "c": false}, at(m)); len(got) != 0 {
			t.Fatalf("minute %d: %v", m, names(got))
		}
	}
	got = w.peers(map[string]bool{"a": true, "c": false}, at(120))
	if strings.Join(names(got), ",") != "host.reachable a" || got[0].Severity != notify.Info {
		t.Fatalf("reachable: %+v", got)
	}
	// Once per outage.
	if got := w.peers(map[string]bool{"a": true, "c": false}, at(121)); len(got) != 0 {
		t.Errorf("reachable twice: %v", names(got))
	}
	// c's open outage still ends here, though a reports new ones now.
	if got := w.peers(map[string]bool{"a": true, "c": true}, at(122)); strings.Join(names(got), ",") != "host.reachable c" {
		t.Errorf("c back: %v", names(got))
	}
}

func TestHostWatcherObserver(t *testing.T) {
	w := newHostWatcher("b")
	now := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	// a is up and comes first: it reports c, b doesn't.
	for m := range 5 {
		if got := w.peers(map[string]bool{"a": true, "c": false}, now.Add(time.Duration(m)*time.Minute)); len(got) != 0 {
			t.Fatalf("minute %d: %v", m, names(got))
		}
	}
	// a goes down: b takes over. c has missed enough checks already, so it
	// goes out now; a's own outage needs its checks first.
	got := w.peers(map[string]bool{"a": false, "c": false}, now.Add(5*time.Minute))
	if strings.Join(names(got), ",") != "host.unreachable c" {
		t.Fatalf("takeover: %v", names(got))
	}
	// A host coming back that was never reported sends nothing.
	if got := w.peers(map[string]bool{"a": true, "c": true}, now.Add(6*time.Minute)); strings.Join(names(got), ",") != "host.reachable c" {
		t.Errorf("back: %v", names(got))
	}
}

func TestHostWatcherFlapping(t *testing.T) {
	w := newHostWatcher("a")
	now := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	m := 0
	step := func(ok bool) []notify.Event {
		m++
		return w.peers(map[string]bool{"b": ok}, now.Add(time.Duration(m)*time.Minute))
	}
	// Short misses are no outage.
	step(false)
	step(false)
	if got := step(true); len(got) != 0 {
		t.Fatalf("two misses: %v", names(got))
	}
	step(false)
	step(false)
	if got := step(false); len(got) != 1 {
		t.Fatalf("outage: %v", names(got))
	}
	if got := step(true); len(got) != 1 {
		t.Fatalf("back: %v", names(got))
	}
	// Down again within the quiet period: held back, and its end too.
	step(false)
	step(false)
	if got := step(false); len(got) != 0 {
		t.Fatalf("flap: %v", names(got))
	}
	if got := step(true); len(got) != 0 {
		t.Fatalf("end of a held-back outage: %v", names(got))
	}
	// Still down when the quiet period is over: reported then.
	for m < 40 {
		if got := step(false); len(got) != 0 {
			if m < 36 || names(got)[0] != "host.unreachable b" {
				t.Fatalf("minute %d: %v", m, names(got))
			}
			return
		}
	}
	t.Fatal("a long outage after flapping was never reported")
}

func TestHostWatcherSwarm(t *testing.T) {
	w := newHostWatcher("m1")
	now := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	nodes := func(status, avail string) []swarmNode {
		return []swarmNode{
			{Hostname: "m1", Status: "Ready", Availability: "Active", ManagerStatus: "Leader", Self: true},
			{Hostname: "w1", Status: status, Availability: avail},
		}
	}
	// A manager that isn't the leader reports nothing.
	follower := newHostWatcher("m2")
	ns := nodes("Down", "Active")
	ns[0].Self = false
	ns = append(ns, swarmNode{Hostname: "m2", Status: "Ready", ManagerStatus: "Reachable", Self: true})
	for range 3 {
		if got := follower.swarm(ns, now); len(got) != 0 {
			t.Fatalf("follower: %v", names(got))
		}
	}
	// Drained when the leader starts: not news.
	if got := w.swarm(nodes("Ready", "Drain"), now); len(got) != 0 {
		t.Fatalf("first look: %v", names(got))
	}
	w.swarm(nodes("Ready", "Active"), now)
	if got := w.swarm(nodes("Ready", "Drain"), now); strings.Join(names(got), ",") != "node.drained w1" {
		t.Fatalf("drained: %v", names(got))
	}
	if got := w.swarm(nodes("Down", "Drain"), now); len(got) != 0 {
		t.Fatalf("one miss: %v", names(got))
	}
	got := w.swarm(nodes("Down", "Drain"), now.Add(time.Minute))
	if strings.Join(names(got), ",") != "host.unreachable w1" || !strings.Contains(got[0].Message, "down in the Swarm") {
		t.Fatalf("down: %+v", got)
	}
	if got := w.swarm(nodes("Ready", "Active"), now.Add(2*time.Minute)); strings.Join(names(got), ",") != "host.reachable w1" {
		t.Fatalf("ready: %v", names(got))
	}
}

func TestHostWatcherUpdates(t *testing.T) {
	w := newHostWatcher("nas")
	yes, no := true, false
	if got := w.updates(&remote.HostUpdates{Supported: false, Pending: 3}); len(got) != 0 {
		t.Fatalf("unsupported: %v", names(got))
	}
	got := w.updates(&remote.HostUpdates{Supported: true, Pending: 3, Security: 1, Packages: []string{"linux", "openssl", "git"}, RebootRequired: &no})
	if strings.Join(names(got), ",") != "host.update_pending nas" || !strings.Contains(got[0].Message, "1 of them security") ||
		!strings.Contains(got[0].Message, "linux, openssl, git") {
		t.Fatalf("pending: %+v", got)
	}
	// Once, until none are pending.
	if got := w.updates(&remote.HostUpdates{Supported: true, Pending: 5, RebootRequired: &yes}); strings.Join(names(got), ",") != "host.reboot_required nas" {
		t.Fatalf("reboot: %v", names(got))
	}
	if got := w.updates(&remote.HostUpdates{Supported: true, Pending: 5, RebootRequired: &yes}); len(got) != 0 {
		t.Fatalf("again: %v", names(got))
	}
	// Unknown leaves the reboot as it was.
	if got := w.updates(&remote.HostUpdates{Supported: true, Pending: 0}); len(got) != 0 {
		t.Fatalf("updated: %v", names(got))
	}
	w.updates(&remote.HostUpdates{Supported: true, RebootRequired: &no})
	got = w.updates(&remote.HostUpdates{Supported: true, Pending: 1, RebootRequired: &yes})
	if strings.Join(names(got), ",") != "host.update_pending nas,host.reboot_required nas" {
		t.Fatalf("new round: %v", names(got))
	}
}

func TestAnswers(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(l.Addr().String())
	ctx := context.Background()
	if !answers(ctx, "127.0.0.1", port, time.Second) {
		t.Error("an open port doesn't answer")
	}
	_ = l.Close()
	// Refused: the machine is up, nothing listens.
	if !answers(ctx, "127.0.0.1", port, time.Second) {
		t.Error("a refused connection doesn't count as an answer")
	}
	// TEST-NET-1 (RFC 5737): nothing answers.
	if answers(ctx, "192.0.2.1", "22", 200*time.Millisecond) {
		t.Error("an address nobody has answers")
	}
}
