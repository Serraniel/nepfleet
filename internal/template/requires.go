// SPDX-License-Identifier: AGPL-3.0-or-later

package template

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/Serraniel/nepfleet"
)

// Requires is what a template needs to run.
type Requires struct {
	// NepFleet is the oldest NepFleet release that runs the template, as
	// ">=X.Y.Z". template validate says when the template uses something
	// newer. An older NepFleet doesn't offer the template, and keeps stacks on
	// the template version they have.
	NepFleet string `yaml:"nepfleet" schema:"required;pattern=^>=(0|[1-9]\\d*)\\.(0|[1-9]\\d*)\\.(0|[1-9]\\d*)$" json:"nepfleet"`
}

// NepFleetVersion is the release this NepFleet counts as for
// spec.requires.nepfleet (nepfleet.Version). The command sets it from its
// build; until then it is the next release, as for a build from main.
var NepFleetVersion = nepfleet.Version("")

// requiresSince is the release that reads spec.requires. Older releases
// refuse it as an unknown field, so a template that needs nothing newer
// leaves it out, and one that sets it needs at least this release.
const requiresSince = "0.4.0"

// baseRelease is the first release: what every NepFleet runs.
const baseRelease = "0.1.0"

// Feature releases: the release that brought each template feature that came
// after the first one. A new feature takes the next release, the minor after
// the one in .release-please-manifest.json (nepfleet.NextRelease): that is
// what release-please makes of a feat commit, and what builds from main count
// as, so templates can use it before it is released.
var (
	builtinSince = map[string]string{
		"NEPFLEET_DOCKER_GID":        "0.4.0",
		"NEPFLEET_API_URL":           "0.4.0",
		"NEPFLEET_API_HOST":          "0.4.0",
		"NEPFLEET_API_NETWORK":       "0.4.0",
		"NEPFLEET_SMTP_HOST":         "0.4.0",
		"NEPFLEET_SMTP_PORT":         "0.4.0",
		"NEPFLEET_SMTP_USER":         "0.4.0",
		"NEPFLEET_SMTP_PASSWORD":     "0.4.0",
		"NEPFLEET_SMTP_FROM":         "0.4.0",
		"NEPFLEET_SMTP_TLS":          "0.4.0",
		"NEPFLEET_SMTP_IMPLICIT_TLS": "0.4.0",
		"NEPFLEET_SMTP_STARTTLS":     "0.4.0",
		OIDCEnabled:                  "0.4.0",
		OIDCIssuer:                   "0.4.0",
		OIDCClientID:                 "0.4.0",
		OIDCClientSecret:             "0.4.0",
		OIDCScopes:                   "0.4.0",
	}
	// valueSince: per field that takes one of a list of values, the values
	// that came after the first release (valueFields lists the fields).
	valueSince = map[string]map[string]string{
		"spec.generate[].kind": {
			KindNotifyToken:  "0.4.0",
			KindMetricsToken: "0.4.0",
			KindBcrypt:       "0.4.0",
		},
	}
	// valueFields are the fields that take one of a list of values: the
	// list, and the values a template uses.
	valueFields = []struct {
		name   string
		values []string
		used   func(*Template) []string
	}{
		{"metadata.tier", tiers, func(t *Template) []string { return []string{t.Metadata.Tier} }},
		{"spec.images[].track", tracks, func(t *Template) []string {
			return each(t.Spec.Images, func(i Image) string { return i.Track })
		}},
		{"spec.inputs[].type", inputTypes, func(t *Template) []string {
			return each(t.Spec.Inputs, func(in Input) string { return in.Type })
		}},
		{"spec.inputs[].default (gpu)", gpuKinds, func(t *Template) []string {
			var out []string
			for _, in := range t.Spec.Inputs {
				if in.Type == "gpu" && in.Default != "" {
					out = append(out, in.Default)
				}
			}
			return out
		}},
		{"spec.generate[].kind", generateKinds, func(t *Template) []string {
			return each(t.Spec.Generate, func(g Generate) string { return g.Kind })
		}},
		{"spec.generate[].encoding", encodings, func(t *Template) []string {
			return each(t.Spec.Generate, func(g Generate) string { return g.Encoding })
		}},
		{"spec.migrations[].backup", backups, func(t *Template) []string {
			return each(t.Spec.Migrations, func(m Migration) string { return m.Backup })
		}},
		{"spec.migrations[].rollback", rollbacks, func(t *Template) []string {
			return each(t.Spec.Migrations, func(m Migration) string { return m.Rollback })
		}},
	}
	// specFeatures are the template.yaml features, each with how to tell a
	// template uses it.
	specFeatures = []struct {
		name, since string
		uses        func(*Spec) bool
	}{
		{"spec.requires", requiresSince, func(s *Spec) bool { return s.Requires != nil }},
		{"spec.oidc", "0.4.0", func(s *Spec) bool { return s.OIDC != nil }},
		{"spec.inputs[].helpFrom", "0.4.0", func(s *Spec) bool {
			return slices.ContainsFunc(s.Inputs, func(in Input) bool { return in.HelpFrom != "" || len(in.Help) > 0 })
		}},
		{"spec.migrations[].steps[].timeout", "0.4.0", func(s *Spec) bool {
			return slices.ContainsFunc(s.Migrations, func(m Migration) bool {
				return slices.ContainsFunc(m.Steps, func(st Step) bool { return st.Timeout != "" })
			})
		}},
		{"spec.files[].keep", "0.2.0", func(s *Spec) bool {
			return slices.ContainsFunc(s.Files, func(f File) bool { return f.Keep })
		}},
	}
)

