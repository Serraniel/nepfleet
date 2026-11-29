// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Serraniel/nepfleet/internal/fleet"
	"github.com/Serraniel/nepfleet/internal/notify"
	"github.com/Serraniel/nepfleet/internal/remote"
)

// hostWatcher turns what nepfleet watch sees of the fleet's machines into
// events: hosts that stop answering and answer again, Swarm nodes that go
// down or are drained, and this host's pending OS updates.
//
// One outage is one host.unreachable: it is reported once a host has missed
// downAfter checks in a row, at most once per quiet period, and
// host.reachable follows only a reported host.unreachable.
type hostWatcher struct {
	self      string
	quiet     time.Duration
	peerDown  int // missed checks in a row before a host counts as unreachable
	nodeDown  int // the same for Swarm nodes, which Swarm checks itself
	fails     map[string]int
	down      map[string]bool      // reported unreachable, waiting for host.reachable
	reported  map[string]time.Time // when host.unreachable last went out
	nodes     map[string]string    // a Swarm node's last availability
	pending   bool                 // host.update_pending sent; again once none are pending
	reboot    bool                 // host.reboot_required sent; again once none is required
	sawSwarm  bool
	sshPort   string
	probeWait time.Duration
}

func newHostWatcher(self string) *hostWatcher {
	return &hostWatcher{self: self, quiet: 30 * time.Minute, peerDown: 3, nodeDown: 2,
		fails: map[string]int{}, down: map[string]bool{}, reported: map[string]time.Time{}, nodes: map[string]string{},
		sshPort: "22", probeWait: 5 * time.Second}
}

func hostEvent(name, severity, subject, title, msg string) notify.Event {
	return notify.Event{Name: name, Severity: severity, Subject: subject, Title: title, Message: msg}
}

// seen notes one check of a machine and returns what it means: a new outage
// once it missed enough checks, or the end of a reported one.
func (w *hostWatcher) seen(name string, ok bool, after int, why string, now time.Time) []notify.Event {
	if ok {
		w.fails[name] = 0
		if !w.down[name] {
			return nil
		}
		delete(w.down, name)
		return []notify.Event{hostEvent("host.reachable", notify.Info, name, name+" is reachable again",
			fmt.Sprintf("%s answers again, as seen from %s.", name, w.self))}
	}
	w.fails[name]++
	if w.fails[name] < after || w.down[name] {
		return nil
	}
	if t, ok := w.reported[name]; ok && now.Sub(t) < w.quiet {
		// Flapping: held back, and so is its end. Still down once the
		// quiet period is over, it is reported then.
		return nil
	}
	w.reported[name] = now
	w.down[name] = true
	return []notify.Event{hostEvent("host.unreachable", notify.Error, name, name+" is unreachable",
		fmt.Sprintf("%s %s, as seen from %s.", name, why, w.self))}
}

// peers takes one round of checks of the fleet's other hosts (true: it
// answered). Every host running watch reports what it sees: nothing tells
// it whether another host runs watch too, and a missed outage is worse than
// one reported twice. Clients pair by the host that went down (subject),
// not by the one that saw it.
func (w *hostWatcher) peers(results map[string]bool, now time.Time) []notify.Event {
	var out []notify.Event
	for _, name := range slices.Sorted(maps.Keys(results)) {
		out = append(out, w.seen(name, results[name], w.peerDown, "doesn't answer on its SSH port ("+w.sshPort+")", now)...)
	}
	return out
}

// swarmNode is the part of `docker node ls --format '{{json .}}'` used.
type swarmNode struct {
	Hostname      string `json:"Hostname"`
	Status        string `json:"Status"`
	Availability  string `json:"Availability"`
	ManagerStatus string `json:"ManagerStatus"`
	Self          bool   `json:"Self"`
}

