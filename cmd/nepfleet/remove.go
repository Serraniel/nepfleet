// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/Serraniel/neptide/pkg/kuma"
	"github.com/Serraniel/neptide/pkg/snapshot"

	"github.com/Serraniel/nepfleet/internal/api"
	"github.com/Serraniel/nepfleet/internal/auth"
	"github.com/Serraniel/nepfleet/internal/deploy"
	"github.com/Serraniel/nepfleet/internal/dnsrec"
	"github.com/Serraniel/nepfleet/internal/fleet"
	"github.com/Serraniel/nepfleet/internal/render"
	"github.com/Serraniel/nepfleet/internal/template"
)

// Removing a stack (docs/removing.md): a plan first, then, in order: an
// optional backup of its volumes, its containers and networks, its
// directory in one commit, its data when asked (volumes, and what its
// working directory holds besides the rendered files), the DNS records
// Caddy kept for it, a check that AutoKuma dropped its monitors, and its
// tokens, sign-on client and rendered files. Everything up to the commit
// stops the removal when it fails; after the commit the stack is gone from
// the fleet, what is left over is reported, and nepfleet remove --cleanup
// finishes it later.

// removal is a stack's removal as planned.
type removal struct {
	name  string
	stack *fleet.Stack       // nil: cleaning up after an earlier removal
	tpl   *template.Template // nil: a plain stack, or its template can't be loaded
	inGit bool
	// compose and env are the files the stack runs with on this host
	// (nil if it never ran here).
	compose []byte
	env     map[string]string
	volumes map[string]string // Docker name → compose key
	// managed are the working directory's rendered files (its manifest).
	managed []string
	dns     *dnsTarget
	refs    []kuma.MonitorRef
	tokens  []auth.Token
	signOn  *signOnPlanned
	plan    api.RemovalPlan
}

// dnsTarget is where the records Caddy keeps for the stack's names are.
type dnsTarget struct {
	caddy    *fleet.Stack
	provider string
	zone     string
	names    []string
}

// The Docker queries of a removal plan, replaced in tests.
var (
	removalContainers = func(ctx context.Context, project, mode string) ([]string, error) {
		args := []string{"ps", "--all", "--filter", "label=com.docker.compose.project=" + project, "--format", "{{.Names}}"}
		if mode == "swarm" {
			args = []string{"service", "ls", "--filter", "label=com.docker.stack.namespace=" + project, "--format", "{{.Name}}"}
		}
		out, err := output(ctx, args...)
		if err != nil {
			return nil, fmt.Errorf("listing the containers of %s: %w", project, cmdErr(err))
		}
		names := strings.Fields(out)
		slices.Sort(names)
		return names, nil
	}
	removalVolumes = func(_ context.Context, project, mode string) (map[string]string, error) {
		if mode != "swarm" {
			return projectVolumes(project)
		}
		out, err := exec.Command("docker", "volume", "ls", "--filter", "label=com.docker.stack.namespace="+project, "--format", "{{.Name}}").Output() //nolint:gosec // a validated stack name, no shell
		if err != nil {
			return nil, fmt.Errorf("listing volumes: %w", err)
		}
		vols := map[string]string{}
		for _, n := range strings.Fields(string(out)) {
			vols[n] = strings.TrimPrefix(n, project+"_")
		}
		return vols, nil
	}
	// removalDocker runs the docker commands of a removal; removalBackup
	// takes its backup.
	removalDocker = dockerIn
	removalBackup = backupVolumes
	// publicAddresses are the addresses Caddy's records point at.
	publicAddresses = dnsrec.PublicAddresses
	newDNSProvider  = dnsrec.New
	// monitorWait is how long a removal waits for AutoKuma to delete the
	// stack's monitors (its grace period is a minute).
	monitorWait  = 2 * time.Minute
	monitorEvery = 10 * time.Second
	// caddySites are the host names the Caddy stack s serves now, from its
	// admin API.
	caddySites = func(ctx context.Context, s *fleet.Stack) (map[string]bool, error) {
		has, err := askCaddy(ctx, nil, deploy.Docker{}, s)
		if err != nil {
			return nil, err
		}
		out := map[string]bool{}
		for n := range has {
			out[n] = true
		}
		return out, nil
	}
	// caddyWait is how long a removal waits for Caddy to stop serving the
	// stack's names before deleting their records: caddy-docker-proxy drops
	// a site a few seconds after its container goes. A name it still serves
	// then comes from somewhere else (a hand-written site, a container
	// NepFleet didn't label), and its record stays.
	caddyWait  = time.Minute
	caddyEvery = 5 * time.Second
)

var (
	// removeName is a stack name, as the fleet allows them.
	removeName = regexp.MustCompile(`^[a-z0-9]([a-z0-9_-]{0,61}[a-z0-9])?$`)
	// siteLabel is caddy_0, caddy_1, …: more sites of one service.
	siteLabel = regexp.MustCompile(`^caddy_[0-9]+$`)
)

// removedFolder is where removals keep their backups, in the state directory.
func removedFolder(stateDir string) string { return filepath.Join(stateDir, "removed") }

// emptyPlan is a plan with every list set, as the API always sends them.
func emptyPlan(e *env, name string) api.RemovalPlan {
	return api.RemovalPlan{Stack: name, Mode: "compose", BackupFolder: removedFolder(e.stateDir), WorkDir: deploy.StackDir(e.stateDir, name),
		Containers: []string{}, Volumes: []api.RemovalVolume{}, WorkData: []string{}, DNS: []string{}, DNSManual: []string{}, Monitors: []string{},
		Tokens: []string{}, Blocked: []string{}, Refused: []string{}, Warnings: []string{}}
}

