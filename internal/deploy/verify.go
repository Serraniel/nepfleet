// SPDX-License-Identifier: AGPL-3.0-or-later

package deploy

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/Serraniel/nepfleet/internal/render"
)

// Finding is one difference between what the fleet repository says and what
// Docker runs. Detail names what differs, never a value: an environment
// variable may hold a secret.
type Finding struct {
	Service string `json:"service,omitempty"`
	Kind    string `json:"kind"`
	Detail  string `json:"detail"`
	// Repair: Repair puts it right. Not everything that differs is wrong:
	// see Repair.
	Repair bool `json:"-"`
}

// Finding kinds.
const (
	FindingMissing = "missing" // the stack or a service doesn't exist
	FindingExtra   = "extra"   // it exists, but the repository doesn't have it
	FindingImage   = "image"   // another image than lock.yaml pins
	FindingConfig  = "config"  // environment, labels, networks, volumes, ports, …
	FindingFile    = "file"    // a rendered file differs from the one in place
	FindingHealth  = "health"  // down, unhealthy, or restarting too often
	// FindingIntegration is a route, monitor or dashboard tile that the
	// labels ask for and the service reading them doesn't have.
	FindingIntegration = "integration"
)

// VerifyOptions tune Verify.
type VerifyOptions struct {
	// MaxRestarts is how often a container may have restarted since it was
	// created; 0 is none.
	MaxRestarts int
}

// wantService is the part of a service in docker compose config's output
// that Verify compares.
type wantService struct {
	Image       string             `yaml:"image"`
	Environment map[string]*string `yaml:"environment"`
	Labels      map[string]string  `yaml:"labels"`
	Networks    map[string]any     `yaml:"networks"`
	NetworkMode string             `yaml:"network_mode"`
	Restart     string             `yaml:"restart"`
	Scale       *int               `yaml:"scale"`
	Volumes     []struct {
		Type   string `yaml:"type"`
		Source string `yaml:"source"`
		Target string `yaml:"target"`
	} `yaml:"volumes"`
	Ports []struct {
		Target    int    `yaml:"target"`
		Published string `yaml:"published"`
		Protocol  string `yaml:"protocol"`
	} `yaml:"ports"`
	DependsOn yaml.Node `yaml:"depends_on"` // a list for swarm
	Deploy    struct {
		Labels   map[string]string `yaml:"labels"`
		Mode     string            `yaml:"mode"`
		Replicas *int              `yaml:"replicas"`
	} `yaml:"deploy"`
}

func (s wantService) replicas() int {
	switch {
	case s.Deploy.Replicas != nil:
		return *s.Deploy.Replicas
	case s.Scale != nil:
		return *s.Scale
	}
	return 1
}

type wantConfig struct {
	Services map[string]wantService `yaml:"services"`
	Networks map[string]struct {
		Name string `yaml:"name"`
	} `yaml:"networks"`
	Volumes map[string]struct {
		Name string `yaml:"name"`
	} `yaml:"volumes"`
}

func parseWant(raw []byte) (*wantConfig, error) {
	var c wantConfig
	if err := yaml.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("reading the compose config: %w", err)
	}
	// compose config writes $ as $$, so its output can be interpolated again.
	plain := func(m map[string]string) {
		for k, v := range m {
			m[k] = strings.ReplaceAll(v, "$$", "$")
		}
	}
	for _, s := range c.Services {
		plain(s.Labels)
		plain(s.Deploy.Labels)
		for k, v := range s.Environment {
			if v != nil {
				p := strings.ReplaceAll(*v, "$$", "$")
				s.Environment[k] = &p
			}
		}
	}
	return &c, nil
}

// runOnce reports the services meant to exit (see runOnceServices).
func (c *wantConfig) runOnce() map[string]bool {
	once := map[string]bool{}
	for name, s := range c.Services {
		if s.Restart == "no" {
			once[name] = true
		}
		var deps map[string]struct {
			Condition string `yaml:"condition"`
		}
		if s.DependsOn.Kind == yaml.MappingNode && s.DependsOn.Decode(&deps) == nil {
			for dep, d := range deps {
				if d.Condition == "service_completed_successfully" {
					once[dep] = true
				}
			}
		}
	}
	return once
}

