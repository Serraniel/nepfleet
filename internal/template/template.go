// SPDX-License-Identifier: AGPL-3.0-or-later

// Package template loads and validates NepFleet stack templates.
//
// The format is specified in docs/spec/template.md. A template is a directory
// holding template.yaml, a compose file and optional extra files.
package template

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// APIVersion is the only template format version this build understands.
const APIVersion = "nepfleet/v1alpha1"

// Builtins are variables NepFleet always provides to a compose file.
var Builtins = []string{"NEPFLEET_STACK", "NEPFLEET_INGRESS_NETWORK", "TZ", "NEPFLEET_AGE_RECIPIENTS", "NEPFLEET_NO_BACKUP_VOLUMES", "NEPFLEET_URL", "NEPFLEET_DOCKER_GID", "NEPFLEET_API_URL", "NEPFLEET_API_HOST", "NEPFLEET_API_NETWORK",
	"NEPFLEET_SMTP_HOST", "NEPFLEET_SMTP_PORT", "NEPFLEET_SMTP_USER", "NEPFLEET_SMTP_PASSWORD", "NEPFLEET_SMTP_FROM", "NEPFLEET_SMTP_TLS",
	"NEPFLEET_SMTP_IMPLICIT_TLS", "NEPFLEET_SMTP_STARTTLS"}

// Template is the parsed template.yaml.
type Template struct {
	APIVersion string   `yaml:"apiVersion" schema:"required;const=nepfleet/v1alpha1"`
	Kind       string   `yaml:"kind" schema:"required;const=Template"`
	Metadata   Metadata `yaml:"metadata" schema:"required"`
	Spec       Spec     `yaml:"spec" schema:"required"`

	// Dir is the directory the template was loaded from.
	Dir string `yaml:"-"`
}

// Metadata describes the template for catalogues and the UI.
type Metadata struct {
	Name        string `yaml:"name" schema:"required;pattern=^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$" json:"name,omitempty"`
	Title       string `yaml:"title" schema:"required" json:"title,omitempty"`
	Description string `yaml:"description" schema:"required" json:"description,omitempty"`
	Tier        string `yaml:"tier" schema:"required;enum=system|app" json:"tier,omitempty"` // system | app
	Category    string `yaml:"category" json:"category,omitempty"`
	Homepage    string `yaml:"homepage" json:"homepage,omitempty"`
	Source      string `yaml:"source" json:"source,omitempty"`
	Icon        string `yaml:"icon" json:"icon,omitempty"`
}

// Spec is what NepFleet needs to install, update and migrate the stack.
type Spec struct {
	Version  string   `yaml:"version" schema:"required;pattern=^(0|[1-9]\\d*)\\.(0|[1-9]\\d*)\\.(0|[1-9]\\d*)(-[0-9A-Za-z.-]+)?$"`
	Compose  string   `yaml:"compose" schema:"required"`
	Images   []Image  `yaml:"images" schema:"required;minItems=1"`
	Supports Supports `yaml:"supports"`
	Inputs   []Input  `yaml:"inputs"`
	// Egress lists what the app needs to reach when a stack denies the rest.
	Egress     []EgressHost `yaml:"egress"`
	Generate   []Generate   `yaml:"generate"`
	Files      []File       `yaml:"files"`
	Volumes    []Volume     `yaml:"volumes"`
	Migrations []Migration  `yaml:"migrations"`
	// Hardware maps device and gpu inputs to services; NepFleet adds them
	// to the rendered compose file only when the input has a value.
	Hardware []Hardware `yaml:"hardware"`
	// Web is the service and port of the template's web UI, so a stack can
	// publish it on a LAN port instead of through Caddy (access mode port).
	Web *Web `yaml:"web"`
	// BotCheck says how the web UI works behind Anubis, when a stack turns
	// on spec.botCheck.
	BotCheck *BotCheck `yaml:"botCheck"`
	// OIDC declares sign-on through OpenID Connect: NepFleet registers a
	// client for each stack in the fleet's provider (docs/sign-on.md).
	OIDC *OIDC `yaml:"oidc"`
	// Requires names the oldest NepFleet that runs the template, when it
	// uses something the first releases don't have (template validate says).
	Requires *Requires `yaml:"requires"`
}