// planRemoval is what removing the named stack does on this host.
func (e *env) planRemoval(ctx context.Context, name string) (*removal, error) {
	all, err := e.fleet.Stacks()
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(all, func(s *fleet.Stack) bool { return s.Metadata.Name == name })
	if i < 0 {
		return nil, api.ErrNotFound
	}
	s := all[i]
	r := &removal{name: name, stack: s, inGit: inGitRepo(e.fleet.Dir)}
	rel := relTo(e.fleet.Dir, s.Dir)
	p := emptyPlan(e, name)
	p.Mode, p.Directory = cmp.Or(s.Spec.Mode, "compose"), rel
	here := s.Spec.Target == "local" || s.Spec.Target == e.host
	if !here {
		p.Refused = append(p.Refused, fmt.Sprintf("%s runs on %s: remove it there, where its containers and volumes are", name, s.Spec.Target))
	}
	if r.inGit && stackDirDirty(e.fleet.Dir, rel) {
		p.Refused = append(p.Refused, rel+" has uncommitted changes; commit or discard them first")
	}
	if so := e.fleet.Spec.SignOn; so != nil && so.Provider == name {
		p.Refused = append(p.Refused, "fleet.yaml names it as the sign-on provider (spec.signOn.provider): turn sign-on off first")
	}
	p.Refused = append(p.Refused, referencedBy(all, name)...)
	p.Blocked = append(p.Blocked, e.dependents(all, s)...)
	if r.inGit {
		// A fleet that syncs from origin stops syncing on a local commit,
		// as reconcile and adopt know.
		if u, err := gitOut(e.fleet.Dir, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}"); err == nil {
			p.Warnings = append(p.Warnings, fmt.Sprintf("the fleet repository tracks %s: push the removal commit there (git push), or a server that syncs from it stops as diverged", strings.TrimSpace(u)))
		}
		if out, _ := gitOut(e.fleet.Dir, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "--", rel); strings.TrimSpace(out) != "" {
			p.Warnings = append(p.Warnings, "files git ignores in "+rel+" are deleted with it, and no history keeps them: "+strings.Join(strings.Fields(out), ", "))
		}
	}
	if s.Spec.Template != nil {
		r.tpl, _ = e.pinnedTemplate(s) // a template that can't load doesn't stop a removal
	}
	if here {
		if err := e.planHost(ctx, r, &p, all, s.Spec.Target); err != nil {
			return nil, err
		}
	}
	if r.tpl != nil && r.tpl.Spec.OIDC != nil && fleet.SignOnMode(e.fleet, s, true) == fleet.SignOnIntegrated {
		// The client's ID and description need no secret: render's own
		// secret is not kept.
		if _, so, err := e.signOn(s, r.tpl, map[string]string{}); err == nil && so != nil {
			r.signOn = so
			p.SignOnClient = so.client.ID + " in " + so.stack.Metadata.Name
		}
	}
	p.Steps = removalSteps(r, &p)
	r.plan = p
	r.plan.ID = removalID(p)
	return r, nil
}

// planLeftovers is what an earlier removal left on this host of a stack the
// fleet no longer has: containers, volumes, working files, DNS records,
// tokens (nepfleet remove --cleanup).
func (e *env) planLeftovers(ctx context.Context, name string) (*removal, error) {
	all, err := e.fleet.Stacks()
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(all, func(s *fleet.Stack) bool { return s.Metadata.Name == name }) {
		return nil, fmt.Errorf("%s is still in the fleet: nepfleet remove %s", name, name)
	}
	// Only a name that was a NepFleet stack here: a removal in the fleet's
	// history, or a working directory NepFleet wrote. A Compose project of
	// the same name that NepFleet never ran is someone else's.
	p := emptyPlan(e, name)
	rel, last, removed := removedStack(e.fleet.Dir, name)
	_, metaErr := os.Lstat(filepath.Join(p.WorkDir, ".nepfleet"))
	if !removed && metaErr != nil {
		return nil, fmt.Errorf("%s was never a NepFleet stack here: nothing to clean up", name)
	}
	r := &removal{name: name}
	p.Mode = e.leftoverMode(ctx, name, rel, last, removed)
	if err := e.planHost(ctx, r, &p, all, "local"); err != nil {
		return nil, err
	}
	p.Steps = removalSteps(r, &p)
	r.plan = p
	r.plan.ID = removalID(p)
	return r, nil
}

// leftoverMode is how a removed stack ran: its stack.yaml before the
// removal, else whether swarm services carry its name.
func (e *env) leftoverMode(ctx context.Context, name, rel, last string, removed bool) string {
	if removed {
		if raw, err := gitOut(e.fleet.Dir, "show", last+":"+rel+"/stack.yaml"); err == nil {
			var s struct {
				Spec struct {
					Mode string `yaml:"mode"`
				} `yaml:"spec"`
			}
			if yaml.Unmarshal([]byte(raw), &s) == nil && s.Spec.Mode != "" {
				return s.Spec.Mode
			}
			return "compose"
		}
	}
	// Not in a swarm, docker service ls fails: compose.
	if services, err := removalContainers(ctx, name, "swarm"); err == nil && len(services) > 0 {
		return "swarm"
	}
	return "compose"
}

// planHost fills in what the stack has on this host: containers, volumes,
// its working directory's files, DNS records, monitors and tokens.
func (e *env) planHost(ctx context.Context, r *removal, p *api.RemovalPlan, all []*fleet.Stack, target string) error {
	var err error
	work := p.WorkDir
	r.compose, _ = os.ReadFile(filepath.Join(work, render.ComposeFile))
	if raw, err := os.ReadFile(filepath.Join(work, render.EnvFile)); err == nil {
		r.env = render.EnvValues(raw)
	}
	r.managed, p.WorkData = workFiles(work)
	if p.Containers, err = removalContainers(ctx, r.name, p.Mode); err != nil {
		return err
	}
	if r.volumes, err = removalVolumes(ctx, r.name, p.Mode); err != nil {
		return err
	}
	keep := map[string]bool{}
	if r.tpl != nil {
		for _, v := range r.tpl.Spec.Volumes {
			keep[v.Name] = v.Backup
		}
	}
	for _, n := range slices.Sorted(maps.Keys(r.volumes)) {
		key := r.volumes[n]
		b, known := keep[key]
		// A plain stack's volumes, or one the template doesn't list, are
		// kept in backups as volume-backup keeps them.
		v := api.RemovalVolume{Name: n, Key: key, Backup: b || !known}
		p.Volumes = append(p.Volumes, v)
		p.Backup = p.Backup || v.Backup
	}
	switch {
	case r.stack == nil:
		p.Backup = false // what's left isn't a stack to restore into
	case p.Mode == "swarm":
		p.Backup = false
		if len(p.Volumes) > 0 {
			p.BackupUnavailable = "backups before a removal are for compose stacks; a swarm stack's volumes are kept on its nodes"
		}
	case p.Backup && len(e.fleet.Spec.Secrets.Age) > 0:
		if _, err := exec.LookPath("age"); err != nil {
			p.BackupUnavailable = "the age command isn't installed on this host; it encrypts the backup to the fleet's keys"
		}
	}
	e.planDNS(r, p, all, target)
	if r.tpl == nil || r.tpl.Metadata.Name != "uptime-kuma" {
		r.refs = kuma.MonitorRefs(r.compose, r.env)
		for _, ref := range r.refs {
			p.Monitors = append(p.Monitors, ref.Name)
		}
	}
	tokens, err := tokenStore(e.stateDir).List()
	if err != nil {
		p.Warnings = append(p.Warnings, fmt.Sprintf("the token store can't be read, so the stack's tokens aren't revoked: %v", err))
	}
	for _, t := range tokens {
		if strings.HasPrefix(t.Name, stackTokenName(r.name, "")) {
			r.tokens = append(r.tokens, t)
			p.Tokens = append(p.Tokens, t.Name)
		}
	}
	return nil
}

