// SPDX-License-Identifier: AGPL-3.0-or-later

package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Serraniel/nepfleet/internal/lock"
	"github.com/Serraniel/nepfleet/internal/render"
)

// fakeRunner fails `compose up` while failUp is set and records calls.
type fakeRunner struct {
	failUp bool
	calls  []string
}

func (f *fakeRunner) Run(_ context.Context, _ string, args ...string) ([]byte, error) {
	call := strings.Join(args, " ")
	f.calls = append(f.calls, call)
	if f.failUp && strings.Contains(call, " up ") {
		f.failUp = false // the rollback's up succeeds
		return nil, errors.New("container web is unhealthy")
	}
	return nil, nil
}

func output(compose, env string) *render.Output {
	return &render.Output{
		Files:  map[string][]byte{render.ComposeFile: []byte(compose), render.EnvFile: []byte(env), "conf/a.conf": []byte("a")},
		Secret: map[string]bool{"PASSWORD": true},
	}
}

// An env file from an earlier NepFleet holds built-ins nothing uses: they are
// left out now, and that alone is not a change. A used one that differs is.
func TestUnusedBuiltinsAreNoChange(t *testing.T) {
	dir := t.TempDir()
	compose := "services:\n  web: {image: 'nginx:1', user: '${NEPFLEET_DOCKER_GID}'}\n"
	old := "# Rendered by NepFleet.\nNEPFLEET_API_URL='http://nepfleet:7480'\nNEPFLEET_DOCKER_GID='972'\nTZ='UTC'\nX='1'\n"
	if _, err := Apply(context.Background(), &fakeRunner{}, &Plan{Stack: "app", Dir: dir, Mode: "compose"}, output(compose, old), Options{}); err != nil {
		t.Fatal(err)
	}
	unused := func(o *render.Output, kv map[string]string) *render.Output {
		o.UnusedBuiltins = kv
		return o
	}
	cur := unused(output(compose, "# Rendered by NepFleet.\nNEPFLEET_DOCKER_GID='972'\nX='1'\n"),
		map[string]string{"NEPFLEET_API_URL": "http://nepfleet:7480", "TZ": "UTC"})
	if p, err := PlanStack("app", "compose", dir, cur, nil); err != nil || !p.Empty() {
		t.Fatalf("unused built-ins left out: plan %+v, %v", p, err)
	}
	// TZ is still used (environment: [TZ] passes it through): render keeps
	// it, so an env file without it is a change.
	cur = unused(output(compose, "# Rendered by NepFleet.\nNEPFLEET_DOCKER_GID='972'\nX='1'\n"),
		map[string]string{"NEPFLEET_API_URL": "http://nepfleet:7480"})
	if p, _ := PlanStack("app", "compose", dir, cur, nil); len(p.Changes) != 1 || !strings.Contains(p.Changes[0].Diff, "TZ") {
		t.Fatalf("a dropped used built-in must show: plan %+v", p)
	}
	// TZ='UTC' was the stack's own value, the built-in is another: removing
	// the value is a change.
	cur = unused(output(compose, "# Rendered by NepFleet.\nNEPFLEET_DOCKER_GID='972'\nX='1'\n"),
		map[string]string{"NEPFLEET_API_URL": "http://nepfleet:7480", "TZ": "Europe/Berlin"})
	if p, _ := PlanStack("app", "compose", dir, cur, nil); len(p.Changes) != 1 || !strings.Contains(p.Changes[0].Diff, "TZ") {
		t.Fatalf("a removed stack value must show: plan %+v", p)
	}
	cur = output(compose, "# Rendered by NepFleet.\nNEPFLEET_DOCKER_GID='973'\nX='1'\n")
	if p, _ := PlanStack("app", "compose", dir, cur, nil); len(p.Changes) != 1 || p.Changes[0].Path != render.EnvFile {
		t.Fatalf("a used built-in changed: plan %+v", p)
	}
	cur = output(compose, "# Rendered by NepFleet.\nNEPFLEET_DOCKER_GID='972'\nX='2'\n")
	if p, _ := PlanStack("app", "compose", dir, cur, nil); len(p.Changes) != 1 {
		t.Fatalf("a value changed: plan %+v", p)
	}
}