// networkNames are the real names of the networks service s is on.
func (c *wantConfig) networkNames(s wantService) []string {
	var out []string
	for n := range s.Networks {
		out = append(out, cmp.Or(c.Networks[n].Name, n))
	}
	slices.Sort(out)
	return out
}

// mounts maps each target of service s to the volume it holds, "" for a bind
// mount or an anonymous volume.
func (c *wantConfig) mounts(s wantService) map[string]string {
	out := map[string]string{}
	for _, v := range s.Volumes {
		switch v.Type {
		case "volume":
			out[filepath.Clean(v.Target)] = cmp.Or(c.Volumes[v.Source].Name, v.Source)
		case "bind":
			out[filepath.Clean(v.Target)] = ""
		}
	}
	return out
}

// Verify compares the rendered stack with what Docker runs. Unlike PlanStack
// it doesn't take the last apply's files or manifest for the state of the
// stack: a container removed, replaced or changed since shows up here. It
// only reads. dir is the stack's working directory, which relative paths in
// the compose file refer to. labels are what each service's labels should be,
// where Caddy, Homepage and AutoKuma read them.
func Verify(ctx context.Context, r Runner, stack, mode, dir string, out *render.Output, pins map[string]string, o VerifyOptions) (found []Finding, labels map[string]map[string]string, err error) {
	want, hashes, err := wanted(ctx, r, stack, mode, dir, out, pins)
	if err != nil {
		return nil, nil, err
	}
	labels = map[string]map[string]string{}
	for name, s := range want.Services {
		labels[name] = s.Labels
		if mode == "swarm" {
			labels[name] = s.Deploy.Labels
		}
	}
	if mode == "swarm" {
		found, err = verifySwarm(ctx, r, stack, want)
	} else {
		found, err = verifyCompose(ctx, r, stack, want, hashes, pins, o)
	}
	return found, labels, err
}

// wanted is the rendered stack as compose reads it, with compose's hash of
// each service (not for swarm).
func wanted(ctx context.Context, r Runner, stack, mode, dir string, out *render.Output, pins map[string]string) (*wantConfig, map[string]string, error) {
	tmp, err := os.MkdirTemp("", "nepfleet-verify-")
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = os.RemoveAll(tmp) }() // 0700: rendered env files hold secrets
	if err := writeFiles(tmp, out.Files, nil); err != nil {
		return nil, nil, err
	}
	config := func(args ...string) ([]byte, error) {
		return r.Run(ctx, tmp, append([]string{"compose", "--project-name", stack, "--project-directory", dir,
			"--file", filepath.Join(tmp, render.ComposeFile), "--env-file", filepath.Join(tmp, render.EnvFile), "config"}, args...)...)
	}
	raw, err := config("--format", "yaml")
	if err != nil {
		return nil, nil, err
	}
	if mode == "swarm" {
		if raw, _, err = swarmConfig(raw, stack, pins); err != nil {
			return nil, nil, err
		}
		want, err := parseWant(raw)
		return want, nil, err
	}
	want, err := parseWant(raw)
	if err != nil {
		return nil, nil, err
	}
	rawHashes, err := config("--hash", "*")
	if err != nil {
		return nil, nil, err
	}
	return want, parseHashes(rawHashes), nil
}

// haveContainer is the part of docker inspect's output that Verify compares.
type haveContainer struct {
	Image        string
	RestartCount int
	State        struct {
		Status   string
		ExitCode int
		Health   *struct{ Status string }
	}
	Config struct {
		Env    []string
		Labels map[string]string
	}
	HostConfig struct {
		PortBindings map[string][]struct{ HostPort string }
	}
	Mounts []struct {
		Type, Name, Destination string
	}
	NetworkSettings struct {
		Networks map[string]any
	}
}