// workFiles splits a stack's working directory into the files NepFleet
// rendered there (its manifest, which a removal deletes) and the rest: what
// bind mounts such as ./config hold and containers wrote, which is data. The
// data is listed by its top-level entry ("config/"); a folder that can't be
// read counts as data.
func workFiles(dir string) (managed, data []string) {
	data = []string{}
	man, _ := deploy.Applied(dir)
	own := map[string]bool{}
	if man != nil {
		for _, f := range man.Files {
			if filepath.IsLocal(f) {
				own[filepath.Clean(f)] = true
				managed = append(managed, filepath.Clean(f))
			}
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return managed, data
	}
	for _, ent := range entries {
		name := ent.Name()
		if name == ".nepfleet" {
			continue
		}
		if !ent.IsDir() {
			if !own[name] {
				data = append(data, name)
			}
			continue
		}
		holds := false
		werr := filepath.WalkDir(filepath.Join(dir, name), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if rel, _ := filepath.Rel(dir, p); !d.IsDir() && !own[rel] {
				holds = true
				return filepath.SkipAll
			}
			return nil
		})
		if holds || werr != nil {
			data = append(data, name+"/")
		}
	}
	return managed, data
}

// removalID is a hash of everything the plan shows, so a request is checked
// against the plan that was reviewed.
func removalID(p api.RemovalPlan) string {
	p.ID = ""
	raw, _ := json.Marshal(p)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:16])
}

// referencedBy names the stacks that take values from name.
func referencedBy(all []*fleet.Stack, name string) []string {
	var out []string
	for _, o := range all {
		if o.Metadata.Name == name {
			continue
		}
		for _, key := range slices.Sorted(maps.Keys(o.Spec.Values)) {
			if v := o.Spec.Values[key]; v.IsRef() && v.From == name {
				out = append(out, fmt.Sprintf("%s takes %s from it: change that value of %s first", o.Metadata.Name, key, o.Metadata.Name))
			}
		}
	}
	return out
}

// dependents says which stacks on the same host need s, a system stack:
// Caddy while others have sites, Uptime Kuma while others have monitors.
func (e *env) dependents(all []*fleet.Stack, s *fleet.Stack) []string {
	t := s.Spec.Template
	if t == nil || (t.Name != "caddy" && t.Name != "uptime-kuma") {
		return nil
	}
	var users []string
	for _, o := range all {
		if o == s || e.targetHost(o.Spec.Target) != e.targetHost(s.Spec.Target) {
			continue
		}
		compose, env := appliedFiles(e.stateDir, o.Metadata.Name)
		switch {
		case t.Name == "caddy" && len(siteNames(compose, env)) > 0:
			users = append(users, o.Metadata.Name)
		case t.Name == "uptime-kuma" && (o.Spec.Template == nil || o.Spec.Template.Name != "uptime-kuma") && len(kuma.MonitorRefs(compose, env)) > 0:
			users = append(users, o.Metadata.Name)
		}
	}
	if len(users) == 0 {
		return nil
	}
	if t.Name == "caddy" {
		return []string{fmt.Sprintf("%s is the ingress of %s: their sites stop answering on their domains", s.Metadata.Name, strings.Join(users, ", "))}
	}
	return []string{fmt.Sprintf("%s has the monitors of %s: they stop being watched", s.Metadata.Name, strings.Join(users, ", "))}
}

// appliedFiles are a stack's compose file and .env values as they run on
// this host, nil when it never ran here.
func appliedFiles(stateDir, name string) ([]byte, map[string]string) {
	dir := deploy.StackDir(stateDir, name)
	compose, err := os.ReadFile(filepath.Join(dir, render.ComposeFile))
	if err != nil {
		return nil, nil
	}
	raw, _ := os.ReadFile(filepath.Join(dir, render.EnvFile))
	return compose, render.EnvValues(raw)
}

// siteNames are the host names in a compose file's caddy labels (caddy,
// caddy_0, …, on services or their deploy), with ${VAR} from env. Wildcards
// and placeholders are skipped: no record is kept for them.
func siteNames(compose []byte, env map[string]string) []string {
	var doc struct {
		Services map[string]struct {
			Labels any `yaml:"labels"`
			Deploy struct {
				Labels any `yaml:"labels"`
			} `yaml:"deploy"`
		} `yaml:"services"`
	}
	if yaml.Unmarshal(compose, &doc) != nil {
		return nil
	}
	var out []string
	for _, svc := range doc.Services {
		labels := labelStrings(svc.Labels)
		maps.Copy(labels, labelStrings(svc.Deploy.Labels))
		for k, v := range labels {
			if k != "caddy" && !siteLabel.MatchString(k) {
				continue
			}
			v = os.Expand(v, func(n string) string { return env[n] })
			for _, addr := range strings.FieldsFunc(v, func(r rune) bool { return r == ' ' || r == ',' }) {
				if h := siteHost(addr); h != "" && !slices.Contains(out, h) {
					out = append(out, h)
				}
			}
		}
	}
	slices.Sort(out)
	return out
}

// siteHost is the host name of a Caddy site address, or "" for one that
// names no single host (a wildcard, a port only, a placeholder).
func siteHost(addr string) string {
	addr = strings.ToLower(strings.TrimSpace(addr))
	for _, scheme := range []string{"https://", "http://"} {
		addr = strings.TrimPrefix(addr, scheme)
	}
	addr, _, _ = strings.Cut(addr, "/")
	if h, _, ok := strings.Cut(addr, ":"); ok {
		addr = h
	}
	addr = strings.TrimSuffix(addr, ".")
	if !strings.Contains(addr, ".") || strings.ContainsAny(addr, "*{}") || !zoneRe.MatchString(addr) {
		return ""
	}
	if _, err := netip.ParseAddr(addr); err == nil {
		return ""
	}
	return addr
}

