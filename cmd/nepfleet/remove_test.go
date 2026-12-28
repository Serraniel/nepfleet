// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Serraniel/nepfleet/internal/api"
	"github.com/Serraniel/nepfleet/internal/auth"
	"github.com/Serraniel/nepfleet/internal/deploy"
	"github.com/Serraniel/nepfleet/internal/dnsrec"
	"github.com/Serraniel/nepfleet/internal/fleet"
)

// fakeDNS is a zone's records in memory, by "name type".
type fakeDNS struct {
	mu      sync.Mutex
	sets    map[string][]string
	deleted []string
}

func (f *fakeDNS) Values(_ context.Context, _, name, typ string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.sets[name+" "+typ]...), nil
}

func (f *fakeDNS) Delete(_ context.Context, _, name, typ string, _ []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.sets, name+" "+typ)
	f.deleted = append(f.deleted, name+" "+typ)
	return nil
}

// removeTest is a fleet with stack web (applied here: a site behind Caddy
// and a monitor), a Caddy stack that keeps DNS records, and Docker, the
// backup and the DNS provider faked.
type removeTest struct {
	c       common
	dir     string
	docker  []string
	backups [][]string
	dns     *fakeDNS
}

func newRemoveTest(t *testing.T) *removeTest {
	t.Helper()
	c, dir, _ := rollbackFleet(t)
	rt := &removeTest{c: c, dir: dir, dns: &fakeDNS{sets: map[string][]string{
		"web.example.test A":    {"203.0.113.7"},
		"web.example.test AAAA": {"2001:db8::99"}, // another host's
		"other.example.test A":  {"203.0.113.7"},
	}}}
	src := t.TempDir()
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(src, "system/caddy/template.yaml"), `apiVersion: nepfleet/v1alpha1
kind: Template
metadata: {name: caddy, title: Caddy, description: Ingress., tier: system}
spec:
  version: 1.0.0
  compose: compose.yaml
  images: [{name: caddy, track: minor}]
  inputs:
    - {name: CADDY_DNS_PROVIDER, type: enum, options: [none, cloudflare, hetzner, desec], default: none}
    - {name: DNS_API_TOKEN, type: secret}
    - {name: DNS_RECORDS, type: enum, options: ["off", "on"], default: "off"}
    - {name: DNS_ZONE, type: string, default: example.org}
`)
	write(filepath.Join(src, "system/caddy/compose.yaml"), "services:\n  caddy:\n    image: caddy:2.10\n")
	write(filepath.Join(dir, "system/caddy/stack.yaml"), "apiVersion: nepfleet/v1alpha1\nkind: Stack\nmetadata: {name: caddy}\nspec:\n  target: local\n"+
		"  template: {source: local, name: caddy}\n  values: {CADDY_DNS_PROVIDER: cloudflare, DNS_RECORDS: \"on\", DNS_ZONE: example.test}\n")
	setFleet(t, dir, "  templateSources:\n", "  templateSources:\n    - name: local\n      path: "+src+"\n")
	tgit(t, dir, "add", "-A")
	tgit(t, dir, "commit", "-qm", "caddy", "--no-verify")
	// web as it runs here: rendered files, and a bind mount (./config) that
	// holds its data.
	work := deploy.StackDir(c.stateDir, "web")
	write(filepath.Join(work, "compose.yaml"), "services:\n  web:\n    image: nginx:1.29-alpine\n    volumes: [./config:/etc/web, ./files/nginx.conf:/etc/nginx/nginx.conf:ro]\n"+
		"    labels:\n      caddy: ${DOMAIN}\n      caddy.reverse_proxy: \"{{upstreams 80}}\"\n      kuma.web.http.name: Web\n      kuma.web.http.url: https://${DOMAIN}\n")
	write(filepath.Join(work, ".env"), "DOMAIN=web.example.test\n")
	write(filepath.Join(work, "files/nginx.conf"), "events {}\n")
	write(filepath.Join(work, "config/settings.json"), "{\"precious\": true}\n")
	write(filepath.Join(work, ".nepfleet/manifest.json"), `{"files": ["compose.yaml", ".env", "files/nginx.conf"]}`)

	stub := func(p *func(context.Context, string, string) ([]string, error), v func(context.Context, string, string) ([]string, error)) {
		old := *p
		*p = v
		t.Cleanup(func() { *p = old })
	}
	stub(&removalContainers, func(_ context.Context, project, _ string) ([]string, error) {
		if project == "web" {
			return []string{"web-web-1"}, nil
		}
		return []string{}, nil
	})
	oldVols, oldDocker, oldBackup, oldAddr, oldDNS, oldWait := removalVolumes, removalDocker, removalBackup, publicAddresses, newDNSProvider, monitorWait
	t.Cleanup(func() {
		removalVolumes, removalDocker, removalBackup, publicAddresses, newDNSProvider, monitorWait = oldVols, oldDocker, oldBackup, oldAddr, oldDNS, oldWait
	})
	removalVolumes = func(_ context.Context, project, _ string) (map[string]string, error) {
		if project == "web" {
			return map[string]string{"web_data": "data", "web_cache": "cache"}, nil
		}
		return map[string]string{}, nil
	}
	removalDocker = func(_ context.Context, _ string, _ io.Writer, args ...string) error {
		rt.docker = append(rt.docker, strings.Join(args, " "))
		return nil
	}
	removalBackup = func(_ context.Context, _, vols []string, dir, stack string, _ io.Writer) (string, error) {
		rt.backups = append(rt.backups, vols)
		return filepath.Join(dir, stack+"-x.tar.gz"), nil
	}
	publicAddresses = func(context.Context) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("203.0.113.7")}, nil
	}
	newDNSProvider = func(provider, _ string) (dnsrec.Provider, error) {
		if provider != "cloudflare" {
			t.Errorf("provider %s", provider)
		}
		return rt.dns, nil
	}
	monitorWait = 0
	// Caddy has dropped the removed stack's sites.
	setForTest(t, &caddySites, func(context.Context, *fleet.Stack) (map[string]bool, error) { return map[string]bool{}, nil })
	setForTest(t, &caddyWait, 0)
	setForTest(t, &caddyEvery, time.Millisecond)
	return rt
}