func verifyCompose(ctx context.Context, r Runner, stack string, want *wantConfig, hashes, pins map[string]string, o VerifyOptions) ([]Finding, error) {
	ids, err := r.Run(ctx, "", "ps", "--all", "--quiet", "--no-trunc", "--filter", "label=com.docker.compose.project="+stack)
	if err != nil {
		return nil, err
	}
	var all []haveContainer
	if f := strings.Fields(string(ids)); len(f) > 0 {
		raw, err := r.Run(ctx, "", append([]string{"inspect", "--type", "container"}, f...)...)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &all); err != nil {
			return nil, fmt.Errorf("reading docker inspect: %w", err)
		}
	}
	have := map[string][]haveContainer{}
	for _, c := range all {
		if c.Config.Labels["com.docker.compose.oneoff"] == "True" {
			continue // docker compose run
		}
		svc := c.Config.Labels["com.docker.compose.service"]
		have[svc] = append(have[svc], c)
	}
	if len(have) == 0 {
		return []Finding{{Kind: FindingMissing, Detail: "no containers: the stack isn't running on this host", Repair: true}}, nil
	}

	var found []Finding
	once := want.runOnce()
	for _, name := range sortedKeys(want.Services) {
		svc, cs := want.Services[name], have[name]
		note := func(f Finding) {
			f.Service = name
			if !slices.Contains(found, f) { // the replicas of a service differ alike
				found = append(found, f)
			}
		}
		add := func(kind, format string, args ...any) {
			note(Finding{Kind: kind, Detail: fmt.Sprintf(format, args...)})
		}
		if once[name] {
			// Its container may be gone (docker container prune): it did its work.
			if len(cs) == 0 {
				continue
			}
		} else if n := svc.replicas(); len(cs) != n {
			if len(cs) == 0 {
				note(Finding{Kind: FindingMissing, Detail: "no container", Repair: true})
			} else {
				note(Finding{Kind: FindingConfig, Detail: fmt.Sprintf("%d containers instead of %d", len(cs), n), Repair: len(cs) < n})
			}
		}
		for _, c := range cs {
			if d := pins[svc.Image]; d != "" {
				ok, err := imageIs(ctx, r, c.Image, d)
				if err != nil {
					return nil, err
				}
				if !ok {
					add(FindingImage, "%s doesn't run the digest lock.yaml pins (%s)", svc.Image, shortDigest(d))
				}
			}
			diffs := diffContainer(want, svc, c)
			for _, d := range diffs {
				note(Finding{Kind: FindingConfig, Detail: d, Repair: !once[name] && c.State.Status == "running"})
			}
			// What compose itself goes by covers every setting, but can't say
			// which one. It also changes with some versions of compose.
			if h := c.Config.Labels["com.docker.compose.config-hash"]; len(diffs) == 0 && hashes[name] != "" && h != hashes[name] {
				add(FindingConfig, "made from other settings than the repository's, so compose would recreate it")
			}
			for _, d := range containerHealth(c, once[name], o) {
				add(FindingHealth, "%s", d)
			}
		}
	}
	for _, name := range sortedKeys(have) {
		if _, ok := want.Services[name]; !ok {
			found = append(found, Finding{Service: name, Kind: FindingExtra, Detail: "a container of a service the repository doesn't have"})
		}
	}
	return found, nil
}

// diffContainer says which settings of service s container c doesn't have.
func diffContainer(want *wantConfig, s wantService, c haveContainer) []string {
	out := diffEnvLabels(s.Environment, c.Config.Env, s.Labels, c.Config.Labels)
	if s.NetworkMode == "" {
		names := want.networkNames(s)
		for _, n := range names {
			if _, ok := c.NetworkSettings.Networks[n]; !ok {
				out = append(out, "not on network "+n)
			}
		}
		for _, n := range sortedKeys(c.NetworkSettings.Networks) {
			// NepFleet's own container joins this one when it starts.
			if !slices.Contains(names, n) && n != render.APINetwork {
				out = append(out, "also on network "+n)
			}
		}
	}
	mounted := map[string]string{}
	for _, m := range c.Mounts {
		mounted[filepath.Clean(m.Destination)] = m.Name
	}
	mounts := want.mounts(s)
	for _, target := range sortedKeys(mounts) {
		switch got, ok := mounted[target]; {
		case !ok:
			out = append(out, "nothing mounted at "+target)
		case mounts[target] != "" && got != mounts[target]:
			out = append(out, fmt.Sprintf("another volume than %s at %s", mounts[target], target))
		}
	}
	for _, p := range s.Ports {
		if _, err := strconv.Atoi(p.Published); err != nil {
			continue // any free port, or a range to pick from
		}
		bound := false
		for _, b := range c.HostConfig.PortBindings[fmt.Sprintf("%d/%s", p.Target, orTCP(p.Protocol))] {
			bound = bound || b.HostPort == p.Published
		}
		if !bound {
			out = append(out, fmt.Sprintf("port %s isn't published to %d/%s", p.Published, p.Target, orTCP(p.Protocol)))
		}
	}
	return out
}