// planDNS finds which of the stack's names have records Caddy keeps, and
// which to check by hand. A name another stack on the host still serves
// keeps its records.
func (e *env) planDNS(r *removal, p *api.RemovalPlan, all []*fleet.Stack, target string) {
	names := siteNames(r.compose, r.env)
	if len(names) == 0 {
		return
	}
	manual := func(why string, names ...string) {
		for _, n := range names {
			p.DNSManual = append(p.DNSManual, n+": "+why)
		}
	}
	var caddy *fleet.Stack
	claimed := map[string]string{}
	for _, o := range all {
		if o.Metadata.Name == r.name || e.targetHost(o.Spec.Target) != e.targetHost(target) {
			continue
		}
		if t := o.Spec.Template; t != nil && t.Name == "caddy" && caddy == nil {
			caddy = o
		}
		compose, env := appliedFiles(e.stateDir, o.Metadata.Name)
		for _, n := range siteNames(compose, env) {
			claimed[n] = o.Metadata.Name
		}
	}
	var own []string
	for _, n := range names {
		if other, ok := claimed[n]; ok {
			p.DNSManual = append(p.DNSManual, fmt.Sprintf("%s: also a site of %s, so its record stays", n, other))
		} else {
			own = append(own, n)
		}
	}
	names = own
	if len(names) == 0 {
		return
	}
	if caddy == nil {
		manual("no Caddy stack on this host keeps its DNS records; delete the record by hand if it points here", names...)
		return
	}
	tpl, err := e.pinnedTemplate(caddy)
	if err != nil {
		manual(fmt.Sprintf("%s's template can't be read (%v); delete the record by hand if it points here", caddy.Metadata.Name, err), names...)
		return
	}
	defaults := map[string]string{}
	for _, in := range tpl.Spec.Inputs {
		defaults[in.Name] = in.Default
	}
	value := func(k string) string { return cmp.Or(caddy.Spec.Values[k].Literal, defaults[k]) }
	provider, zone := value("CADDY_DNS_PROVIDER"), value("DNS_ZONE")
	if value("DNS_RECORDS") != "on" || provider == "" || provider == "none" {
		manual(caddy.Metadata.Name+" doesn't keep DNS records (its \"Create the sites' DNS records\" is off), so NepFleet didn't make it; delete it by hand if it points here", names...)
		return
	}
	if !slices.Contains(dnsrec.Providers, provider) {
		manual("NepFleet can't delete records at "+provider+"; delete it by hand", names...)
		return
	}
	// Only now, when records would be deleted: it renders every stack of
	// the other hosts.
	t := &dnsTarget{caddy: caddy, provider: provider, zone: zone}
	for _, n := range e.notServedElsewhere(p, all, target, names) {
		if strings.HasSuffix(n, "."+zone) {
			t.names = append(t.names, n)
		} else {
			manual(fmt.Sprintf("not under %s, the zone %s keeps records in", zone, caddy.Metadata.Name), n)
		}
	}
	if len(t.names) > 0 {
		r.dns = t
		p.DNS = t.names
		p.DNSProvider = provider
	}
}

// notServedElsewhere are the names that no stack on another host serves,
// by its files as the repository renders them. Two hosts behind one public
// address share the records of a name both serve, so removing it from one
// mustn't delete them. A stack that can't be rendered might serve any of
// them: they are left to be checked by hand then.
func (e *env) notServedElsewhere(p *api.RemovalPlan, all []*fleet.Stack, target string, names []string) []string {
	if len(names) == 0 {
		return nil
	}
	claimed := map[string]string{}
	var unknown []string
	for _, o := range all {
		host := e.targetHost(o.Spec.Target)
		if host == e.targetHost(target) {
			continue
		}
		pr, err := e.prepare(o)
		if err != nil {
			unknown = append(unknown, o.Metadata.Name+" on "+host)
			continue
		}
		for _, n := range siteNames(pr.out.Files[render.ComposeFile], render.EnvValues(pr.out.Files[render.EnvFile])) {
			if _, ok := claimed[n]; !ok {
				claimed[n] = o.Metadata.Name + " on " + host
			}
		}
	}
	var own []string
	for _, n := range names {
		switch other, ok := claimed[n]; {
		case ok:
			p.DNSManual = append(p.DNSManual, fmt.Sprintf("%s: also a site of %s, so its record stays", n, other))
		case len(unknown) > 0:
			p.DNSManual = append(p.DNSManual, fmt.Sprintf("%s: %s can't be rendered, so it may serve this name too; delete the record by hand if nothing else uses it", n, strings.Join(unknown, ", ")))
		default:
			own = append(own, n)
		}
	}
	return own
}

// removalSteps are what the removal does with the defaults: a backup when
// one is due, the data kept.
func removalSteps(r *removal, p *api.RemovalPlan) []string {
	var steps []string
	if p.Backup {
		var vols []string
		for _, v := range p.Volumes {
			if v.Backup {
				vols = append(vols, v.Name)
			}
		}
		steps = append(steps, fmt.Sprintf("stop the stack and back up its volumes (%s) to %s", strings.Join(vols, ", "), p.BackupFolder))
	}
	switch {
	case p.Mode == "swarm":
		steps = append(steps, "remove its services and networks (docker stack rm)")
	case len(p.Containers) > 0 || r.stack != nil:
		steps = append(steps, "remove its containers and networks (docker compose down)")
	}
	switch {
	case r.stack == nil:
	case r.inGit:
		steps = append(steps, fmt.Sprintf("remove %s in one commit, chore(%s): remove the stack (history keeps it)", p.Directory, p.Stack))
	default:
		steps = append(steps, "delete "+p.Directory+" (the fleet isn't a git repository: nothing keeps it)")
	}
	if len(p.Volumes) > 0 {
		var names, unsaved []string
		for _, v := range p.Volumes {
			names = append(names, v.Name)
			if !v.Backup {
				unsaved = append(unsaved, v.Name)
			}
		}
		text := "keep its volumes, the data: " + strings.Join(names, ", ")
		if p.Backup && len(unsaved) > 0 {
			text += " (not in the backup: " + strings.Join(unsaved, ", ") + ")"
		}
		steps = append(steps, text)
	}
	if len(p.WorkData) > 0 {
		steps = append(steps, fmt.Sprintf("keep what its folders hold in %s, data too: %s (not in the backup)", p.WorkDir, strings.Join(p.WorkData, ", ")))
	}
	if r.dns != nil {
		steps = append(steps, fmt.Sprintf("delete the A and AAAA records of %s at %s where they point at this host alone", strings.Join(p.DNS, ", "), p.DNSProvider))
	}
	if len(p.Monitors) > 0 {
		steps = append(steps, "check that AutoKuma deleted the monitors "+strings.Join(p.Monitors, ", "))
	}
	if len(p.Tokens) > 0 {
		steps = append(steps, "revoke its API tokens: "+strings.Join(p.Tokens, ", "))
	}
	if p.SignOnClient != "" {
		steps = append(steps, "delete its sign-on client "+p.SignOnClient)
	}
	if len(r.managed) > 0 {
		steps = append(steps, "delete its rendered files (compose.yaml, .env, …) in "+p.WorkDir)
	}
	return steps
}