// BotCheck is what a template knows about putting Anubis in front of it.
type BotCheck struct {
	// Allow lists regular expressions of paths that must skip the check:
	// what the app's own clients, APIs and federation use.
	Allow []string `yaml:"allow"`
	// Supported: false refuses the check, for apps it would break.
	Supported *bool `yaml:"supported"`
	// Service and Port name what Anubis goes in front of, for templates
	// without spec.web (whose UI mustn't be offered on a LAN port, such as an
	// app that needs its HTTPS domain). Default: spec.web.
	Service string `yaml:"service"`
	Port    int    `yaml:"port"`
}

// BotCheckTarget is the service and port Anubis goes in front of: the template's
// own botCheck.service, else its web UI. Empty when it has neither.
func (t *Template) BotCheckTarget() (string, int) {
	if b := t.Spec.BotCheck; b != nil && b.Service != "" {
		return b.Service, b.Port
	}
	if t.Spec.Web != nil {
		return t.Spec.Web.Service, t.Spec.Web.Port
	}
	return "", 0
}

// Web is a template's web UI.
type Web struct {
	Service string `yaml:"service" schema:"required"`
	Port    int    `yaml:"port" schema:"required"`
}

// Hardware connects one device or gpu input to services.
type Hardware struct {
	// Input names a spec.inputs entry of type device or gpu.
	Input string `yaml:"input" schema:"required"`
	// Services get the device or GPU.
	Services []string `yaml:"services" schema:"required;minItems=1"`
	// Target is the device path inside the container (device inputs;
	// default: the same path as on the host).
	Target string `yaml:"target"`
}

// Image sets the update policy for one image the compose file uses. The tag
// itself lives only in the compose file, so there is one place to bump it.
type Image struct {
	// Name is the image without tag, as written in the compose file.
	Name string `yaml:"name" schema:"required;pattern=^[^:@]+$" json:"name,omitempty"`
	// Track is the widest update NepFleet applies without a template change:
	// patch, minor or major. Anything wider opens an issue in the template repo.
	Track string `yaml:"track" schema:"required;enum=patch|minor|major" json:"track,omitempty"`
}

// Supports flags which NepFleet integrations a template wires up.
type Supports struct {
	Swarm      bool `yaml:"swarm" json:"swarm"`
	ARM64      bool `yaml:"arm64" json:"arm64"`
	Ingress    bool `yaml:"ingress" json:"ingress"`
	Monitoring bool `yaml:"monitoring" json:"monitoring"`
	StatusPage bool `yaml:"statusPage" json:"statusPage"`
	Dashboard  bool `yaml:"dashboard" json:"dashboard"`
	Logs       bool `yaml:"logs" json:"logs"`
	AutoUpdate bool `yaml:"autoUpdate" json:"autoUpdate"`
	Backup     bool `yaml:"backup" json:"backup"`
	SSO        bool `yaml:"sso" json:"sso"`
	// Metrics: services expose Prometheus metrics, declared with
	// nepfleet.metrics.port (and optional .path, .scheme) labels.
	Metrics bool `yaml:"metrics" json:"metrics"`
}

// EgressHost is one destination an app needs, and why.
type EgressHost struct {
	Host string `yaml:"host" schema:"required"`
	Why  string `yaml:"why" schema:"required"`
}

// Input is a value the wizard asks the user for.
type Input struct {
	Name        string   `yaml:"name" schema:"required;pattern=^[A-Z][A-Z0-9_]*$" json:"name,omitempty"`
	Type        string   `yaml:"type" schema:"required;enum=string|text|secret|hostname|url|email|int|bool|enum|path|device|gpu" json:"type,omitempty"`
	Title       string   `yaml:"title" json:"title,omitempty"`
	Description string   `yaml:"description" json:"description,omitempty"`
	Required    bool     `yaml:"required" json:"required,omitempty"`
	Default     string   `yaml:"default" json:"default,omitempty"`
	Options     []string `yaml:"options" json:"options,omitempty"`
	Pattern     string   `yaml:"pattern" json:"pattern,omitempty"`
	// HelpFrom names an enum input whose current value picks the text in
	// Help (e.g. the token help for the chosen DNS provider); Description
	// stays for values without one.
	HelpFrom string            `yaml:"helpFrom" json:"helpFrom,omitempty"`
	Help     map[string]string `yaml:"help" json:"help,omitempty"`
}