// diffEnvLabels names the variables and labels that are missing or differ.
// Others may be there: an image brings its own.
func diffEnvLabels(env map[string]*string, haveEnv []string, labels, haveLabels map[string]string) []string {
	got := map[string]string{}
	for _, kv := range haveEnv {
		k, v, _ := strings.Cut(kv, "=")
		got[k] = v
	}
	var out, vars, names []string
	for _, k := range sortedKeys(env) {
		if v, ok := got[k]; env[k] != nil && (!ok || v != *env[k]) {
			vars = append(vars, k)
		}
	}
	if len(vars) > 0 {
		out = append(out, "environment differs: "+strings.Join(vars, ", "))
	}
	for _, k := range sortedKeys(labels) {
		if v, ok := haveLabels[k]; !ok || v != labels[k] {
			names = append(names, k)
		}
	}
	if len(names) > 0 {
		out = append(out, "labels differ: "+strings.Join(names, ", "))
	}
	return out
}

func containerHealth(c haveContainer, once bool, o VerifyOptions) []string {
	var out []string
	switch {
	case c.State.Status == "running" && c.State.Health != nil && c.State.Health.Status == "unhealthy":
		out = append(out, "unhealthy")
	case c.State.Status == "running", once && c.State.Status == "exited" && c.State.ExitCode == 0:
	case c.State.Status == "exited":
		out = append(out, fmt.Sprintf("exited with code %d", c.State.ExitCode))
	default:
		out = append(out, c.State.Status)
	}
	if c.RestartCount > o.MaxRestarts {
		out = append(out, fmt.Sprintf("restarted %d times", c.RestartCount))
	}
	return out
}

// haveService is the part of docker service inspect's output that Verify
// compares.
type haveService struct {
	Spec struct {
		Name         string
		Labels       map[string]string
		TaskTemplate struct {
			ContainerSpec struct {
				Image  string
				Env    []string
				Labels map[string]string
				Mounts []struct{ Type, Source, Target string }
			}
			Networks []struct{ Target string }
		}
		EndpointSpec struct {
			Ports []struct {
				Protocol                  string
				TargetPort, PublishedPort int
			}
		}
	}
}

func verifySwarm(ctx context.Context, r Runner, stack string, want *wantConfig) ([]Finding, error) {
	raw, err := r.Run(ctx, "", "service", "ls", "--filter", "label=com.docker.stack.namespace="+stack, "--format", "{{.Name}}\t{{.Replicas}}")
	if err != nil {
		return nil, err
	}
	replicas := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if name, n, ok := strings.Cut(line, "\t"); ok {
			replicas[name] = n
		}
	}
	if len(replicas) == 0 {
		return []Finding{{Kind: FindingMissing, Detail: "no services: the stack isn't deployed on this swarm", Repair: true}}, nil
	}
	if raw, err = r.Run(ctx, "", append([]string{"service", "inspect"}, sortedKeys(replicas)...)...); err != nil {
		return nil, err
	}
	var all []haveService
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, fmt.Errorf("reading docker service inspect: %w", err)
	}
	// A service names its networks by ID.
	if raw, err = r.Run(ctx, "", "network", "ls", "--no-trunc", "--format", "{{.ID}}\t{{.Name}}"); err != nil {
		return nil, err
	}
	networks := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if id, name, ok := strings.Cut(line, "\t"); ok {
			networks[id] = name
		}
	}
	have := map[string]haveService{}
	for _, s := range all {
		have[strings.TrimPrefix(s.Spec.Name, stack+"_")] = s
	}

	var found []Finding
	for _, name := range sortedKeys(want.Services) {
		svc := want.Services[name]
		s, ok := have[name]
		if !ok {
			found = append(found, Finding{Service: name, Kind: FindingMissing, Detail: "no service", Repair: true})
			continue
		}
		if img := s.Spec.TaskTemplate.ContainerSpec.Image; !sameImage(svc.Image, img) {
			found = append(found, Finding{Service: name, Kind: FindingImage, Detail: fmt.Sprintf("runs %s instead of %s", shortImage(img), shortImage(svc.Image))})
		}
		for _, d := range diffService(want, svc, s, networks) {
			found = append(found, Finding{Service: name, Kind: FindingConfig, Detail: d})
		}
		if d := replicasShort(replicas[s.Spec.Name]); d != "" {
			found = append(found, Finding{Service: name, Kind: FindingHealth, Detail: d})
		}
	}
	for _, name := range sortedKeys(have) {
		if _, ok := want.Services[name]; !ok {
			found = append(found, Finding{Service: name, Kind: FindingExtra, Detail: "a service the repository doesn't have"})
		}
	}
	return found, nil
}