// removeOptions are what a removal was asked to do.
type removeOptions struct {
	backup, deleteData, force bool
	// cleanup finishes an earlier removal: the stack is gone from the fleet.
	cleanup bool
	// check, if set, sees the plan before anything happens (the API's
	// reviewed plan ID).
	check func(api.RemovalPlan) error
	who   committer
}

// runRemoval removes a stack as planned (or, with cleanup, what an earlier
// removal left), writing progress to log, and reports what it did, also
// when it fails partway.
func runRemoval(ctx context.Context, c common, name string, o removeOptions, log io.Writer) (api.RemovalReport, error) {
	rep := api.RemovalReport{Removed: []string{}, Kept: []string{}, Warnings: []string{}}
	e, err := c.open()
	if err != nil {
		return rep, err
	}
	if !removeName.MatchString(name) {
		return rep, api.ErrNotFound
	}
	release, err := lockStack(e.stateDir, name)
	if err != nil {
		return rep, err
	}
	defer release()
	var r *removal
	if o.cleanup {
		r, err = e.planLeftovers(ctx, name)
	} else {
		r, err = e.planRemoval(ctx, name)
	}
	if err != nil {
		return rep, err
	}
	p := r.plan
	if err := checkRemoval(p, o); err != nil {
		return rep, err
	}
	if o.check != nil {
		if err := o.check(p); err != nil {
			return rep, err
		}
	}
	rep.Warnings = append(rep.Warnings, p.Warnings...)
	backup := o.backup && p.Backup
	down := r.stack != nil || len(p.Containers) > 0
	kumas, _ := e.kumas()
	checkMonitors := len(r.refs) > 0 && len(kumas) > 0
	steps := 1 // clean up
	for _, more := range []bool{backup, backup, down, r.stack != nil, o.deleteData && (len(p.Volumes) > 0 || len(p.WorkData) > 0), r.dns != nil, checkMonitors} {
		if more {
			steps++
		}
	}
	step := 0
	next := func(text string) {
		step++
		fmt.Fprintf(log, "%s: step %d/%d: %s\n", name, step, steps, text)
	}
	compose := []string{"compose", "--project-name", name}
	fmt.Fprintf(log, "Remove %s\n", name)

	if backup {
		next("stop the stack")
		if len(p.Containers) > 0 {
			if err := removalDocker(ctx, p.WorkDir, log, append(compose, "stop")...); err != nil {
				return rep, fmt.Errorf("stopping %s: %w", name, err)
			}
		}
		var vols []string
		for _, v := range p.Volumes {
			if v.Backup {
				vols = append(vols, v.Name)
			}
		}
		next("back up " + strings.Join(vols, ", "))
		archive, err := removalBackup(ctx, e.fleet.Spec.Secrets.Age, vols, p.BackupFolder, name, log)
		if err != nil {
			if len(p.Containers) > 0 {
				_ = removalDocker(context.WithoutCancel(ctx), p.WorkDir, log, append(compose, "start")...)
			}
			return rep, fmt.Errorf("backing up %s, so nothing was removed (it runs again): %w", name, err)
		}
		rep.Backup = archive
		fmt.Fprintf(log, "%s: backup in %s\n", name, archive)
	}

	if down {
		next("remove the containers and networks")
		if err := composeDown(ctx, name, p, log); err != nil {
			return rep, fmt.Errorf("removing the containers of %s: %w", name, err)
		}
		if len(p.Containers) > 0 {
			rep.Removed = append(rep.Removed, "containers: "+strings.Join(p.Containers, ", "))
		}
	}

	if r.stack != nil {
		next("remove " + p.Directory)
		commit, err := removeStackDir(e.fleet.Dir, r.stack, r.inGit, o.who)
		if err != nil {
			return rep, fmt.Errorf("the containers of %s are removed, but its directory stays: %w", name, err)
		}
		rep.Commit = commit
		if commit != "" {
			rep.Removed = append(rep.Removed, fmt.Sprintf("%s, in commit %s (history keeps it: nepfleet rollback %s)", p.Directory, commit[:min(12, len(commit))], name))
		} else {
			rep.Removed = append(rep.Removed, p.Directory)
			rep.Warnings = append(rep.Warnings, "the fleet isn't a git repository: nothing keeps the stack's files")
		}
	}
	err = e.finishRemoval(ctx, r, o, kumas, checkMonitors, next, &rep, log)
	printRemovalReport(log, name, rep)
	return rep, err
}