func TestPlanApplyRollback(t *testing.T) {
	dir := t.TempDir()
	r := &fakeRunner{}
	ctx := context.Background()

	v1 := output("services:\n  web: {image: 'nginx:1'}\nvolumes:\n  data: {}\n", "PASSWORD='one'\nX='1'\n")
	p, err := PlanStack("app", "compose", dir, v1, nil)
	if err != nil || !p.First || len(p.Changes) != 3 {
		t.Fatalf("first plan = %+v, %v", p, err)
	}
	if strings.Contains(p.Changes[0].Diff+p.Changes[1].Diff+p.Changes[2].Diff, "one") {
		t.Fatal("secret value leaked into the plan")
	}
	if _, err := Apply(ctx, r, p, v1, Options{Commit: "c1"}); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(filepath.Join(dir, ".env")); info.Mode().Perm() != 0o600 {
		t.Errorf(".env mode = %v", info.Mode().Perm())
	}
	if p, _ := PlanStack("app", "compose", dir, v1, nil); !p.Empty() {
		t.Fatalf("re-plan not empty: %+v", p.Changes)
	}

	// v2 drops the volume (destructive) and fails its health gate.
	v2 := output("services:\n  web: {image: 'nginx:2'}\n", "PASSWORD='two'\nX='1'\n")
	delete(v2.Files, "conf/a.conf")
	p, err = PlanStack("app", "compose", dir, v2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Destructive) != 1 || !strings.Contains(p.Destructive[0], `volume "data"`) {
		t.Errorf("destructive = %v", p.Destructive)
	}
	var kinds []string
	for _, c := range p.Changes {
		kinds = append(kinds, c.Path+":"+string(c.Kind))
	}
	if got := strings.Join(kinds, " "); got != ".env:changed compose.yaml:changed conf/a.conf:removed" {
		t.Errorf("changes = %s", got)
	}
	r.failUp = true
	_, err = Apply(ctx, r, p, v2, Options{Commit: "c2"})
	if !errors.Is(err, ErrRolledBack) {
		t.Fatalf("expected rollback, got %v", err)
	}
	for path, want := range map[string]string{"compose.yaml": "nginx:1", ".env": "one", "conf/a.conf": "a"} {
		if raw, _ := os.ReadFile(filepath.Join(dir, path)); !strings.Contains(string(raw), want) {
			t.Errorf("%s not restored: %q", path, raw)
		}
	}
	if m, _ := Applied(dir); m.Commit != "c1" {
		t.Errorf("manifest commit = %q, want c1 (failed apply must not be recorded)", m.Commit)
	}
	ups := 0
	for _, c := range r.calls {
		if strings.Contains(c, " up ") {
			ups++
		}
	}
	if ups != 3 {
		t.Errorf("expected 3 compose up calls (v1, failed v2, rollback), got %d: %v", ups, r.calls)
	}
}

func TestDiff(t *testing.T) {
	d := diff([]byte("a\nb\nc\nd\ne\nf\ng\n"), []byte("a\nb\nc\nX\ne\nf\ng\n"))
	if !strings.Contains(d, "- d\n+ X\n") || strings.Contains(d, "  a\n") {
		t.Errorf("diff:\n%s", d)
	}
}

// tagRunner simulates local image tags for pinning and rollback.
type tagRunner struct {
	tags    map[string]string // ref -> image ID
	byDig   map[string]string // name@digest -> image ID (once pulled)
	failUp  bool
	tagCmds []string
}

func (f *tagRunner) Run(_ context.Context, _ string, args ...string) ([]byte, error) {
	call := strings.Join(args, " ")
	switch {
	case strings.Contains(call, "config --images"):
		return []byte("app:1\n"), nil
	case strings.HasPrefix(call, "image inspect --format {{.Id}} "):
		ref := args[len(args)-1]
		if id, ok := f.byDig[ref]; ok {
			return []byte(id), nil
		}
		if id, ok := f.tags[ref]; ok && !strings.Contains(ref, "@") {
			return []byte(id), nil
		}
		return nil, errors.New("no such image")
	case strings.HasPrefix(call, "image inspect"), strings.HasPrefix(call, "ps "), strings.HasPrefix(call, "network"):
		return []byte("[]"), nil
	case strings.HasPrefix(call, "pull "):
		ref := args[len(args)-1]
		f.byDig[ref] = "id-" + ref[strings.Index(ref, "@")+1:]
		return nil, nil
	case strings.HasPrefix(call, "tag "):
		src, dst := args[1], args[2]
		if id, ok := f.byDig[src]; ok {
			src = id
		}
		f.tags[dst] = src
		f.tagCmds = append(f.tagCmds, call)
		return nil, nil
	case strings.Contains(call, " up "):
		if f.failUp {
			f.failUp = false
			return nil, errors.New("unhealthy")
		}
	}
	return nil, nil
}