// HelpText is what to show for in: the help for the current value of its
// HelpFrom input (values, else that input's default), else its description.
func (s *Spec) HelpText(in Input, values map[string]string) string {
	if in.HelpFrom != "" {
		v, ok := values[in.HelpFrom]
		if !ok || v == "" {
			for _, other := range s.Inputs {
				if other.Name == in.HelpFrom {
					v = other.Default
				}
			}
		}
		if h, ok := in.Help[v]; ok {
			return h
		}
	}
	return in.Description
}

// KindNotifyToken generates an API token of scope notify for the stack.
const KindNotifyToken = "notify-token"

// KindMetricsToken generates an API token of scope metrics for the stack.
const KindMetricsToken = "metrics-token"

// TokenScope is the API scope of a generated token kind, or "" for kinds
// that aren't tokens.
func TokenScope(kind string) string {
	switch kind {
	case KindNotifyToken:
		return "notify"
	case KindMetricsToken:
		return "metrics"
	}
	return ""
}

// KindBcrypt generates the bcrypt hash of another value (From).
const KindBcrypt = "bcrypt"

// Generate is a value NepFleet creates once at install time.
type Generate struct {
	Name string `yaml:"name" schema:"required;pattern=^[A-Z][A-Z0-9_]*$" json:"name,omitempty"`
	// Kind secret is random text of Length; notify-token is an API token of
	// scope notify, which NepFleet registers when the stack is applied and
	// renews before it expires, and metrics-token one of scope metrics (it
	// reads only GET /metrics). They need no length or encoding. bcrypt is
	// the hash of From (a generated value above it, or an input), for apps
	// that take a password hash (htpasswd, users files); it's made again only
	// when From changes.
	Kind     string `yaml:"kind" schema:"required;enum=secret|notify-token|metrics-token|bcrypt" json:"kind,omitempty"`
	Length   int    `yaml:"length" schema:"minimum=16;maximum=256" json:"length,omitempty"`
	Encoding string `yaml:"encoding" schema:"enum=base64url|hex|alnum" json:"encoding,omitempty"`
	From     string `yaml:"from" schema:"pattern=^[A-Z][A-Z0-9_]*$" json:"from,omitempty"`
}

// File is an extra file rendered into the stack directory.
type File struct {
	Src  string `yaml:"src" schema:"required"`
	Dest string `yaml:"dest" schema:"required"`
	// Keep: the app edits this file once it runs (settings saved from its UI),
	// so it is written when missing and otherwise left as the app has it. A
	// copy in the stack's files/ still wins: what the repository holds applies.
	Keep bool `yaml:"keep"`
}

// Volume is persistent data the stack owns.
type Volume struct {
	Name   string `yaml:"name" schema:"required;pattern=^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$" json:"name,omitempty"`
	Backup bool   `yaml:"backup" json:"backup,omitempty"`
	// Snapshot: false keeps the volume out of the data snapshot taken
	// before an apply (large media, caches).
	Snapshot *bool `yaml:"snapshot" json:"snapshot,omitempty"`
	// Shared marks data that must follow the service across swarm nodes.
	Shared bool `yaml:"shared" json:"shared,omitempty"`
}

// Migration moves an installed stack from one template version to another.
type Migration struct {
	From        string `yaml:"from" schema:"required"`
	To          string `yaml:"to" schema:"required;pattern=^(0|[1-9]\\d*)\\.(0|[1-9]\\d*)\\.(0|[1-9]\\d*)(-[0-9A-Za-z.-]+)?$"`
	Description string `yaml:"description"`
	Backup      string `yaml:"backup" schema:"required;enum=required|recommended|none"` // required | recommended | none
	Rollback    string `yaml:"rollback" schema:"required;enum=restore|revert"`          // restore | revert
	Steps       []Step `yaml:"steps" schema:"required;minItems=1"`
}

// Step is one action of a migration.
type Step struct {
	Name    string   `yaml:"name"`
	Service string   `yaml:"service"`
	Run     []string `yaml:"run"`
	Deploy  bool     `yaml:"deploy"`
	Wait    string   `yaml:"wait"` // healthy
	// Timeout is how long the step may take, as a Go duration (30m): a
	// deploy step's health wait, when longer than the apply's --wait, or an
	// upper bound on a run step.
	Timeout string `yaml:"timeout"`
}