// composeDown removes a stack's containers and networks: with its compose
// file when it ran here, else by the project's labels from an empty folder,
// so no compose file lying around is read. External networks such as the
// ingress stay either way.
func composeDown(ctx context.Context, name string, p api.RemovalPlan, log io.Writer) error {
	if p.Mode == "swarm" {
		if len(p.Containers) == 0 {
			return nil
		}
		return removalDocker(ctx, p.WorkDir, log, "stack", "rm", name)
	}
	args := []string{"compose", "--project-name", name}
	file := filepath.Join(p.WorkDir, render.ComposeFile)
	if _, err := os.Stat(file); err == nil {
		args = append(args, "--project-directory", p.WorkDir, "--file", file)
		if _, err := os.Stat(filepath.Join(p.WorkDir, render.EnvFile)); err == nil {
			args = append(args, "--env-file", filepath.Join(p.WorkDir, render.EnvFile))
		}
		return removalDocker(ctx, p.WorkDir, log, append(args, "down", "--remove-orphans")...)
	}
	empty, err := os.MkdirTemp("", "nepfleet-remove-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(empty) }()
	return removalDocker(ctx, empty, log, append(args, "down", "--remove-orphans")...)
}

// finishRemoval is what follows the commit: data when asked, DNS records,
// monitors, tokens, the sign-on client and the rendered files. Nothing here
// stops the others; what fails is in the report, and --cleanup tries again.
func (e *env) finishRemoval(ctx context.Context, r *removal, o removeOptions, kumas []kumaInstance, checkMonitors bool, next func(string), rep *api.RemovalReport, log io.Writer) error {
	p := r.plan
	var errs []error
	if o.deleteData && (len(p.Volumes) > 0 || len(p.WorkData) > 0) {
		next("delete the data")
		for _, v := range p.Volumes {
			if err := removalDocker(ctx, p.WorkDir, log, "volume", "rm", v.Name); err != nil {
				errs = append(errs, fmt.Errorf("deleting volume %s: %w", v.Name, err))
				rep.Kept = append(rep.Kept, "volume "+v.Name+": deleting it failed")
				continue
			}
			rep.Removed = append(rep.Removed, "volume "+v.Name)
		}
		if len(p.WorkData) > 0 {
			if err := deleteWorkDir(ctx, p.WorkDir, log); err != nil {
				errs = append(errs, fmt.Errorf("deleting %s: %w", p.WorkDir, err))
				rep.Kept = append(rep.Kept, fmt.Sprintf("files in %s: deleting them failed", p.WorkDir))
			} else {
				rep.Removed = append(rep.Removed, fmt.Sprintf("files in %s: %s", p.WorkDir, strings.Join(p.WorkData, ", ")))
			}
		}
	} else {
		if len(p.Volumes) > 0 {
			var names []string
			for _, v := range p.Volumes {
				names = append(names, v.Name)
			}
			rep.Kept = append(rep.Kept, fmt.Sprintf("volumes %s, the data (to delete it: docker volume rm %s)", strings.Join(names, ", "), strings.Join(names, " ")))
		}
		if len(p.WorkData) > 0 {
			rep.Kept = append(rep.Kept, fmt.Sprintf("files in %s, data too: %s (not in the backup; to delete them: nepfleet remove --cleanup --delete-data %s)", p.WorkDir, strings.Join(p.WorkData, ", "), r.name))
		}
	}

	if r.dns != nil {
		next("delete the DNS records")
		removed, kept, err := e.removeDNS(ctx, r.dns)
		rep.Removed = append(rep.Removed, removed...)
		rep.Kept = append(rep.Kept, kept...)
		if err != nil {
			rep.Warnings = append(rep.Warnings, "DNS: "+err.Error()+" (nepfleet remove --cleanup "+r.name+" tries again)")
		}
	}
	for _, m := range p.DNSManual {
		rep.Kept = append(rep.Kept, "DNS "+m)
	}

	switch {
	case checkMonitors:
		next("check the Uptime Kuma monitors")
		left, err := monitorsLeft(ctx, kumas, r.refs, monitorWait)
		switch {
		case err != nil:
			rep.Warnings = append(rep.Warnings, "Uptime Kuma: "+err.Error()+"; check that the monitors "+strings.Join(p.Monitors, ", ")+" are gone")
		case len(left) > 0:
			for _, m := range left {
				rep.Kept = append(rep.Kept, "monitor "+m+": AutoKuma didn't delete it; delete it in Uptime Kuma")
			}
		default:
			rep.Removed = append(rep.Removed, "Uptime Kuma monitors (by AutoKuma): "+strings.Join(p.Monitors, ", "))
		}
	case len(r.refs) > 0:
		rep.Warnings = append(rep.Warnings, "no Uptime Kuma to check here: the monitors "+strings.Join(p.Monitors, ", ")+" go when AutoKuma sees the containers gone")
	}

	next("revoke its tokens and clean up")
	store := tokenStore(e.stateDir)
	for _, t := range r.tokens {
		if err := store.Revoke(t.ID); err != nil {
			errs = append(errs, fmt.Errorf("revoking token %s: %w", t.Name, err))
			continue
		}
		rep.Removed = append(rep.Removed, "API token "+t.Name)
	}
	if so := r.signOn; so != nil {
		switch removed, err := e.removeSignOn(ctx, so); {
		case err != nil:
			rep.Warnings = append(rep.Warnings, fmt.Sprintf("sign-on client %s: %v; delete it in %s", so.client.ID, err, so.stack.Metadata.Name))
		case removed:
			rep.Removed = append(rep.Removed, "sign-on client "+p.SignOnClient)
		default:
			rep.Kept = append(rep.Kept, "sign-on client "+p.SignOnClient+": NepFleet didn't make it, or it was changed by hand")
		}
	}
	if len(r.managed) > 0 || dirExists(p.WorkDir) {
		if err := cleanWorkDir(p.WorkDir, r.managed); err != nil {
			errs = append(errs, fmt.Errorf("deleting the rendered files: %w", err))
		} else if len(r.managed) > 0 {
			rep.Removed = append(rep.Removed, "rendered files in "+p.WorkDir)
		}
	}
	return errors.Join(errs...)
}

func dirExists(dir string) bool {
	st, err := os.Stat(dir)
	return err == nil && st.IsDir()
}

// cleanWorkDir deletes the rendered files of a working directory and
// NepFleet's own metadata, then the folders that are empty after that.
// Anything else stays: it is the stack's data.
func cleanWorkDir(dir string, managed []string) error {
	if err := notSymlink(dir); errors.Is(err, os.ErrNotExist) {
		return nil // gone with the data already
	} else if err != nil {
		return err
	}
	// Through a root at the directory: a container may have swapped a path in
	// a bind-mounted folder for a symbolic link, and nothing outside may go.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	var errs []error
	for _, f := range managed {
		if !filepath.IsLocal(f) {
			continue
		}
		if err := root.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	if err := root.RemoveAll(".nepfleet"); err != nil {
		errs = append(errs, err)
	}
	var dirs []string
	_ = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() && p != "." {
			dirs = append(dirs, p)
		}
		return nil
	})
	// Deepest first; a folder that isn't empty stays.
	slices.SortFunc(dirs, func(a, b string) int { return len(b) - len(a) })
	for _, d := range dirs {
		_ = root.Remove(d)
	}
	_ = root.Close()
	_ = os.Remove(dir)
	return errors.Join(errs...)
}

// deleteWorkDir deletes a working directory with everything in it. Files a
// container wrote may belong to another user: what this process can't
// delete, a helper container deletes.
func deleteWorkDir(ctx context.Context, dir string, log io.Writer) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if err := notSymlink(dir); err != nil {
		return err
	}
	if err := removeAllIn(dir); err == nil {
		return nil
	}
	// --mount, not -v: it never creates a missing source, and a path with a
	// colon can't be misread.
	if err := removalDocker(ctx, filepath.Dir(dir), log, "run", "--rm", "--network", "none", "--mount", "type=bind,src="+dir+",dst=/w", snapshot.HelperImage,
		"find", "/w", "-mindepth", "1", "-delete"); err != nil {
		return err
	}
	return removeAllIn(dir)
}

// removeAllIn deletes dir with everything in it, through a root at its
// parent: links inside are deleted, never followed.
func removeAllIn(dir string) error {
	root, err := os.OpenRoot(filepath.Dir(dir))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer func() { _ = root.Close() }()
	return root.RemoveAll(filepath.Base(dir))
}

// notSymlink refuses a working directory that is a symbolic link: what it
// points to isn't NepFleet's to delete.
func notSymlink(dir string) error {
	st, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symbolic link, so nothing in it is deleted; check where it points", dir)
	}
	return nil
}