type fixed map[string]string

func (f fixed) Digest(_ context.Context, ref string) (string, error) { return f[ref], nil }

// TestRollbackRestoresTagWithoutRecordedDigests covers a previous version
// applied without pins (older manifest, or --no-lock): the failed attempt
// moved app:1 to the new digest; rollback must point it back.
func TestRollbackRestoresTagWithoutRecordedDigests(t *testing.T) {
	dir := t.TempDir()
	r := &tagRunner{tags: map[string]string{"app:1": "id-old"}, byDig: map[string]string{}}
	ctx := context.Background()
	v1 := output("services:\n  a: {image: 'app:1'}\n", "X='1'\n")
	p, _ := PlanStack("app", "compose", dir, v1, nil)
	if _, err := Apply(ctx, r, p, v1, Options{}); err != nil { // no lock: manifest without Images
		t.Fatal(err)
	}
	newDigest := "sha256:" + strings.Repeat("b", 64)
	l := &lock.Lock{Images: map[string]string{}}
	v2 := output("services:\n  a: {image: 'app:1', environment: {Y: '2'}}\n", "X='1'\n")
	p, _ = PlanStack("app", "compose", dir, v2, nil)
	r.failUp = true
	res, err := Apply(ctx, r, p, v2, Options{Lock: l, Resolver: fixed{"app:1": newDigest}, UpdateLock: true})
	if !errors.Is(err, ErrRolledBack) {
		t.Fatalf("expected rollback, got %v", err)
	}
	if r.tags["app:1"] != "id-old" {
		t.Fatalf("after rollback app:1 -> %s, want id-old (tag commands: %v)", r.tags["app:1"], r.tagCmds)
	}
	if res.LockChanged {
		t.Error("a failed apply must not ask to commit the lock")
	}
}

// swarmRunner reports a running service digest and fails the first deploy.
type swarmRunner struct {
	deploys []string
	failed  bool
}

func (f *swarmRunner) Run(_ context.Context, _ string, args ...string) ([]byte, error) {
	call := strings.Join(args, " ")
	switch {
	case strings.Contains(call, "config --images"):
		return []byte("app:1\n"), nil
	case strings.Contains(call, "config --format yaml"):
		return []byte("services:\n  a:\n    image: app:1\n"), nil
	case strings.HasPrefix(call, "service ls"):
		return []byte("st_a\n"), nil
	case strings.HasPrefix(call, "service inspect"):
		return []byte("app:1@sha256:" + strings.Repeat("a", 64) + "\n"), nil
	case strings.HasPrefix(call, "stack deploy"):
		raw, _ := os.ReadFile(args[len(args)-2])
		f.deploys = append(f.deploys, string(raw))
		if !f.failed && len(f.deploys) == 2 {
			f.failed = true
			return nil, errors.New("update failed")
		}
	}
	return nil, nil
}

// TestSwarmRollbackPinsRunningDigest: a swarm stack applied without pins,
// then a failing --update-lock: the rollback deploy must pin the digest the
// service ran before, not the moved tag.
func TestSwarmRollbackPinsRunningDigest(t *testing.T) {
	dir := t.TempDir()
	r := &swarmRunner{}
	ctx := context.Background()
	v1 := output("services:\n  a: {image: 'app:1'}\n", "X='1'\n")
	p, _ := PlanStack("st", "swarm", dir, v1, nil)
	if _, err := Apply(ctx, r, p, v1, Options{}); err != nil {
		t.Fatal(err)
	}
	v2 := output("services:\n  a: {image: 'app:1', environment: {Y: '2'}}\n", "X='1'\n")
	p, _ = PlanStack("st", "swarm", dir, v2, nil)
	newDigest := "sha256:" + strings.Repeat("b", 64)
	_, err := Apply(ctx, r, p, v2, Options{Lock: &lock.Lock{Images: map[string]string{}}, Resolver: fixed{"app:1": newDigest}, UpdateLock: true})
	if !errors.Is(err, ErrRolledBack) {
		t.Fatalf("expected rollback, got %v", err)
	}
	last := r.deploys[len(r.deploys)-1]
	if !strings.Contains(last, "app:1@sha256:"+strings.Repeat("a", 64)) {
		t.Fatalf("rollback deploy does not pin the previously running digest:\n%s", last)
	}
}