// MinNepFleet is the oldest release that runs the template, by the features
// it uses, and those features. It reads the compose file and spec.files for
// built-ins, so the template needs its directory.
func (t *Template) MinNepFleet() (string, []string) {
	base, _ := parseSemver(baseRelease)
	oldest, why := base, []string{}
	need := func(since, feature string) {
		v, err := parseSemver(since)
		if err != nil {
			panic(err) // the tables above
		}
		switch c := v.compare(oldest); {
		case c > 0:
			oldest, why = v, []string{feature}
		case c == 0 && v != base && !slices.Contains(why, feature):
			why = append(why, feature)
		}
	}
	for _, f := range specFeatures {
		if f.uses(&t.Spec) {
			need(f.since, f.name)
		}
	}
	for _, f := range valueFields {
		for _, v := range f.used(t) {
			if since, ok := valueSince[f.name][v]; ok {
				need(since, f.name+" "+v)
			}
		}
	}
	for _, v := range t.usedVariables() {
		if since, ok := builtinSince[v]; ok {
			need(since, "${"+v+"}")
		}
	}
	return oldest.String(), why
}

// each is one string of every item.
func each[T any](items []T, f func(T) string) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, f(it))
	}
	return out
}

// varRef matches what Compose interpolates, as render reads it: ${NAME…}
// and $NAME. $$ is an escaped dollar, not a reference.
var varRef = regexp.MustCompile(`\$\$|\$\{([A-Za-z_][A-Za-z0-9_]*)|\$([A-Za-z_][A-Za-z0-9_]*)`)

// String is a release's version, without a pre-release.
func (v semver) String() string { return fmt.Sprintf("%d.%d.%d", v.major, v.minor, v.patch) }