// checkRemoval refuses what the plan refuses, and what can't be done as asked.
func checkRemoval(p api.RemovalPlan, o removeOptions) error {
	switch {
	case len(p.Refused) > 0:
		return api.RefusedError{Reason: strings.Join(p.Refused, "; ")}
	case len(p.Blocked) > 0 && !o.force:
		return api.RefusedError{Reason: strings.Join(p.Blocked, "; ") + " (force removes it anyway)"}
	case o.backup && p.Backup && p.BackupUnavailable != "":
		return api.RefusedError{Reason: "no backup can be taken: " + p.BackupUnavailable + "; remove it without a backup to go on"}
	case o.deleteData && p.Mode == "swarm" && len(p.Volumes) > 0:
		return api.RefusedError{Reason: "a swarm stack's volumes are on its nodes: delete them there after the removal"}
	}
	return nil
}

// removeStackDir removes the stack's directory: in one commit of only it in
// a git repository (git rm), else from the disk. On a failed commit the
// directory is back as it was.
func removeStackDir(dir string, s *fleet.Stack, inGit bool, who committer) (string, error) {
	rel := relTo(dir, s.Dir)
	if !inGit {
		return "", os.RemoveAll(s.Dir)
	}
	if _, err := gitOut(dir, "rm", "-r", "-q", "--", rel); err != nil {
		return "", err
	}
	if err := who.commit(dir, fmt.Sprintf("chore(%s): remove the stack", s.Metadata.Name), rel); err != nil {
		_, _ = gitOut(dir, "reset", "-q", "HEAD", "--", rel)
		_, _ = gitOut(dir, "checkout", "-q", "HEAD", "--", rel)
		return "", err
	}
	// What git doesn't track (ignored files, named in the plan) would leave
	// a stack directory without stack.yaml behind.
	_ = os.RemoveAll(s.Dir)
	head, err := gitOut(dir, "rev-parse", "HEAD")
	return strings.TrimSpace(head), err
}

// removeDNS deletes the records of the stack's names that point at this host
// alone, through Caddy's DNS provider and token.
func (e *env) removeDNS(ctx context.Context, t *dnsTarget) (removed, kept []string, err error) {
	keepAll := func(why string) []string {
		var out []string
		for _, n := range t.names {
			out = append(out, "DNS "+n+": "+why)
		}
		return out
	}
	sec, err := e.store.Load(filepath.Join(t.caddy.Dir, fleet.SecretsFile))
	if err != nil {
		return nil, keepAll("check and delete it by hand"), fmt.Errorf("%s's DNS token can't be read: %w", t.caddy.Metadata.Name, err)
	}
	p, err := newDNSProvider(t.provider, sec["DNS_API_TOKEN"])
	if err != nil {
		return nil, keepAll("check and delete it by hand"), err
	}
	ours, err := publicAddresses(ctx)
	if err != nil {
		return nil, keepAll("check and delete it by hand if it points here"), err
	}
	names, served, warn := stillServed(ctx, t)
	for _, n := range served {
		kept = append(kept, "DNS "+n+": Caddy still serves it, from outside this stack (a hand-written site, or a container NepFleet didn't label), so its record stays")
	}
	if warn != "" {
		kept = append(kept, warn)
	}
	if len(names) == 0 {
		return nil, kept, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	res, err := dnsrec.Prune(ctx, p, t.zone, names, ours)
	for _, d := range res.Deleted {
		removed = append(removed, "DNS "+d+" at "+t.provider)
	}
	for _, k := range res.Kept {
		kept = append(kept, "DNS "+k)
	}
	return removed, kept, err
}

// stillServed waits up to caddyWait for the fleet's Caddy to stop serving
// t's names, and splits them into those whose records may go and those
// Caddy still serves. If Caddy can't be asked, every name may go, as before
// this check, and warn says so.
func stillServed(ctx context.Context, t *dnsTarget) (gone, served []string, warn string) {
	deadline := time.Now().Add(caddyWait)
	for {
		actx, cancel := context.WithTimeout(ctx, 30*time.Second)
		sites, err := caddySites(actx, t.caddy)
		cancel()
		if err != nil {
			return t.names, nil, fmt.Sprintf("DNS: %s couldn't be asked which sites it still serves (%v), so the records were deleted without that check", t.caddy.Metadata.Name, err)
		}
		gone, served = nil, nil
		for _, n := range t.names {
			if sites[strings.ToLower(n)] {
				served = append(served, n)
			} else {
				gone = append(gone, n)
			}
		}
		if len(served) == 0 || !time.Now().Before(deadline) {
			return gone, served, ""
		}
		select {
		case <-ctx.Done():
			return gone, served, ""
		case <-time.After(caddyEvery):
		}
	}
}

// removeSignOn deletes the stack's client in the fleet's identity provider,
// if NepFleet made it.
func (e *env) removeSignOn(ctx context.Context, so *signOnPlanned) (bool, error) {
	sec, err := e.store.Load(filepath.Join(so.stack.Dir, fleet.SecretsFile))
	if err != nil {
		return false, err
	}
	pr, err := providers[so.stack.Spec.Template.Name](so.issuer, sec)
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	return pr.Remove(ctx, so.client)
}

// monitorsLeft waits up to wait for AutoKuma to delete the monitors of refs
// in every Kuma, and names those still there. They are found as for
// maintenance windows (kuma.Match): by NepFleet's tag, else by a name only
// one untagged monitor has; an ambiguous one isn't waited for.
func monitorsLeft(ctx context.Context, kumas []kumaInstance, refs []kuma.MonitorRef, wait time.Duration) ([]string, error) {
	deadline := time.Now().Add(wait)
	for {
		var left []string
		var errs []error
		for _, k := range kumas {
			lctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			c, err := kuma.Login(lctx, k.URL, k.Username, k.password, nil)
			if err != nil {
				cancel()
				errs = append(errs, fmt.Errorf("%s: %w", k.Name, err))
				continue
			}
			ms, err := c.Monitors(lctx)
			c.Close()
			cancel()
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", k.Name, err))
				continue
			}
			ids, _ := kuma.Match(ms, refs)
			for _, m := range ms {
				if slices.Contains(ids, m.ID) {
					left = append(left, m.Name+" in "+k.Name)
				}
			}
		}
		if len(errs) == len(kumas) {
			return nil, errors.Join(errs...)
		}
		if len(left) == 0 || !time.Now().Before(deadline) {
			return left, nil
		}
		select {
		case <-ctx.Done():
			return left, nil
		case <-time.After(monitorEvery):
		}
	}
}

// dockerIn runs docker in dir.
func dockerIn(ctx context.Context, dir string, out io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, "docker", args...) //nolint:gosec // fixed commands; names are validated, never run through a shell
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, out, out
	return cmd.Run()
}