func TestSteps(t *testing.T) {
	dir := t.TempDir()
	r := &fakeRunner{}
	v1 := output("services:\n  web: {image: 'nginx:1', environment: {A: '${X}'}}\n  worker: {image: 'busybox:1'}\n", "X='1'\n")
	p, _ := PlanStack("app", "compose", dir, v1, nil)
	var kinds []string
	for _, s := range p.Steps {
		kinds = append(kinds, s.Kind+":"+s.Service)
	}
	if got := strings.Join(kinds, " "); got != "files: service:web service:worker health: record:" {
		t.Fatalf("first deployment steps = %s", got)
	}
	if _, err := Apply(context.Background(), r, p, v1, Options{}); err != nil {
		t.Fatal(err)
	}
	// X changes web's effective config (through the env file), worker goes away,
	// db is new; the image pin of busybox is irrelevant once worker is gone.
	v2 := output("services:\n  web: {image: 'nginx:1', environment: {A: '${X}'}}\n  db: {image: 'postgres:18'}\n", "X='2'\n")
	p, _ = PlanStack("app", "compose", dir, v2, nil)
	var texts []string
	for _, s := range p.Steps {
		texts = append(texts, s.Text)
		if s.Service == "worker" && !s.Destructive {
			t.Error("removing a service must be marked destructive")
		}
	}
	all := strings.Join(texts, "\n")
	for _, want := range []string{"create db", "recreate web", "remove worker"} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in steps:\n%s", want, all)
		}
	}
	// Unchanged plan: no steps at all.
	if _, err := Apply(context.Background(), r, p, v2, Options{}); err != nil {
		t.Fatal(err)
	}
	if p, _ := PlanStack("app", "compose", dir, v2, nil); len(p.Steps) != 0 {
		t.Errorf("empty plan has steps: %+v", p.Steps)
	}
}

// hashRunner answers `config --hash` from the rendered .env in the directory.
type hashRunner struct{ calls int }

func (h *hashRunner) Run(_ context.Context, dir string, args ...string) ([]byte, error) {
	if !strings.Contains(strings.Join(args, " "), "config --hash") {
		return nil, nil
	}
	h.calls++
	env, _ := os.ReadFile(filepath.Join(dir, ".env"))
	// web's hash follows the env file (as compose's would for $TAG), side's never changes.
	return []byte("web " + fingerprint(string(env)) + "\nside fixed\n"), nil
}

func TestRefineServicesUsesComposeHashes(t *testing.T) {
	dir := t.TempDir()
	v1 := output("services:\n  web: {image: 'nginx:$TAG'}\n  side: {image: 'x:1'}\n", "TAG='1'\n")
	p, _ := PlanStack("app", "compose", dir, v1, nil)
	if _, err := Apply(context.Background(), &fakeRunner{}, p, v1, Options{}); err != nil {
		t.Fatal(err)
	}
	v2 := output("services:\n  web: {image: 'nginx:$TAG'}\n  side: {image: 'x:1'}\n", "TAG='2'\n")
	p, _ = PlanStack("app", "compose", dir, v2, nil)
	if !p.Approximate {
		t.Error("steps without compose must be marked approximate")
	}
	r := &hashRunner{}
	if err := p.RefineServices(context.Background(), r, v2); err != nil {
		t.Fatal(err)
	}
	var svc []string
	for _, s := range p.Steps {
		if s.Kind == "service" {
			svc = append(svc, s.Text)
		}
	}
	if p.Approximate || r.calls != 2 || len(svc) != 1 || !strings.HasPrefix(svc[0], "recreate web") {
		t.Fatalf("approximate=%v calls=%d service steps=%v", p.Approximate, r.calls, svc)
	}
}

type digests map[string]string

func (d digests) Digest(_ context.Context, ref string) (string, error) { return d[ref], nil }

// --update-lock moves image digests and keeps the template pin.
func TestResolveUpdateKeepsTemplatePin(t *testing.T) {
	pin := &lock.TemplatePin{Source: "official", Commit: strings.Repeat("ab", 20)}
	old := &lock.Lock{Images: map[string]string{"nginx:1.29": "sha256:" + strings.Repeat("0", 64)}, Template: pin}
	next, _, err := ResolveUpdate(context.Background(), &fakeRunner{}, "web", output("services: {}\n", ""), old, digests{})
	if err != nil {
		t.Fatal(err)
	}
	if next.Template == nil || *next.Template != *pin {
		t.Errorf("the template pin was dropped: %+v", next.Template)
	}
}