// setForTest sets *p to v until the test ends.
func setForTest[T any](t *testing.T, p *T, v T) {
	old := *p
	*p = v
	t.Cleanup(func() { *p = old })
}

// A name Caddy still serves after the stack is gone comes from elsewhere
// (a hand-written site): its record stays, and the report says why.
func TestRemoveKeepsDNSCaddyStillServes(t *testing.T) {
	rt := newRemoveTest(t)
	asked := 0
	setForTest(t, &caddySites, func(context.Context, *fleet.Stack) (map[string]bool, error) {
		asked++
		return map[string]bool{"web.example.test": true}, nil
	})
	setForTest(t, &caddyWait, 20*time.Millisecond)
	var log bytes.Buffer
	rep, err := runRemoval(context.Background(), rt.c, "web", removeOptions{backup: true}, &log)
	if err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	if len(rt.dns.deleted) != 0 || rt.dns.sets["web.example.test A"] == nil {
		t.Errorf("deleted %v", rt.dns.deleted)
	}
	if asked < 2 {
		t.Errorf("Caddy asked %d times: it must be given time to drop the site", asked)
	}
	if kept := strings.Join(rep.Kept, "\n"); !strings.Contains(kept, "DNS web.example.test: Caddy still serves it") {
		t.Errorf("kept:\n%s", kept)
	}
}

// Caddy drops the site a moment after the containers go: the removal
// waits for that, then deletes the record.
func TestRemoveWaitsForCaddyToDropTheSite(t *testing.T) {
	rt := newRemoveTest(t)
	asked := 0
	setForTest(t, &caddySites, func(context.Context, *fleet.Stack) (map[string]bool, error) {
		asked++
		return map[string]bool{"web.example.test": asked < 3}, nil
	})
	setForTest(t, &caddyWait, time.Minute)
	var log bytes.Buffer
	if _, err := runRemoval(context.Background(), rt.c, "web", removeOptions{backup: true}, &log); err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	if !slices.Equal(rt.dns.deleted, []string{"web.example.test A"}) || asked != 3 {
		t.Errorf("deleted %v after asking Caddy %d times", rt.dns.deleted, asked)
	}
}