// swarm takes the nodes as a Swarm manager sees them (only managers list
// them): down nodes are unreachable, and a node newly drained is
// node.drained. Every manager running watch reports, like the SSH check:
// whether another one runs watch isn't known.
func (w *hostWatcher) swarm(nodes []swarmNode, now time.Time) []notify.Event {
	if len(nodes) == 0 {
		return nil
	}
	first := !w.sawSwarm
	w.sawSwarm = true
	var out []notify.Event
	for _, n := range nodes {
		if n.Self {
			continue // this node, which answers
		}
		status := strings.ToLower(n.Status)
		out = append(out, w.seen(n.Hostname, status == "ready", w.nodeDown, "is "+status+" in the Swarm", now)...)
		avail := strings.ToLower(n.Availability)
		was, known := w.nodes[n.Hostname]
		w.nodes[n.Hostname] = avail
		if avail == "drain" && was != "drain" && known && !first {
			out = append(out, hostEvent("node.drained", notify.Info, n.Hostname, n.Hostname+" was drained",
				fmt.Sprintf("The Swarm node %s was drained: its tasks move to other nodes.", n.Hostname)))
		}
	}
	return out
}

// updates takes a check of this host's packages: pending updates and a
// required reboot are each reported once, until they are gone.
func (w *hostWatcher) updates(h *remote.HostUpdates) []notify.Event {
	if h == nil || !h.Supported {
		return nil
	}
	var out []notify.Event
	switch {
	case h.Pending == 0:
		w.pending = false
	case !w.pending:
		w.pending = true
		what := fmt.Sprintf("%d packages have updates", h.Pending)
		if h.Security > 0 {
			what += fmt.Sprintf(", %d of them security fixes", h.Security)
		}
		msg := what + "."
		if len(h.Packages) > 0 {
			shown := h.Packages[:min(len(h.Packages), 20)]
			msg += "\n\n" + strings.Join(shown, ", ")
			if h.Pending > len(shown) {
				msg += fmt.Sprintf(" and %d more", h.Pending-len(shown))
			}
		}
		out = append(out, hostEvent("host.update_pending", notify.Info, w.self, w.self+" has OS updates", msg))
	}
	switch {
	case h.RebootRequired == nil:
	case !*h.RebootRequired:
		w.reboot = false
	case !w.reboot:
		w.reboot = true
		out = append(out, hostEvent("host.reboot_required", notify.Warning, w.self, w.self+" needs a reboot",
			w.self+" runs a kernel or libraries that were updated: reboot it when it suits."))
	}
	return out
}

// fleetHosts names the fleet's hosts (hosts/ and the stacks' targets) and
// where to reach them. "local", the target of whichever host applies, isn't one.
func fleetHosts(f *fleet.Fleet) map[string]string {
	names := map[string]bool{}
	if entries, err := os.ReadDir(filepath.Join(f.Dir, "hosts")); err == nil {
		for _, e := range entries {
			if n, ok := strings.CutSuffix(e.Name(), ".yaml"); ok && !e.IsDir() {
				names[n] = true
			}
		}
	}
	if stacks, err := f.Stacks(); err == nil {
		for _, s := range stacks {
			names[s.Spec.Target] = true
		}
	}
	delete(names, "")
	delete(names, "local")
	out := map[string]string{}
	for n := range names {
		h, err := f.LoadHost(n)
		if err != nil || h.Spec.Address == "" {
			continue
		}
		out[n] = h.Spec.Address
	}
	return out
}

// peerSet finds this host among the fleet's hosts and returns the others.
// This host is the one named like it (NEPFLEET_HOST, --host or the machine's
// name), else the one whose address is this machine's, else the only host
// of a single-host fleet. A host at an address of this machine is never a
// peer. When it can't tell which host it is, it checks none, and says why:
// checking itself from inside a container could report it unreachable.
func peerSet(hosts map[string]string, name string, local func(address string) bool) (self string, peers map[string]string, problem string) {
	peers = map[string]string{}
	var mine []string
	for n, addr := range hosts {
		if n == name || local(addr) {
			mine = append(mine, n)
			continue
		}
		peers[n] = addr
	}
	switch {
	case hosts[name] != "":
		return name, peers, ""
	case len(mine) == 1:
		return mine[0], peers, ""
	case len(hosts) == 1:
		return slices.Collect(maps.Keys(hosts))[0], map[string]string{}, ""
	case len(peers) == 0:
		return name, peers, ""
	}
	return name, nil, fmt.Sprintf("this host's name %q isn't one of the fleet's hosts (%s), so the others aren't checked: set NEPFLEET_HOST (or --host) to its name",
		name, strings.Join(slices.Sorted(maps.Keys(hosts)), ", "))
}