func printRemovalPlan(w io.Writer, p api.RemovalPlan) {
	fmt.Fprintf(w, "\nRemove %s (%s)\n", p.Stack, p.Mode)
	for i, s := range p.Steps {
		fmt.Fprintf(w, "  %d. %s\n", i+1, s)
	}
	for _, m := range p.DNSManual {
		fmt.Fprintf(w, "  DNS, by hand: %s\n", m)
	}
	if p.BackupUnavailable != "" {
		fmt.Fprintf(w, "  no backup: %s\n", p.BackupUnavailable)
	}
	for _, x := range p.Warnings {
		fmt.Fprintf(w, "  ⚠ %s\n", x)
	}
	for _, b := range p.Blocked {
		fmt.Fprintf(w, "  ⚠ %s (--force removes it anyway)\n", b)
	}
	for _, r := range p.Refused {
		fmt.Fprintf(w, "  ✗ %s\n", r)
	}
}

func printRemovalReport(w io.Writer, name string, rep api.RemovalReport) {
	fmt.Fprintf(w, "%s: removed\n", name)
	for _, r := range rep.Removed {
		fmt.Fprintf(w, "  - %s\n", r)
	}
	if rep.Backup != "" {
		fmt.Fprintf(w, "  backup: %s (after a rollback: nepfleet restore %s --archive %s)\n", rep.Backup, name, rep.Backup)
	}
	for _, k := range rep.Kept {
		fmt.Fprintf(w, "  kept: %s\n", k)
	}
	for _, x := range rep.Warnings {
		fmt.Fprintf(w, "  ⚠ %s\n", x)
	}
}

// cmdRemove is nepfleet remove <stack>.
func cmdRemove(args []string, stdout, stderr io.Writer) error {
	var c common
	fs := flag.NewFlagSet("remove", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c.register(fs)
	noBackup := fs.Bool("no-backup", false, "do not back up the volumes first")
	deleteData := fs.Bool("delete-data", false, "delete the data too: volumes, and what the working directory holds (needs the stack's name typed, or --confirm)")
	force := fs.Bool("force", false, "remove a system stack other stacks need (Caddy with sites, Uptime Kuma with monitors)")
	cleanup := fs.Bool("cleanup", false, "finish an earlier removal of a stack the fleet no longer has: containers, DNS records, tokens, working files")
	yes := fs.Bool("yes", false, "do not ask (deleting the data still needs --confirm)")
	confirm := fs.String("confirm", "", "the stack's name, to confirm without asking")
	planOnly := fs.Bool("plan", false, "only show what the removal would do")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: nepfleet remove <stack> [--no-backup] [--delete-data] [--force] [--cleanup] [--yes | --confirm <stack>] [--plan]")
	}
	name := pos[0]
	if !removeName.MatchString(name) {
		return fmt.Errorf("%q is not a stack name", name)
	}
	e, err := c.open()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var r *removal
	if *cleanup {
		r, err = e.planLeftovers(ctx, name)
	} else {
		r, err = e.planRemoval(ctx, name)
	}
	if errors.Is(err, api.ErrNotFound) {
		return fmt.Errorf("no stack %q (to finish an earlier removal: nepfleet remove --cleanup %s)", name, name)
	} else if err != nil {
		return err
	}
	printRemovalPlan(stdout, r.plan)
	o := removeOptions{backup: !*noBackup, deleteData: *deleteData, force: *force, cleanup: *cleanup, who: cliCommitter(e.fleet.Dir)}
	if err := checkRemoval(r.plan, o); err != nil {
		return err
	}
	if *planOnly {
		return nil
	}
	if *deleteData {
		fmt.Fprintf(stdout, "  ⚠ the data is deleted too: %d volume(s)", len(r.plan.Volumes))
		if len(r.plan.WorkData) > 0 {
			fmt.Fprintf(stdout, ", and %s in %s", strings.Join(r.plan.WorkData, ", "), r.plan.WorkDir)
		}
		fmt.Fprintln(stdout)
	}
	switch {
	case *confirm == name:
	case *confirm != "":
		return fmt.Errorf("--confirm %s is not the stack's name", *confirm)
	case *yes && !*deleteData:
	case *deleteData && !ask(stdout, fmt.Sprintf("Type %s to remove it and delete its data: ", name), name):
		return errors.New("not confirmed (deleting the data needs --confirm " + name + ")")
	case !*deleteData && !ask(stdout, fmt.Sprintf("Type %s to remove it: ", name), name):
		return errors.New("not confirmed (use --yes)")
	}
	// What was shown is what runs: a change in between asks again.
	o.check = func(p api.RemovalPlan) error {
		if p.ID != r.plan.ID {
			return errors.New("the stack changed since the plan was shown; run nepfleet remove again")
		}
		return nil
	}
	_, err = runRemoval(ctx, c, name, o, stdout)
	return err
}

// startRemoval checks a removal request over the API at once and returns
// the removal to run as a job, holding the API lock as apply does. ctx ends
// only when serve is told to abort.
func startRemoval(ctx context.Context, c common, stack string, req api.RemoveRequest, by string) (api.RemoveFunc, error) {
	if !apiMu.TryLock() {
		return nil, api.ErrBusy
	}
	handedOver := false
	defer func() {
		if !handedOver {
			apiMu.Unlock()
		}
	}()
	o := removeOptions{backup: !req.SkipBackup, deleteData: req.DeleteData, force: req.Force, who: committer{author: apiAuthor(by)},
		check: func(p api.RemovalPlan) error {
			if p.ID != req.Plan {
				return api.ErrPlanChanged
			}
			return nil
		}}
	e, err := c.open()
	if err != nil {
		return nil, err
	}
	r, err := e.planRemoval(ctx, stack)
	if err != nil {
		return nil, err
	}
	if err := o.check(r.plan); err != nil {
		return nil, err
	}
	if err := checkRemoval(r.plan, o); err != nil {
		return nil, err
	}
	handedOver = true
	return func(log io.Writer) (api.RemovalReport, error) {
		defer apiMu.Unlock()
		fmt.Fprintf(log, "remove %s, requested by %s over the API\n", stack, by)
		return runRemoval(ctx, c, stack, o, log)
	}, nil
}

// removalPlanAPI is GET /api/v1/stacks/{name}/removal.
func removalPlanAPI(ctx context.Context, c common, stack string) (api.RemovalPlan, error) {
	if !apiMu.TryLock() {
		return api.RemovalPlan{}, api.ErrBusy
	}
	defer apiMu.Unlock()
	e, err := c.open()
	if err != nil {
		return api.RemovalPlan{}, err
	}
	r, err := e.planRemoval(ctx, stack)
	if err != nil {
		return api.RemovalPlan{}, err
	}
	return r.plan, nil
}
