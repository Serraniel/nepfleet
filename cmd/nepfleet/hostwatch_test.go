// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"maps"
	"net"
	"slices"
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
	// a and c miss checks: the third miss in a row is an outage.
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
	// Each host's outage ends on its own.
	if got := w.peers(map[string]bool{"a": true, "c": true}, at(122)); strings.Join(names(got), ",") != "host.reachable c" {
		t.Errorf("c back: %v", names(got))
	}
}

func TestHostWatcherOtherHostsUp(t *testing.T) {
	// a is up and sorts first, but nothing says it runs watch (the NepFleet
	// container may run on b alone): b reports c itself.
	w := newHostWatcher("b")
	now := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	var got []notify.Event
	for m := range 3 {
		got = append(got, w.peers(map[string]bool{"a": true, "c": false}, now.Add(time.Duration(m)*time.Minute))...)
	}
	if strings.Join(names(got), ",") != "host.unreachable c" {
		t.Fatalf("not reported: %v", names(got))
	}
	// A host that comes back without having been reported sends nothing.
	w.peers(map[string]bool{"a": false, "c": false}, now.Add(3*time.Minute))
	if got := w.peers(map[string]bool{"a": true, "c": true}, now.Add(4*time.Minute)); strings.Join(names(got), ",") != "host.reachable c" {
		t.Errorf("back: %v", names(got))
	}
}

func TestPeerSet(t *testing.T) {
	none := func(string) bool { return false }
	keys := func(m map[string]string) string { return strings.Join(slices.Sorted(maps.Keys(m)), ",") }
	hosts := map[string]string{"nas": "nas.lan", "vps": "vps.example.org", "pi": "192.0.2.7"}

	self, peers, problem := peerSet(hosts, "nas", none)
	if self != "nas" || keys(peers) != "pi,vps" || problem != "" {
		t.Errorf("by name: %s %v %q", self, peers, problem)
	}
	// A container's hostname that isn't the host's: found by its address.
	self, peers, problem = peerSet(hosts, "3f9a1c2b7d4e", func(a string) bool { return a == "nas.lan" })
	if self != "nas" || keys(peers) != "pi,vps" || problem != "" {
		t.Errorf("by address: %s %v %q", self, peers, problem)
	}
	// A host at one of this machine's addresses is never a peer.
	_, peers, _ = peerSet(hosts, "nas", func(a string) bool { return a == "192.0.2.7" })
	if keys(peers) != "vps" {
		t.Errorf("local address: %v", peers)
	}
	// Can't tell which host this is: none are checked, and it says so.
	self, peers, problem = peerSet(hosts, "3f9a1c2b7d4e", none)
	if len(peers) != 0 || !strings.Contains(problem, "NEPFLEET_HOST") || self != "3f9a1c2b7d4e" {
		t.Errorf("unknown: %s %v %q", self, peers, problem)
	}
	// A single-host fleet is this host, whatever the name says: no peers.
	self, peers, problem = peerSet(map[string]string{"vps": "vps.example.org"}, "3f9a1c2b7d4e", none)
	if self != "vps" || len(peers) != 0 || problem != "" {
		t.Errorf("single host: %s %v %q", self, peers, problem)
	}
	if _, peers, problem = peerSet(map[string]string{}, "vps", none); len(peers) != 0 || problem != "" {
		t.Errorf("no hosts: %v %q", peers, problem)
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
	// A worker lists no nodes and reports nothing.
	if got := newHostWatcher("w1").swarm(nil, now); len(got) != 0 {
		t.Fatalf("worker: %v", names(got))
	}
	// A manager that isn't the leader reports too: the leader may not run watch.
	follower := newHostWatcher("m2")
	ns := nodes("Down", "Active")
	ns[0].Self = false
	ns = append(ns, swarmNode{Hostname: "m2", Status: "Ready", ManagerStatus: "Reachable", Self: true})
	follower.swarm(ns, now)
	if got := follower.swarm(ns, now.Add(time.Minute)); strings.Join(names(got), ",") != "host.unreachable w1" {
		t.Fatalf("follower: %v", names(got))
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