// diffService says which settings of service s the swarm service h doesn't have.
func diffService(want *wantConfig, s wantService, h haveService, networks map[string]string) []string {
	spec := h.Spec.TaskTemplate.ContainerSpec
	out := diffEnvLabels(s.Environment, spec.Env, s.Labels, spec.Labels)
	for _, d := range diffEnvLabels(nil, nil, s.Deploy.Labels, h.Spec.Labels) {
		out = append(out, "service "+d)
	}
	var on []string
	for _, n := range h.Spec.TaskTemplate.Networks {
		name := networks[n.Target]
		if name == "" {
			name = n.Target // swarm may keep the name
		}
		on = append(on, name)
	}
	names := want.networkNames(s)
	for _, n := range names {
		if !slices.Contains(on, n) {
			out = append(out, "not on network "+n)
		}
	}
	slices.Sort(on)
	for _, n := range on {
		if !slices.Contains(names, n) {
			out = append(out, "also on network "+n)
		}
	}
	mounted := map[string]string{}
	for _, m := range spec.Mounts {
		mounted[filepath.Clean(m.Target)] = m.Source
	}
	mounts := want.mounts(s)
	for _, target := range sortedKeys(mounts) {
		switch got, ok := mounted[target]; {
		case !ok:
			out = append(out, "nothing mounted at "+target)
		case mounts[target] != "" && got != mounts[target]:
			out = append(out, fmt.Sprintf("another volume than %s at %s", mounts[target], target))
		}
	}
	for _, p := range s.Ports {
		n, err := strconv.Atoi(p.Published)
		if err != nil {
			continue
		}
		bound := false
		for _, b := range h.Spec.EndpointSpec.Ports {
			bound = bound || b.PublishedPort == n && b.TargetPort == p.Target && b.Protocol == orTCP(p.Protocol)
		}
		if !bound {
			out = append(out, fmt.Sprintf("port %s isn't published to %d/%s", p.Published, p.Target, orTCP(p.Protocol)))
		}
	}
	return out
}

// replicasRe matches docker service ls's count: "1/1", "1/1 (max 1 per
// node)", and for a job "0/1 (1/1 completed)".
var replicasRe = regexp.MustCompile(`^(\d+)/(\d+)(?: \((\d+)/(\d+) completed\))?`)

func replicasShort(s string) string {
	m := replicasRe.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	if m[3] != "" {
		if m[3] == m[4] {
			return ""
		}
		return fmt.Sprintf("%s of %s runs completed", m[3], m[4])
	}
	if m[1] == m[2] {
		return ""
	}
	return fmt.Sprintf("%s of %s replicas run", m[1], m[2])
}

// sameImage compares the image of a swarm service with the wanted one. With
// no digest wanted, swarm's own digest for the tag is fine.
func sameImage(want, have string) bool {
	if !strings.Contains(want, "@") {
		have, _, _ = strings.Cut(have, "@")
	}
	return want == have
}

func shortImage(ref string) string {
	name, d, ok := strings.Cut(ref, "@")
	if !ok {
		return name
	}
	return name + "@" + shortDigest(d)
}

func shortDigest(d string) string { return d[:min(len("sha256:")+12, len(d))] }

func orTCP(proto string) string {
	if proto == "" {
		return "tcp"
	}
	return proto
}