// MaxStepTimeout bounds a migration step's timeout.
const MaxStepTimeout = 24 * time.Hour

// StepTimeout is the step's timeout, 0 without one. Validate has checked it.
func (s Step) StepTimeout() time.Duration {
	d, err := time.ParseDuration(s.Timeout)
	if err != nil || d <= 0 {
		return 0
	}
	return min(d, MaxStepTimeout)
}

var (
	nameRe    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	envRe     = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
	semverRe  = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(-[0-9A-Za-z.-]+)?$`)
	composeRe = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)`)

	inputTypes    = []string{"string", "text", "secret", "hostname", "url", "email", "int", "bool", "enum", "path", "device", "gpu"}
	gpuKinds      = []string{"none", "intel", "amd", "nvidia"}
	encodings     = []string{"", "base64url", "hex", "alnum"}
	tracks        = []string{"patch", "minor", "major"}
	tiers         = []string{"system", "app"}
	generateKinds = []string{"secret", KindNotifyToken, KindMetricsToken, KindBcrypt}
	backups       = []string{"required", "recommended", "none"}
	rollbacks     = []string{"restore", "revert"}
)

// Load reads and strictly decodes dir/template.yaml. It does not validate. A
// template this NepFleet can't run, as it asks for a newer release
// (spec.requires.nepfleet) or has fields this one doesn't know, is a
// *NeedsNewerError.
func Load(dir string) (*Template, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "template.yaml"))
	if err != nil {
		return nil, err
	}
	var t Template
	if err := decodeRunnable(raw, filepath.Join(dir, "template.yaml"), &t); err != nil {
		return nil, err
	}
	t.Dir = dir
	return &t, nil
}

// ValidateForPublishing is Validate plus what only matters to a template's
// author: spec.requires.nepfleet has to name the oldest NepFleet that runs it.
// For template validate and template index. A revision that is published
// already, such as one a stack's lock.yaml pins, needs only Validate: this
// NepFleet runs it, and refusing it would leave the stack unplannable.
func (t *Template) ValidateForPublishing() error {
	return errors.Join(t.Validate(), errors.Join(t.checkRequires()...))
}