// usedVariables are the variables the compose file and spec.files refer to,
// in the order found, each once.
func (t *Template) usedVariables() []string {
	var out []string
	if t.Dir == "" {
		return out
	}
	for _, name := range t.renderedSources() {
		raw, err := os.ReadFile(filepath.Join(t.Dir, name))
		if err != nil {
			continue // reported by the compose and files checks
		}
		for _, m := range varRef.FindAllSubmatch(raw, -1) {
			v := string(m[1]) + string(m[2])
			if v != "" && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
	}
	return out
}

// requiredRe is spec.requires.nepfleet.
var requiredRe = regexp.MustCompile(`^>=((0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*))$`)

// minimum is the version in a spec.requires.nepfleet value.
func minimum(req string) (semver, error) {
	m := requiredRe.FindStringSubmatch(strings.TrimSpace(req))
	if m == nil {
		return semver{}, fmt.Errorf("%q must be >= and a release, like \">=%s\"", req, requiresSince)
	}
	return parseSemver(m[1])
}

// checkRequires: spec.requires.nepfleet is set when the template needs a
// release that reads it, and to no less than what the template uses.
func (t *Template) checkRequires() []error {
	need, why := t.MinNepFleet()
	needV, _ := parseSemver(need)
	since, _ := parseSemver(requiresSince)
	uses := strings.Join(why, ", ")
	if t.Spec.Requires == nil {
		if needV.compare(since) < 0 {
			return nil // nothing an older release can't read
		}
		return []error{fmt.Errorf("spec.requires.nepfleet is missing: NepFleet %s is the first release with %s; set it to \">=%s\"", need, uses, need)}
	}
	have, err := minimum(t.Spec.Requires.NepFleet)
	if err != nil {
		return []error{fmt.Errorf("spec.requires.nepfleet: %w", err)}
	}
	if have.compare(needV) < 0 {
		return []error{fmt.Errorf("spec.requires.nepfleet is %q, but NepFleet %s is the first release with %s; set it to \">=%s\"", t.Spec.Requires.NepFleet, need, uses, need)}
	}
	return nil
}

// NeedsNewerError is a template this NepFleet can't run: it asks for a newer
// release, or has fields this one doesn't know.
type NeedsNewerError struct {
	// Name and Version are the template's, as far as they can be read.
	Name, Version string
	// Needs is the release it asks for; empty when it doesn't say, and
	// template.yaml has fields this release doesn't know (Unknown).
	Needs   string
	Running string
	Unknown error
}

// Error says it plainly, with what to do.
func (e *NeedsNewerError) Error() string {
	what := strings.TrimSpace(e.Name + " " + e.Version)
	if e.Needs != "" {
		return fmt.Sprintf("%s needs NepFleet %s or newer; this is %s. Update NepFleet to get it.", what, e.Needs, e.Running)
	}
	return fmt.Sprintf("%s needs a newer NepFleet: this one (%s) doesn't know %s. Update NepFleet to get it.", what, e.Running, unknownFields(e.Unknown))
}

// Unwrap is the strict decode's error, for fields this release doesn't know.
func (e *NeedsNewerError) Unwrap() error { return e.Unknown }

// unknownFields lists the fields of a strict decode's error, as
// "line 20: field oidc".
func unknownFields(err error) string {
	var te *yaml.TypeError
	if !errors.As(err, &te) {
		return "all of template.yaml"
	}
	var out []string
	for _, m := range te.Errors {
		f, _, _ := strings.Cut(m, " not found in type")
		out = append(out, f)
	}
	return strings.Join(out, ", ")
}

// olderRelease: v is a release before the next one, so newer releases may
// exist.
func olderRelease(v string) bool {
	running, err := parseSemver(v)
	next, nerr := parseSemver(nepfleet.NextRelease())
	return err == nil && nerr == nil && running.compare(next) < 0
}

// onlyUnknownFields: a strict decode failed only for fields it doesn't know.
func onlyUnknownFields(err error) bool {
	var te *yaml.TypeError
	if !errors.As(err, &te) || len(te.Errors) == 0 {
		return false
	}
	for _, m := range te.Errors {
		if !strings.Contains(m, " not found in type ") {
			return false
		}
	}
	return true
}

// decodeRunnable decodes template.yaml strictly, after reading what it says
// about itself leniently: a template that asks for a newer NepFleet is that,
// not whatever this release can't read in it. One that doesn't say, with
// fields this release doesn't know, is a NeedsNewerError without Needs.
func decodeRunnable(raw []byte, path string, t *Template) error {
	var peek struct {
		Metadata struct {
			Name string `yaml:"name"`
		} `yaml:"metadata"`
		Spec struct {
			Version  string `yaml:"version"`
			Requires struct {
				NepFleet string `yaml:"nepfleet"`
			} `yaml:"requires"`
		} `yaml:"spec"`
	}
	_ = yaml.Unmarshal(raw, &peek) // a bad file: the strict decode says why
	nn := &NeedsNewerError{Name: peek.Metadata.Name, Version: peek.Spec.Version, Running: NepFleetVersion}
	if req := peek.Spec.Requires.NepFleet; req != "" {
		want, err := minimum(req)
		running, rerr := parseSemver(NepFleetVersion)
		if err == nil && rerr == nil && running.compare(want) < 0 {
			nn.Needs = want.String()
			return nn
		}
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(t); err != nil {
		err = fmt.Errorf("%s: %w", path, err)
		// Only a release has newer ones whose fields it may not know. To a
		// build from main (the next release) they are typos: invalid.
		if onlyUnknownFields(err) && olderRelease(NepFleetVersion) {
			nn.Unknown = err
			return nn
		}
		return err
	}
	return nil
}