// localAddress says whether an address (a name or an IP) is this machine's.
func localAddress(ctx context.Context, address string) bool {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, address)
	if err != nil {
		return false
	}
	own, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, ip := range ips {
		if ip.IP.IsLoopback() {
			return true
		}
		for _, a := range own {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip.IP) {
				return true
			}
		}
	}
	return false
}

// answers says whether a machine answers on the SSH port. A refused
// connection is an answer too: the machine is up.
func answers(ctx context.Context, address, port string, wait time.Duration) bool {
	d := net.Dialer{Timeout: wait}
	c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(address, port))
	if err == nil {
		_ = c.Close()
		return true
	}
	return errors.Is(err, syscall.ECONNREFUSED)
}

// swarmNodes lists the Swarm's nodes; nothing when this isn't a manager.
func swarmNodes(ctx context.Context) []swarmNode {
	out, err := exec.CommandContext(ctx, "docker", "node", "ls", "--format", "{{json .}}").Output()
	if err != nil {
		return nil
	}
	var nodes []swarmNode
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		var n swarmNode
		if json.Unmarshal(sc.Bytes(), &n) == nil && n.Hostname != "" {
			nodes = append(nodes, n)
		}
	}
	return nodes
}

// localUpdates checks this machine's packages, as `host updates` does over SSH.
func localUpdates(ctx context.Context) (*remote.HostUpdates, error) {
	run := func(ctx context.Context, _ remote.Target, script string) ([]byte, error) {
		return exec.CommandContext(ctx, "sh", "-c", script).Output() //nolint:gosec // NepFleet's own script
	}
	return remote.CheckHostUpdates(ctx, run, remote.Target{})
}

// watchHosts checks the fleet's machines once a minute, and this host's OS
// updates every updateEvery when spec.updates.host isn't off, until ctx ends.
func watchHosts(ctx context.Context, c common, n *notify.Notifier, stdout, stderr io.Writer) {
	w := newHostWatcher(c.host)
	report := func(e *env, evs []notify.Event) {
		for _, ev := range evs {
			fmt.Fprintf(stdout, "%s %s: %s\n", time.Now().Format(time.RFC3339), ev.Name, ev.Title)
			e.emit(n, stdout, ev)
		}
	}
	const updateEvery = 6 * time.Hour
	updatesOff := false
	if inContainer() {
		updatesOff = true
		fmt.Fprintln(stderr, "in a container: this host's OS updates aren't checked (run watch on the host for that)")
	}
	warned := ""
	nextUpdates := time.Now().Add(time.Minute)
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		// The fleet repository may have changed: hosts added or removed.
		e, err := c.open()
		if err != nil {
			continue
		}
		now := time.Now()
		nodes := swarmNodes(ctx)
		report(e, w.swarm(nodes, now))
		self, peers, problem := peerSet(fleetHosts(e.fleet), c.host, func(a string) bool { return localAddress(ctx, a) })
		w.self = self
		if problem != warned {
			warned = problem
			if problem != "" {
				fmt.Fprintln(stderr, problem)
			}
		}
		for _, node := range nodes {
			delete(peers, node.Hostname) // Swarm says it better
		}
		if len(peers) > 0 {
			results := map[string]bool{}
			var rmu sync.Mutex
			var wg sync.WaitGroup
			for name, addr := range peers {
				wg.Go(func() {
					ok := answers(ctx, addr, w.sshPort, w.probeWait)
					rmu.Lock()
					results[name] = ok
					rmu.Unlock()
				})
			}
			wg.Wait()
			if ctx.Err() != nil {
				return
			}
			report(e, w.peers(results, now))
		}
		if !updatesOff && !now.Before(nextUpdates) && e.fleet.Spec.Updates.Host != "" && e.fleet.Spec.Updates.Host != "off" {
			nextUpdates = now.Add(updateEvery)
			cctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
			h, err := localUpdates(cctx)
			cancel()
			if err != nil {
				fmt.Fprintf(stderr, "checking OS updates: %v\n", err)
				continue
			}
			report(e, w.updates(h))
		}
	}
}

// inContainer reports whether watch runs in a Docker or Podman container,
// where the OS is the container's, not the host's.
func inContainer() bool {
	for _, f := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(f); err == nil {
			return true
		}
	}
	return false
}
