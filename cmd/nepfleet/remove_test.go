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

func (f *fakeDNS) Delete(_ context.Context, _, name, typ string) error {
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
	// web as it runs here.
	work := deploy.StackDir(c.stateDir, "web")
	write(filepath.Join(work, "compose.yaml"), "services:\n  web:\n    image: nginx:1.29-alpine\n    labels:\n      caddy: ${DOMAIN}\n      caddy.reverse_proxy: \"{{upstreams 80}}\"\n      kuma.web.http.name: Web\n      kuma.web.http.url: https://${DOMAIN}\n")
	write(filepath.Join(work, ".env"), "DOMAIN=web.example.test\n")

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
	return rt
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
		!slices.Equal(p.Monitors, []string{"Web"}) || !slices.Equal(p.Tokens, []string{"stack:web/NOTIFY_TOKEN"}) || len(p.Refused)+len(p.Blocked) != 0 {
		t.Fatalf("plan: %+v", p)
	}

	var log bytes.Buffer
	rep, err := runRemoval(context.Background(), rt.c, "web", removeOptions{backup: true}, &log)
	if err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	if !rt.ran("compose --project-name web stop") || !rt.ran("compose --project-name web down --remove-orphans") {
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
	if _, err := os.Stat(deploy.StackDir(rt.c.stateDir, "web")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("working directory: %v", err)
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
	if !strings.Contains(log.String(), "web: step 3/5: delete the volumes") {
		t.Errorf("progress:\n%s", log.String())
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