// Validate reports every problem found, not just the first: whether this
// NepFleet can run the template.
func (t *Template) Validate() error {
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }

	if t.APIVersion != APIVersion {
		bad("apiVersion must be %q, got %q", APIVersion, t.APIVersion)
	}
	if t.Kind != "Template" {
		bad("kind must be Template, got %q", t.Kind)
	}
	m := t.Metadata
	if !nameRe.MatchString(m.Name) {
		bad("metadata.name %q must be lowercase letters, digits and dashes", m.Name)
	}
	if t.Dir != "" && filepath.Base(t.Dir) != m.Name {
		bad("metadata.name %q must match its directory %q", m.Name, filepath.Base(t.Dir))
	}
	if m.Title == "" || m.Description == "" {
		bad("metadata.title and metadata.description are required")
	}
	if !slices.Contains(tiers, m.Tier) {
		bad("metadata.tier must be one of %v", tiers)
	}

	s := t.Spec
	if !semverRe.MatchString(s.Version) {
		bad("spec.version %q is not a semantic version", s.Version)
	}

	if len(s.Images) == 0 {
		bad("spec.images must list at least one image")
	}
	for _, img := range s.Images {
		if img.Name == "" || strings.ContainsAny(img.Name, ":@") {
			bad("spec.images: name %q must be an image name without tag", img.Name)
		}
		if !slices.Contains(tracks, img.Track) {
			bad("spec.images %q: track must be one of %v", img.Name, tracks)
		}
	}

	declared := map[string]bool{}
	for _, b := range Builtins {
		declared[b] = true
	}
	declare := func(where, name string) {
		if !envRe.MatchString(name) {
			bad("%s %q must be an UPPER_SNAKE_CASE variable name", where, name)
		}
		if declared[name] {
			bad("%s %q is declared twice or shadows a builtin", where, name)
		}
		declared[name] = true
	}
	for _, in := range s.Inputs {
		declare("spec.inputs", in.Name)
		if !slices.Contains(inputTypes, in.Type) {
			bad("spec.inputs %q: type must be one of %v", in.Name, inputTypes)
		}
		if in.Type == "enum" && len(in.Options) == 0 {
			bad("spec.inputs %q: enum needs options", in.Name)
		}
		if in.Type == "enum" && in.Default != "" && !slices.Contains(in.Options, in.Default) {
			bad("spec.inputs %q: default %q is not an option", in.Name, in.Default)
		}
		if in.Pattern != "" {
			if _, err := regexp.Compile(in.Pattern); err != nil {
				bad("spec.inputs %q: pattern: %v", in.Name, err)
			}
		}
		if in.Type == "secret" && in.Default != "" {
			bad("spec.inputs %q: a secret must not have a default", in.Name)
		}
	}
	for _, g := range s.Generate {
		// declared so far: the inputs and the generated values above, which
		// is what a bcrypt hash may be made from.
		from := declared[g.From] && !slices.Contains(Builtins, g.From)
		declare("spec.generate", g.Name)
		if !slices.Contains(generateKinds, g.Kind) {
			bad("spec.generate %q: kind must be secret, notify-token, metrics-token or bcrypt", g.Name)
		}
		if g.Kind != KindBcrypt && g.From != "" {
			bad("spec.generate %q: only a bcrypt hash has from", g.Name)
		}
		switch g.Kind {
		case KindNotifyToken, KindMetricsToken, KindBcrypt:
			if g.Length != 0 || g.Encoding != "" {
				bad("spec.generate %q: a %s has no length or encoding", g.Name, g.Kind)
			}
			if g.Kind == KindBcrypt && !from {
				bad("spec.generate %q: from must name an input or a generated value above it", g.Name)
			}
			continue
		}
		if g.Length < 16 || g.Length > 256 {
			bad("spec.generate %q: length must be between 16 and 256", g.Name)
		}
		if !slices.Contains(encodings, g.Encoding) {
			bad("spec.generate %q: encoding must be one of %v", g.Name, encodings[1:])
		}
	}

	byName := map[string]Input{}
	for _, in := range s.Inputs {
		byName[in.Name] = in
	}
	for _, in := range s.Inputs {
		if (in.HelpFrom == "") != (len(in.Help) == 0) {
			bad("spec.inputs %q: helpFrom and help go together", in.Name)
			continue
		}
		if in.HelpFrom == "" {
			continue
		}
		from, ok := byName[in.HelpFrom]
		if !ok || from.Type != "enum" || from.Name == in.Name {
			bad("spec.inputs %q: helpFrom must name another enum input", in.Name)
			continue
		}
		for _, k := range slices.Sorted(maps.Keys(in.Help)) {
			if !slices.Contains(from.Options, k) {
				bad("spec.inputs %q: help %q is not an option of %s", in.Name, k, from.Name)
			}
		}
	}
	for i, h := range s.Hardware {
		in, ok := byName[h.Input]
		if !ok || (in.Type != "device" && in.Type != "gpu") {
			bad("spec.hardware[%d]: input %q must be a declared input of type device or gpu", i, h.Input)
		}
		if len(h.Services) == 0 {
			bad("spec.hardware[%d]: services is required", i)
		}
		if h.Target != "" && (!ValidDevice(h.Target) || in.Type == "gpu") {
			bad("spec.hardware[%d]: target must be a /dev path, for device inputs only", i)
		}
		if in.Type == "gpu" && in.Default != "" && !slices.Contains(gpuKinds, in.Default) {
			bad("spec.inputs %q: a gpu default must be one of %v", in.Name, gpuKinds)
		}
		if in.Type == "device" && in.Default != "" && !ValidDevice(in.Default) {
			bad("spec.inputs %q: default is not a device path", in.Name)
		}
	}
	if s.Compose == "" {
		bad("spec.compose is required")
	} else if t.Dir != "" {
		errs = append(errs, t.checkCompose(declared)...)
	}
	errs = append(errs, t.checkOIDC(declared)...)
	for _, f := range s.Files {
		if !local(f.Src) || !local(f.Dest) {
			bad("spec.files %q -> %q: paths must stay inside the template", f.Src, f.Dest)
		} else if t.Dir != "" {
			if _, err := os.Stat(filepath.Join(t.Dir, f.Src)); err != nil {
				bad("spec.files: %v", err)
			}
		}
	}
	for _, v := range s.Volumes {
		if !nameRe.MatchString(v.Name) {
			bad("spec.volumes %q: invalid name", v.Name)
		}
	}
	for i, mg := range s.Migrations {
		if mg.From == "" || !semverRe.MatchString(mg.To) {
			bad("spec.migrations[%d]: from is required and to must be a semantic version", i)
		}
		if !slices.Contains(backups, mg.Backup) {
			bad("spec.migrations[%d]: backup must be required, recommended or none", i)
		}
		if !slices.Contains(rollbacks, mg.Rollback) {
			bad("spec.migrations[%d]: rollback must be restore or revert", i)
		}
		if len(mg.Steps) == 0 {
			bad("spec.migrations[%d]: needs at least one step", i)
		}
		for _, m := range checkMigration(mg) {
			bad("spec.migrations[%d]: %s", i, m)
		}
	}
	return errors.Join(errs...)
}