// If Caddy can't be asked, the records go as before the check, and the
// report says the check was skipped.
func TestRemoveDNSWhenCaddyCantBeAsked(t *testing.T) {
	rt := newRemoveTest(t)
	setForTest(t, &caddySites, func(context.Context, *fleet.Stack) (map[string]bool, error) {
		return nil, errors.New("no running container")
	})
	var log bytes.Buffer
	rep, err := runRemoval(context.Background(), rt.c, "web", removeOptions{backup: true}, &log)
	if err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	if !slices.Equal(rt.dns.deleted, []string{"web.example.test A"}) {
		t.Errorf("deleted %v", rt.dns.deleted)
	}
	if kept := strings.Join(rep.Kept, "\n"); !strings.Contains(kept, "couldn't be asked which sites it still serves") {
		t.Errorf("kept:\n%s", kept)
	}
}

func (rt *removeTest) ran(cmd string) bool { return slices.Contains(rt.docker, cmd) }

// The default: a backup first, containers down, the volumes kept, one
// commit of only the stack's directory, DNS records of this host deleted,
// the stack's own tokens revoked.
func TestRemoveKeepsDataByDefault(t *testing.T) {
	rt := newRemoveTest(t)
	store := tokenStore(rt.c.stateDir)
	_, mine, err := store.Create(stackTokenName("web", "NOTIFY_TOKEN"), auth.ScopeNotify, nil, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Create(stackTokenName("webx", "NOTIFY_TOKEN"), auth.ScopeNotify, nil, time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Create("ci", auth.ScopeRead, nil, time.Hour); err != nil {
		t.Fatal(err)
	}
	// Something staged elsewhere stays out of the commit.
	if err := os.WriteFile(filepath.Join(rt.dir, "notes.txt"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tgit(t, rt.dir, "add", "notes.txt")

	e, _ := rt.c.open()
	r, err := e.planRemoval(context.Background(), "web")
	if err != nil {
		t.Fatal(err)
	}
	p := r.plan
	if !p.Backup || len(p.Volumes) != 2 || p.DNSProvider != "cloudflare" || !slices.Equal(p.DNS, []string{"web.example.test"}) ||
		!slices.Equal(p.Monitors, []string{"Web"}) || !slices.Equal(p.Tokens, []string{"stack:web/NOTIFY_TOKEN"}) || len(p.Refused)+len(p.Blocked) != 0 ||
		!slices.Equal(p.WorkData, []string{"config/"}) {
		t.Fatalf("plan: %+v", p)
	}
	if steps := strings.Join(p.Steps, "\n"); !strings.Contains(steps, "config/ (not in the backup)") {
		t.Errorf("the plan must say the bind mount's data stays, outside the backup:\n%s", steps)
	}

	var log bytes.Buffer
	rep, err := runRemoval(context.Background(), rt.c, "web", removeOptions{backup: true}, &log)
	if err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	work := deploy.StackDir(rt.c.stateDir, "web")
	down := "compose --project-name web --project-directory " + work + " --file " + filepath.Join(work, "compose.yaml") +
		" --env-file " + filepath.Join(work, ".env") + " down --remove-orphans"
	if !rt.ran("compose --project-name web stop") || !rt.ran(down) {
		t.Errorf("docker: %v", rt.docker)
	}
	for _, c := range rt.docker {
		if strings.HasPrefix(c, "volume rm") {
			t.Errorf("the data must stay by default: %s", c)
		}
	}
	if len(rt.backups) != 1 || !slices.Equal(rt.backups[0], []string{"web_cache", "web_data"}) || !strings.HasSuffix(rep.Backup, "web-x.tar.gz") {
		t.Errorf("backup %v %q", rt.backups, rep.Backup)
	}
	kept := strings.Join(rep.Kept, "\n")
	if !strings.Contains(kept, "docker volume rm web_cache web_data") || !strings.Contains(kept, "2001:db8::99") {
		t.Errorf("kept:\n%s", kept)
	}
	if !slices.Equal(rt.dns.deleted, []string{"web.example.test A"}) || rt.dns.sets["other.example.test A"] == nil {
		t.Errorf("DNS deleted %v", rt.dns.deleted)
	}
	// Tokens: only the stack's own.
	all, _ := store.List()
	var names []string
	for _, tk := range all {
		names = append(names, tk.Name)
		if tk.ID == mine.ID {
			t.Error("the stack's token is still valid")
		}
	}
	if !slices.Contains(names, "ci") || !slices.Contains(names, "stack:webx/NOTIFY_TOKEN") {
		t.Errorf("other tokens must stay: %v", names)
	}
	// One commit, only the stack's directory.
	if msg := tgit(t, rt.dir, "log", "-1", "--format=%s"); msg != "chore(web): remove the stack" {
		t.Errorf("commit %q", msg)
	}
	for _, f := range strings.Fields(tgit(t, rt.dir, "show", "--name-only", "--format=", "HEAD")) {
		if !strings.HasPrefix(f, "stacks/web/") {
			t.Errorf("the commit has %s", f)
		}
	}
	if staged := tgit(t, rt.dir, "diff", "--cached", "--name-only"); staged != "notes.txt" {
		t.Errorf("staged: %q", staged)
	}
	if _, err := os.Stat(filepath.Join(rt.dir, "stacks/web")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stack directory: %v", err)
	}
	// The rendered files go; the bind mount's data stays.
	for _, f := range []string{"compose.yaml", ".env", "files", ".nepfleet"} {
		if _, err := os.Stat(filepath.Join(work, f)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: %v", f, err)
		}
	}
	if raw, err := os.ReadFile(filepath.Join(work, "config/settings.json")); err != nil || !strings.Contains(string(raw), "precious") {
		t.Errorf("the bind mount's data must stay: %q %v", raw, err)
	}
	if !strings.Contains(kept, "config/ (not in the backup") {
		t.Errorf("kept:\n%s", kept)
	}
	if rep.Commit != tgit(t, rt.dir, "rev-parse", "HEAD") {
		t.Errorf("commit %q", rep.Commit)
	}
	// History still has it, and rollback brings it back.
	rel, last, ok := removedStack(rt.dir, "web")
	if !ok || rel != "stacks/web" || !strings.HasSuffix(last, "^") {
		t.Fatalf("removed stack: %q %q %v", rel, last, ok)
	}
	e, _ = rt.c.open()
	if h, err := e.historyAt("web", rel, 10); err != nil || len(h) < 3 {
		t.Errorf("history %v %v", h, err)
	}
	var out bytes.Buffer
	if err := cmdRollback([]string{"--fleet", rt.dir, "--state", rt.c.stateDir, "--no-apply", "web"}, &out, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if _, err := os.Stat(filepath.Join(rt.dir, "stacks/web/stack.yaml")); err != nil {
		t.Errorf("not back: %v", err)
	}
	if msg := tgit(t, rt.dir, "log", "-1", "--format=%s"); !strings.HasPrefix(msg, "revert(web): bring back the removed stack") {
		t.Errorf("commit %q", msg)
	}
}

func TestRemoveDeletesDataWhenAsked(t *testing.T) {
	rt := newRemoveTest(t)
	var log bytes.Buffer
	rep, err := runRemoval(context.Background(), rt.c, "web", removeOptions{deleteData: true}, &log)
	if err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	if !rt.ran("volume rm web_data") || !rt.ran("volume rm web_cache") || len(rt.backups) != 0 || rt.ran("compose --project-name web stop") {
		t.Errorf("docker %v, backups %v", rt.docker, rt.backups)
	}
	if !slices.Contains(rep.Removed, "volume web_data") {
		t.Errorf("removed %v", rep.Removed)
	}
	if !strings.Contains(log.String(), "web: step 3/5: delete the data") {
		t.Errorf("progress:\n%s", log.String())
	}
	if _, err := os.Stat(deploy.StackDir(rt.c.stateDir, "web")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("with the data, the working directory goes whole: %v", err)
	}
}

// What a removal leaves (the data kept, a token revoked later) is finished
// with --cleanup; it refuses a stack that is still in the fleet.
func TestRemoveCleanup(t *testing.T) {
	rt := newRemoveTest(t)
	if _, err := runRemoval(context.Background(), rt.c, "web", removeOptions{cleanup: true}, io.Discard); err == nil || !strings.Contains(err.Error(), "still in the fleet") {
		t.Fatalf("cleanup of a stack in the fleet: %v", err)
	}
	if _, err := runRemoval(context.Background(), rt.c, "web", removeOptions{}, io.Discard); err != nil {
		t.Fatal(err)
	}
	// A token made after the removal (another process), and the data still there.
	store := tokenStore(rt.c.stateDir)
	if _, _, err := store.Create(stackTokenName("web", "NOTIFY_TOKEN"), auth.ScopeNotify, nil, time.Hour); err != nil {
		t.Fatal(err)
	}
	e, _ := rt.c.open()
	r, err := e.planLeftovers(context.Background(), "web")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.plan.WorkData, []string{"config/"}) || !slices.Equal(r.plan.Tokens, []string{"stack:web/NOTIFY_TOKEN"}) || r.plan.Backup {
		t.Fatalf("leftovers: %+v", r.plan)
	}
	rt.docker = nil
	rep, err := runRemoval(context.Background(), rt.c, "web", removeOptions{cleanup: true, deleteData: true}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if tokens, _ := store.List(); len(tokens) != 0 {
		t.Errorf("tokens left: %v", tokens)
	}
	if _, err := os.Stat(deploy.StackDir(rt.c.stateDir, "web")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("working directory: %v", err)
	}
	if !rt.ran("volume rm web_data") || rep.Commit != "" {
		t.Errorf("docker %v, report %+v", rt.docker, rep)
	}
}

// A name another stack on the host still serves keeps its DNS records.
func TestRemoveKeepsSharedDNSNames(t *testing.T) {
	rt := newRemoveTest(t)
	other := deploy.StackDir(rt.c.stateDir, "caddy")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "compose.yaml"), []byte("services:\n  x:\n    labels: {caddy: web.example.test}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e, _ := rt.c.open()
	r, err := e.planRemoval(context.Background(), "web")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.plan.DNS) != 0 || r.dns != nil || !strings.Contains(strings.Join(r.plan.DNSManual, "\n"), "web.example.test: also a site of caddy") {
		t.Errorf("dns %v, manual %v", r.plan.DNS, r.plan.DNSManual)
	}
}

// A name a stack on another host serves keeps its records too: two hosts
// behind one public address share them. One that can't be rendered leaves
// the names to be checked by hand.
func TestRemoveKeepsDNSNamesOfOtherHosts(t *testing.T) {
	rt := newRemoveTest(t)
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(rt.dir, path)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(rt.dir, path), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("stacks/mirror/stack.yaml", "apiVersion: nepfleet/v1alpha1\nkind: Stack\nmetadata: {name: mirror}\nspec:\n  target: b\n")
	write("stacks/mirror/compose.yaml", "services:\n  web:\n    image: nginx:1.29-alpine\n    labels: {caddy: web.example.test}\n")
	tgit(t, rt.dir, "add", "-A")
	tgit(t, rt.dir, "commit", "-qm", "mirror on b", "--no-verify")
	e, _ := rt.c.open()
	r, err := e.planRemoval(context.Background(), "web")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.plan.DNS) != 0 || r.dns != nil || !strings.Contains(strings.Join(r.plan.DNSManual, "\n"), "web.example.test: also a site of mirror on b, so its record stays") {
		t.Errorf("dns %v, manual %v", r.plan.DNS, r.plan.DNSManual)
	}

	write("stacks/mirror/stack.yaml", "apiVersion: nepfleet/v1alpha1\nkind: Stack\nmetadata: {name: mirror}\nspec:\n  target: b\n  template: {source: local, name: missing}\n")
	tgit(t, rt.dir, "add", "-A")
	tgit(t, rt.dir, "commit", "-qm", "mirror can't render", "--no-verify")
	e, _ = rt.c.open()
	if r, err = e.planRemoval(context.Background(), "web"); err != nil {
		t.Fatal(err)
	}
	if len(r.plan.DNS) != 0 || !strings.Contains(strings.Join(r.plan.DNSManual, "\n"), "web.example.test: mirror on b can't be rendered, so it may serve this name too") {
		t.Errorf("unrenderable: dns %v, manual %v", r.plan.DNS, r.plan.DNSManual)
	}
}

// An apply that read the stacks before a removal took the lock skips the
// removed stack instead of bringing it back.
func TestApplySkipsAStackRemovedMeanwhile(t *testing.T) {
	c, dir, _ := rollbackFleet(t)
	old := beforeStackLock
	t.Cleanup(func() { beforeStackLock = old })
	beforeStackLock = func(name string) {
		tgit(t, dir, "rm", "-rq", "stacks/"+name)
		tgit(t, dir, "commit", "-qm", "remove", "--no-verify")
	}
	var out bytes.Buffer
	if err := runApply(context.Background(), c, []string{"web"}, applyOptions{yes: true, noLock: true}, &out, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "web: removed meanwhile; skipped") {
		t.Errorf("output:\n%s", out.String())
	}
	if _, err := os.Stat(deploy.StackDir(c.stateDir, "web")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the removed stack was applied: %v", err)
	}
}

// --cleanup acts only on names that were NepFleet stacks: a Compose project
// of the same name that NepFleet never ran is left alone.
func TestCleanupRefusesForeignProjects(t *testing.T) {
	rt := newRemoveTest(t)
	old := removalContainers
	t.Cleanup(func() { removalContainers = old })
	removalContainers = func(_ context.Context, project, _ string) ([]string, error) {
		return []string{project + "-app-1"}, nil // a hand-made compose project
	}
	_, err := runRemoval(context.Background(), rt.c, "handmade", removeOptions{cleanup: true, deleteData: true}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "handmade was never a NepFleet stack here") {
		t.Fatalf("foreign project: %v", err)
	}
	if len(rt.docker) != 0 {
		t.Errorf("a foreign project was touched: %v", rt.docker)
	}
	// A working directory NepFleet wrote is enough, also without history.
	if err := os.MkdirAll(filepath.Join(deploy.StackDir(rt.c.stateDir, "handmade"), ".nepfleet"), 0o700); err != nil {
		t.Fatal(err)
	}
	e, _ := rt.c.open()
	if _, err := e.planLeftovers(context.Background(), "handmade"); err != nil {
		t.Errorf("with its working directory: %v", err)
	}
}

// A removed swarm stack's leftovers are found as swarm: from its stack.yaml
// in history, or by its services' labels.
func TestCleanupFindsSwarmLeftovers(t *testing.T) {
	rt := newRemoveTest(t)
	d := filepath.Join(rt.dir, "stacks/sw")
	if err := os.MkdirAll(d, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "stack.yaml"), []byte("apiVersion: nepfleet/v1alpha1\nkind: Stack\nmetadata: {name: sw}\nspec: {target: local, mode: swarm}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "compose.yaml"), []byte("services:\n  app:\n    image: nginx:1.29-alpine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tgit(t, rt.dir, "add", "-A")
	tgit(t, rt.dir, "commit", "-qm", "sw", "--no-verify")
	tgit(t, rt.dir, "rm", "-rq", "stacks/sw")
	tgit(t, rt.dir, "commit", "-qm", "remove sw", "--no-verify")
	e, _ := rt.c.open()
	r, err := e.planLeftovers(context.Background(), "sw")
	if err != nil || r.plan.Mode != "swarm" {
		t.Fatalf("from history: %+v %v", r, err)
	}
	// No history, only its working directory: the services' labels say.
	if err := os.MkdirAll(filepath.Join(deploy.StackDir(rt.c.stateDir, "sw2"), ".nepfleet"), 0o700); err != nil {
		t.Fatal(err)
	}
	old := removalContainers
	t.Cleanup(func() { removalContainers = old })
	removalContainers = func(_ context.Context, project, mode string) ([]string, error) {
		if mode == "swarm" {
			return []string{project + "_app"}, nil
		}
		return []string{}, nil
	}
	if r, err := e.planLeftovers(context.Background(), "sw2"); err != nil || r.plan.Mode != "swarm" || !slices.Contains(r.plan.Steps, "remove its services and networks (docker stack rm)") {
		t.Errorf("from labels: %+v %v", r, err)
	}
}

// A working directory that is a symbolic link: nothing where it points is
// deleted, and nothing is reported deleted.
func TestWorkDirSymlinkIsLeftAlone(t *testing.T) {
	target := t.TempDir()
	if err := os.WriteFile(filepath.Join(target, "compose.yaml"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "web")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := cleanWorkDir(link, []string{"compose.yaml"}); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Errorf("clean: %v", err)
	}
	if err := deleteWorkDir(context.Background(), link, io.Discard); err == nil {
		t.Error("delete through a symlink")
	}
	if _, err := os.Stat(filepath.Join(target, "compose.yaml")); err != nil {
		t.Errorf("the link's target was touched: %v", err)
	}
}

// A folder inside the working directory swapped for a symbolic link (a
// container can, in a bind-mounted folder): removal deletes the link, never
// what it points to (#436).
func TestWorkDirLinkInsideIsNotFollowed(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "app.conf"), []byte("theirs"), 0o600); err != nil {
		t.Fatal(err)
	}
	plant := func() string {
		dir := filepath.Join(t.TempDir(), "web")
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(dir, "files")); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	_ = cleanWorkDir(plant(), []string{"files/app.conf"})
	dir := plant()
	if err := deleteWorkDir(context.Background(), dir, io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dir); err == nil {
		t.Error("the working directory is still there")
	}
	if raw, err := os.ReadFile(filepath.Join(outside, "app.conf")); err != nil || string(raw) != "theirs" { //nolint:gosec // the test's own file
		t.Errorf("the file outside was touched: %q %v", raw, err)
	}
}

func TestWorkFiles(t *testing.T) {
	dir := t.TempDir()
	for f, content := range map[string]string{
		".nepfleet/manifest.json": `{"files": ["compose.yaml", ".env", "files/app.conf"]}`,
		"compose.yaml":            "services: {}\n", ".env": "A=1\n", "files/app.conf": "x\n",
		"data/db.sqlite": "x", "notes.txt": "x", "files/written-by-app.log": "x",
	} {
		p := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "empty"), 0o750); err != nil {
		t.Fatal(err)
	}
	managed, data := workFiles(dir)
	slices.Sort(managed)
	if !slices.Equal(managed, []string{".env", "compose.yaml", "files/app.conf"}) || !slices.Equal(data, []string{"data/", "files/", "notes.txt"}) {
		t.Fatalf("managed %v, data %v", managed, data)
	}
	if err := cleanWorkDir(dir, managed); err != nil {
		t.Fatal(err)
	}
	for f, want := range map[string]bool{"compose.yaml": false, "files/app.conf": false, ".nepfleet": false, "empty": false,
		"data/db.sqlite": true, "notes.txt": true, "files/written-by-app.log": true} {
		if _, err := os.Stat(filepath.Join(dir, f)); (err == nil) != want {
			t.Errorf("%s: exists %v, want %v", f, err == nil, want)
		}
	}
}

func TestRemoveRefusals(t *testing.T) {
	rt := newRemoveTest(t)
	e, _ := rt.c.open()
	// Caddy routes web's site: blocked, unless forced.
	r, err := e.planRemoval(context.Background(), "caddy")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.plan.Blocked) != 1 || !strings.Contains(r.plan.Blocked[0], "ingress of web") {
		t.Fatalf("blocked: %v", r.plan.Blocked)
	}
	var refused api.RefusedError
	if err := checkRemoval(r.plan, removeOptions{}); !errors.As(err, &refused) {
		t.Errorf("not forced: %v", err)
	}
	if err := checkRemoval(r.plan, removeOptions{force: true}); err != nil {
		t.Errorf("forced: %v", err)
	}

	// A stack that takes a value from web names it; force doesn't help.
	if err := os.MkdirAll(filepath.Join(rt.dir, "stacks/app"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rt.dir, "stacks/app/stack.yaml"), []byte("apiVersion: nepfleet/v1alpha1\nkind: Stack\nmetadata: {name: app}\nspec:\n  target: local\n  values:\n    UPSTREAM: {from: web, value: DOMAIN}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rt.dir, "stacks/app/compose.yaml"), []byte("services:\n  app:\n    image: nginx:1.29-alpine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tgit(t, rt.dir, "add", "-A")
	tgit(t, rt.dir, "commit", "-qm", "app", "--no-verify")
	e, _ = rt.c.open()
	_, err = runRemoval(context.Background(), rt.c, "web", removeOptions{force: true}, io.Discard)
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "app takes UPSTREAM from it") {
		t.Errorf("referenced: %v", err)
	}
	if len(rt.docker) != 0 {
		t.Errorf("a refused removal touched Docker: %v", rt.docker)
	}

	// Uncommitted changes in the stack's directory, and another host's stack.
	if err := os.WriteFile(filepath.Join(rt.dir, "stacks/app/compose.yaml"), []byte("services: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, _ = e.planRemoval(context.Background(), "app")
	if !strings.Contains(strings.Join(r.plan.Refused, "\n"), "uncommitted changes") {
		t.Errorf("dirty: %v", r.plan.Refused)
	}
	rt.c.host = "elsewhere"
	if err := os.WriteFile(filepath.Join(rt.dir, "stacks/app/stack.yaml"), []byte("apiVersion: nepfleet/v1alpha1\nkind: Stack\nmetadata: {name: app}\nspec: {target: nas}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e, _ = rt.c.open()
	r, _ = e.planRemoval(context.Background(), "app")
	if !strings.Contains(strings.Join(r.plan.Refused, "\n"), "app runs on nas") {
		t.Errorf("elsewhere: %v", r.plan.Refused)
	}
	if _, err := e.planRemoval(context.Background(), "nope"); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
}

// The API runs the plan that was reviewed, and holds its lock until the job ends.
func TestStartRemovalChecksThePlan(t *testing.T) {
	rt := newRemoveTest(t)
	p, err := removalPlanAPI(context.Background(), rt.c, "web")
	if err != nil {
		t.Fatal(err)
	}
	again, _ := removalPlanAPI(context.Background(), rt.c, "web")
	if p.ID == "" || p.ID != again.ID {
		t.Fatalf("the ID must be stable: %q %q", p.ID, again.ID)
	}
	if _, err := startRemoval(context.Background(), rt.c, "web", api.RemoveRequest{Plan: "stale"}, "ci"); !errors.Is(err, api.ErrPlanChanged) {
		t.Errorf("stale plan: %v", err)
	}
	run, err := startRemoval(context.Background(), rt.c, "web", api.RemoveRequest{Plan: p.ID, SkipBackup: true}, "ci")
	if err != nil {
		t.Fatal(err)
	}
	if apiMu.TryLock() {
		apiMu.Unlock()
		t.Fatal("the API lock must be held until the job ends")
	}
	var log bytes.Buffer
	rep, err := run(&log)
	if err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	if len(rt.backups) != 0 || rep.Commit == "" {
		t.Errorf("backups %v, report %+v", rt.backups, rep)
	}
	if !strings.Contains(tgit(t, rt.dir, "log", "-1", "--format=%an"), "ci") {
		t.Error("the commit names the token")
	}
	if !apiMu.TryLock() {
		t.Fatal("the lock stays held")
	}
	apiMu.Unlock()
}

func TestSiteNames(t *testing.T) {
	compose := []byte(`services:
  a:
    labels:
      caddy: "https://${DOMAIN}, www.${DOMAIN}:8443"
      caddy_1: "*.wild.example.test"
      caddy.reverse_proxy: "{{upstreams 80}}"
  b:
    labels: ["caddy_0=b.example.test/path", "caddy=:80", "other=x.example.test"]
  c:
    deploy:
      labels: {caddy: c.example.test}
  d:
    labels: {caddy: "{$SITE}"}
`)
	got := siteNames(compose, map[string]string{"DOMAIN": "Site.Example.Test"})
	want := []string{"b.example.test", "c.example.test", "site.example.test", "www.site.example.test"}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