// Secret marks show that a value changed, never anything testable offline.
func TestSecretMarks(t *testing.T) {
	a, b := fingerprint("PASSWORD='hunter2'\n"), fingerprint("PASSWORD='hunter3'\n")
	if a == b || a != fingerprint("PASSWORD='hunter2'\n") {
		t.Errorf("marks must tell values apart and be stable within a run: %s %s", a, b)
	}
	plain := sha256.Sum256([]byte("PASSWORD='hunter2'\n"))
	if a == hex.EncodeToString(plain[:3]) {
		t.Error("a mark must not be a plain hash prefix of the secret")
	}
}

// A file the app owns is written once, then left as the app has it: the plan
// shows no change, and apply writes it back unchanged.
func TestKeptFiles(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	out := func() *render.Output {
		o := output("services:\n  web: {image: 'nginx:1'}\n", "X='1'\n")
		o.Files["config/settings.yaml"] = []byte("theme: light\n")
		o.Keep = map[string]bool{"config/settings.yaml": true}
		return o
	}
	v1 := out()
	p, err := PlanStack("app", "compose", dir, v1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(ctx, &fakeRunner{}, p, v1, Options{Commit: "c1"}); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(dir, "config", "settings.yaml")
	if raw, _ := os.ReadFile(settings); string(raw) != "theme: light\n" {
		t.Fatalf("first write: %q", raw)
	}
	// The app saves its settings.
	if err := os.WriteFile(settings, []byte("theme: dark\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	v2 := out()
	if p, err = PlanStack("app", "compose", dir, v2, nil); err != nil || !p.Empty() {
		t.Fatalf("a kept file must not show as a change: %+v, %v", p.Changes, err)
	}
	if _, err := Apply(ctx, &fakeRunner{}, p, v2, Options{Commit: "c2"}); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(settings); string(raw) != "theme: dark\n" {
		t.Errorf("the app's edit was overwritten: %q", raw)
	}
	// Removed (to reset it): the template's version comes back.
	if err := os.Remove(settings); err != nil {
		t.Fatal(err)
	}
	if p, _ = PlanStack("app", "compose", dir, out(), nil); p.Empty() {
		t.Error("a missing kept file must be written again")
	}
}

// missingRunner has no image locally until it is pulled.
type missingRunner struct{ pulled map[string]bool }

func (f *missingRunner) Run(_ context.Context, _ string, args ...string) ([]byte, error) {
	switch {
	case len(args) > 1 && args[0] == "pull":
		f.pulled[args[len(args)-1]] = true
	case len(args) > 4 && args[0] == "image" && args[1] == "inspect" && strings.Contains(args[4], "@") && !f.pulled[args[4]]:
		return nil, errors.New("no such image")
	}
	return []byte("sha256:id"), nil
}

// Each image up has to pull is reported, in the order up pulls them.
func TestUpReportsPulls(t *testing.T) {
	var got []string
	ctx := withPullReport(context.Background(), func(img string) { got = append(got, img) })
	pins := map[string]string{"redis:8": "sha256:b", "nginx:1": "sha256:a"}
	_ = up(ctx, &missingRunner{pulled: map[string]bool{}}, "app", "compose", t.TempDir(), pins, 0, output("services: {}\n", ""))
	if !slices.Equal(got, []string{"nginx:1", "redis:8"}) {
		t.Errorf("pulls reported: %q", got)
	}
	got = nil
	_ = up(ctx, &fakeRunner{}, "app", "compose", t.TempDir(), pins, 0, output("services: {}\n", ""))
	if len(got) != 0 {
		t.Errorf("images already here were reported: %q", got)
	}
}

func TestApplyProgress(t *testing.T) {
	dir := t.TempDir()
	r := &fakeRunner{}
	ctx := context.Background()
	v1 := output("services:\n  web: {image: 'nginx:1'}\n", "PASSWORD='one'\n")
	p, err := PlanStack("app", "compose", dir, v1, nil)
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	o := Options{IngressNetwork: "ingress", Progress: func(step, steps int, text string) {
		seen = append(seen, fmt.Sprintf("%d/%d %s", step, steps, text))
	}}
	if _, err := Apply(ctx, r, p, v1, o); err != nil {
		t.Fatal(err)
	}
	want := []string{"1/4 networks", "2/4 write the files", "3/4 pull, start and wait until healthy", "4/4 record what runs"}
	if !slices.Equal(seen, want) {
		t.Errorf("progress = %q, want %q", seen, want)
	}
}