// checkCompose ensures every ${VAR} the compose file uses is declared, so an
// install can never silently interpolate an empty string.
func (t *Template) checkCompose(declared map[string]bool) []error {
	if !local(t.Spec.Compose) {
		return []error{fmt.Errorf("spec.compose %q must stay inside the template", t.Spec.Compose)}
	}
	raw, err := os.ReadFile(filepath.Join(t.Dir, t.Spec.Compose))
	if err != nil {
		return []error{fmt.Errorf("spec.compose: %w", err)}
	}
	var doc struct {
		Services map[string]struct {
			Image         string `yaml:"image"`
			Labels        any    `yaml:"labels"`
			Networks      any    `yaml:"networks"`
			ContainerName string `yaml:"container_name"`
		} `yaml:"services"`
		Networks map[string]struct {
			Name string `yaml:"name"`
		} `yaml:"networks"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return []error{fmt.Errorf("%s: %w", t.Spec.Compose, err)}
	}
	if len(doc.Services) == 0 {
		return []error{fmt.Errorf("%s: no services", t.Spec.Compose)}
	}
	var errs []error
	if w := t.Spec.Web; w != nil {
		if _, ok := doc.Services[w.Service]; !ok {
			errs = append(errs, fmt.Errorf("spec.web: service %q is not in %s", w.Service, t.Spec.Compose))
		}
		if w.Port < 1 || w.Port > 65535 {
			errs = append(errs, fmt.Errorf("spec.web: port %d is not a port", w.Port))
		}
	}
	if b := t.Spec.BotCheck; b != nil {
		switch svc, port := t.BotCheckTarget(); {
		case (b.Service == "") != (b.Port == 0):
			errs = append(errs, errors.New("spec.botCheck: service and port go together"))
		case svc == "":
			errs = append(errs, errors.New("spec.botCheck: needs spec.web or botCheck.service and port, what Anubis goes in front of"))
		case !hasService(doc.Services, svc):
			errs = append(errs, fmt.Errorf("spec.botCheck: service %q is not in %s", svc, t.Spec.Compose))
		case port < 1 || port > 65535:
			errs = append(errs, fmt.Errorf("spec.botCheck: port %d is not a port", port))
		}
		for _, p := range b.Allow {
			if _, err := regexp.Compile(p); err != nil || p == "" {
				errs = append(errs, fmt.Errorf("spec.botCheck.allow: %q is not a regular expression", p))
			}
		}
	}
	for i, h := range t.Spec.Hardware {
		for _, name := range h.Services {
			if _, ok := doc.Services[name]; !ok {
				errs = append(errs, fmt.Errorf("spec.hardware[%d]: service %q is not in %s", i, name, t.Spec.Compose))
			}
		}
	}

	// Every image is pinned and has a policy; every policy is used.
	used := map[string]bool{}
	for name, svc := range doc.Services {
		if svc.Image == "" {
			errs = append(errs, fmt.Errorf("%s: service %s has no image (templates do not build)", t.Spec.Compose, name))
			continue
		}
		if err := checkImageRef(svc.Image); err != nil {
			errs = append(errs, fmt.Errorf("%s: service %s: %w", t.Spec.Compose, name, err))
		}
		img := ImageName(svc.Image)
		used[img] = true
		if !slices.ContainsFunc(t.Spec.Images, func(i Image) bool { return i.Name == img }) {
			errs = append(errs, fmt.Errorf("%s: service %s uses %s, which has no entry in spec.images", t.Spec.Compose, name, img))
		}
	}
	for _, i := range t.Spec.Images {
		if i.Name != "" && !used[i.Name] {
			errs = append(errs, fmt.Errorf("spec.images %q is not used by %s", i.Name, t.Spec.Compose))
		}
	}

	// On NepFleet's API network, "nepfleet" is the API: a stack that also
	// answered to it would receive other stacks' tokens.
	for _, name := range slices.Sorted(maps.Keys(doc.Services)) {
		svc := doc.Services[name]
		for _, n := range serviceNetworks(svc.Networks) {
			if doc.Networks[n].Name != "${NEPFLEET_API_NETWORK}" {
				continue
			}
			if name == "nepfleet" || svc.ContainerName == "nepfleet" {
				errs = append(errs, fmt.Errorf("%s: service %s is on NepFleet's API network and must not be called nepfleet", t.Spec.Compose, name))
			}
			if m, ok := svc.Networks.(map[string]any); ok {
				if cfg, ok := m[n].(map[string]any); ok && cfg["aliases"] != nil {
					errs = append(errs, fmt.Errorf("%s: service %s: no aliases on NepFleet's API network", t.Spec.Compose, name))
				}
			}
		}
	}

	// Integration badges must be true: a flag needs its labels, labels need their flag.
	keys := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(doc.Services)) {
		svc := doc.Services[name]
		for _, k := range labelKeys(svc.Labels) {
			keys[k] = true
		}
		labels := labelValues(svc.Labels)
		for _, err := range checkMetrics(labels) {
			errs = append(errs, fmt.Errorf("%s: service %s: %w", t.Spec.Compose, name, err))
		}
		// Prometheus scrapes over the ingress network (one address per
		// container), so services with metrics must be on it.
		if _, ok := labels[metricsPrefix+"port"]; ok {
			onIngress := false
			for _, n := range serviceNetworks(svc.Networks) {
				if doc.Networks[n].Name == "${NEPFLEET_INGRESS_NETWORK}" {
					onIngress = true
				}
			}
			if !onIngress {
				errs = append(errs, fmt.Errorf("%s: service %s has %sport but is not on the ingress network (name: ${NEPFLEET_INGRESS_NETWORK}), where Prometheus scrapes", t.Spec.Compose, name, metricsPrefix))
			}
		}
	}
	for _, in := range []struct {
		flag   string
		on     bool
		match  func(string) bool
		labels string
	}{
		{"ingress", t.Spec.Supports.Ingress, func(k string) bool {
			return k == "caddy" || strings.HasPrefix(k, "caddy.") || strings.HasPrefix(k, "caddy_")
		}, "caddy"},
		{"monitoring", t.Spec.Supports.Monitoring, func(k string) bool { return strings.HasPrefix(k, "kuma.") }, "kuma.*"},
		{"dashboard", t.Spec.Supports.Dashboard, func(k string) bool { return strings.HasPrefix(k, "homepage.") }, "homepage.*"},
		{"metrics", t.Spec.Supports.Metrics, func(k string) bool { return strings.HasPrefix(k, metricsPrefix) }, metricsPrefix + "port"},
	} {
		has := false
		for k := range keys {
			if in.match(k) {
				has = true
				break
			}
		}
		switch {
		case in.on && !has:
			errs = append(errs, fmt.Errorf("supports.%s is true, but no service has %s labels", in.flag, in.labels))
		case !in.on && has:
			errs = append(errs, fmt.Errorf("services have %s labels, but supports.%s is false", in.labels, in.flag))
		}
	}

	seen := map[string]bool{}
	for _, m := range composeRe.FindAllSubmatchIndex(raw, -1) {
		if m[0] > 0 && raw[m[0]-1] == '$' {
			continue // $${VAR} is an escaped literal, not interpolation
		}
		if v := string(raw[m[2]:m[3]]); !declared[v] && !seen[v] {
			seen[v] = true
			errs = append(errs, fmt.Errorf("%s uses ${%s}, which is neither an input, a generated value nor a builtin", t.Spec.Compose, v))
		}
	}
	return errs
}

const metricsPrefix = "nepfleet.metrics."

var portRe = regexp.MustCompile(`^[1-9][0-9]{0,4}$`)

var interpolated = regexp.MustCompile(`^\$\{[A-Za-z_][A-Za-z0-9_]*\}$`)

// checkMetrics validates one service's nepfleet.metrics.* labels: a port
// (a number or one ${VAR}), an optional absolute path and http(s) scheme.
func checkMetrics(labels map[string]string) []error {
	var errs []error
	has := false
	for k, v := range labels {
		key, ok := strings.CutPrefix(k, metricsPrefix)
		if !ok {
			continue
		}
		has = true
		switch key {
		case "port":
			if n, err := strconv.Atoi(v); (!portRe.MatchString(v) || err != nil || n > 65535) && !interpolated.MatchString(v) {
				errs = append(errs, fmt.Errorf("%s%s must be a port number, got %q", metricsPrefix, key, v))
			}
		case "path":
			if !strings.HasPrefix(v, "/") {
				errs = append(errs, fmt.Errorf("%s%s must start with /, got %q", metricsPrefix, key, v))
			}
		case "scheme":
			if v != "http" && v != "https" {
				errs = append(errs, fmt.Errorf("%s%s must be http or https, got %q", metricsPrefix, key, v))
			}
		default:
			errs = append(errs, fmt.Errorf("unknown label %s (port, path and scheme are known)", k))
		}
	}
	if _, ok := labels[metricsPrefix+"port"]; has && !ok {
		errs = append(errs, fmt.Errorf("%sport is required with the other %s* labels", metricsPrefix, metricsPrefix))
	}
	slices.SortFunc(errs, func(a, b error) int { return strings.Compare(a.Error(), b.Error()) })
	return errs
}

// serviceNetworks lists a service's networks, written as a list or a map.
func serviceNetworks(n any) []string {
	var out []string
	switch l := n.(type) {
	case []any:
		for _, x := range l {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
	case map[string]any:
		for k := range l {
			out = append(out, k)
		}
	}
	return out
}

// labelValues reads both compose label forms into a map.
func labelValues(labels any) map[string]string {
	out := map[string]string{}
	switch l := labels.(type) {
	case map[string]any:
		for k, v := range l {
			if v == nil {
				out[k] = "" // a key without a value
				continue
			}
			out[k] = fmt.Sprint(v)
		}
	case []any:
		for _, item := range l {
			if s, ok := item.(string); ok {
				k, v, _ := strings.Cut(s, "=")
				out[k] = v
			}
		}
	}
	return out
}

// labelKeys accepts both compose label forms: a map or a "k=v" list.
func labelKeys(labels any) []string {
	var out []string
	switch l := labels.(type) {
	case map[string]any:
		for k := range l {
			out = append(out, k)
		}
	case []any:
		for _, item := range l {
			if s, ok := item.(string); ok {
				k, _, _ := strings.Cut(s, "=")
				out = append(out, k)
			}
		}
	}
	return out
}

// ImageName strips tag and digest from an image reference.
func ImageName(ref string) string {
	name, _, _ := strings.Cut(ref, "@")
	if i := strings.LastIndex(name, ":"); i > strings.LastIndex(name, "/") {
		name = name[:i]
	}
	return name
}

func checkImageRef(ref string) error {
	if ref == "" {
		return errors.New("empty image ref")
	}
	name, _, digested := strings.Cut(ref, "@")
	last := name[strings.LastIndex(name, "/")+1:]
	_, tag, tagged := strings.Cut(last, ":")
	if !tagged && !digested {
		return fmt.Errorf("%q has no tag; pin one so updates are deliberate", ref)
	}
	if tag == "latest" {
		return fmt.Errorf("%q uses :latest; pin a version tag", ref)
	}
	return nil
}

func local(p string) bool {
	return p != "" && filepath.IsLocal(p)
}

// deviceRe allows the characters of real device names (including
// /dev/serial/by-id names) but not ":", which compose's device syntax
// splits on, nor "$", whitespace or newlines.
var deviceRe = regexp.MustCompile(`^/dev/[A-Za-z0-9._+@/-]+$`)

// ValidDevice reports a clean device path under /dev.
func ValidDevice(p string) bool {
	return deviceRe.MatchString(p) && p == filepath.Clean(p)
}

func hasService[V any](services map[string]V, name string) bool {
	_, ok := services[name]
	return ok
}