// imageIs reports whether the local image id was pulled as digest. An image
// can have several digests: an index rebuilt around the same image.
func imageIs(ctx context.Context, r Runner, id, digest string) (bool, error) {
	raw, err := r.Run(ctx, "", "image", "inspect", "--format", "{{json .RepoDigests}}", id)
	if err != nil {
		return false, err
	}
	return bytes.Contains(raw, []byte("@"+digest+`"`)), nil
}

// RunningImages lists the registry digests of each image a stack's containers,
// or services on swarm, run. An image without one has an empty list; a stack
// that doesn't run has no images.
func RunningImages(ctx context.Context, r Runner, stack, mode string) ([][]string, error) {
	var out [][]string
	if mode == "swarm" {
		ids, err := r.Run(ctx, "", "service", "ls", "--quiet", "--filter", "label=com.docker.stack.namespace="+stack)
		if err != nil {
			return nil, err
		}
		for _, id := range strings.Fields(string(ids)) {
			raw, err := r.Run(ctx, "", "service", "inspect", "--format", "{{.Spec.TaskTemplate.ContainerSpec.Image}}", id)
			if err != nil {
				return nil, err
			}
			out = append(out, digestsIn(string(raw)))
		}
		return out, nil
	}
	ids, err := r.Run(ctx, "", "ps", "--all", "--quiet", "--filter", "label=com.docker.compose.project="+stack)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, id := range strings.Fields(string(ids)) {
		img, err := r.Run(ctx, "", "inspect", "--format", "{{.Image}}", id)
		if err != nil {
			return nil, err
		}
		image := strings.TrimSpace(string(img))
		if seen[image] {
			continue
		}
		seen[image] = true
		// An image removed since has no digests to tell.
		raw, err := r.Run(ctx, "", "image", "inspect", "--format", "{{json .RepoDigests}}", image)
		if err != nil {
			raw = nil
		}
		out = append(out, digestsIn(string(raw)))
	}
	return out, nil
}

// ChangedAt is when a stack's newest container was made, or on swarm its last
// service change: since then, it runs with the settings it has now. Zero when
// it doesn't run.
func ChangedAt(ctx context.Context, r Runner, stack, mode string) (time.Time, error) {
	list, show := []string{"ps", "--all", "--quiet", "--filter", "label=com.docker.compose.project=" + stack},
		[]string{"inspect", "--format", "{{json .Created}}"}
	if mode == "swarm" {
		list, show = []string{"service", "ls", "--quiet", "--filter", "label=com.docker.stack.namespace=" + stack},
			[]string{"service", "inspect", "--format", "{{json .UpdatedAt}}"}
	}
	var last time.Time
	ids, err := r.Run(ctx, "", list...)
	if err != nil || len(strings.Fields(string(ids))) == 0 {
		return last, err
	}
	raw, err := r.Run(ctx, "", append(show, strings.Fields(string(ids))...)...)
	if err != nil {
		return last, err
	}
	for _, line := range strings.Fields(string(raw)) {
		var at time.Time
		if err := json.Unmarshal([]byte(line), &at); err != nil {
			return time.Time{}, fmt.Errorf("reading docker inspect: %w", err)
		}
		if at.After(last) {
			last = at
		}
	}
	return last, nil
}

var imageDigest = regexp.MustCompile(`@(sha256:[0-9a-f]{64})`)

func digestsIn(s string) []string {
	out := []string{}
	for _, m := range imageDigest.FindAllStringSubmatch(s, -1) {
		out = append(out, m[1])
	}
	return out
}

// Strays lists the compose projects NepFleet deployed from this state
// directory (compose labels containers with their working directory) that
// known doesn't have: stacks whose directory left the repository while their
// containers stayed.
func Strays(ctx context.Context, r Runner, stateRoot string, known map[string]bool) ([]string, error) {
	raw, err := r.Run(ctx, "", "ps", "--all", "--filter", "label=com.docker.compose.project",
		"--format", `{{.Label "com.docker.compose.project"}}`+"\t"+`{{.Label "com.docker.compose.project.working_dir"}}`)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		name, dir, _ := strings.Cut(line, "\t")
		if name != "" && !known[name] && dir == StackDir(stateRoot, name) && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out, nil
}
