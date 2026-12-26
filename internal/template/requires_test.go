// SPDX-License-Identifier: AGPL-3.0-or-later

package template

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Serraniel/nepfleet"
)

// The first release's built-ins, generate kinds and template.yaml fields:
// anything else needs an entry in the feature tables of requires.go.
var (
	firstBuiltins = []string{"NEPFLEET_STACK", "NEPFLEET_INGRESS_NETWORK", "TZ", "NEPFLEET_AGE_RECIPIENTS", "NEPFLEET_NO_BACKUP_VOLUMES", "NEPFLEET_URL"}
	// firstValues: per field of valueFields, the first release's values.
	firstValues = map[string][]string{
		"metadata.tier":               {"system", "app"},
		"spec.images[].track":         {"patch", "minor", "major"},
		"spec.inputs[].type":          {"string", "text", "secret", "hostname", "url", "email", "int", "bool", "enum", "path", "device", "gpu"},
		"spec.inputs[].default (gpu)": {"none", "intel", "amd", "nvidia"},
		"spec.generate[].kind":        {"secret"},
		"spec.generate[].encoding":    {"", "base64url", "hex", "alnum"},
		"spec.migrations[].backup":    {"required", "recommended", "none"},
		"spec.migrations[].rollback":  {"restore", "revert"},
	}
	firstFields = []string{
		"apiVersion", "kind", "metadata", "metadata.name", "metadata.title", "metadata.description", "metadata.tier",
		"metadata.category", "metadata.homepage", "metadata.source", "metadata.icon",
		"spec", "spec.version", "spec.compose", "spec.images", "spec.images[].name", "spec.images[].track",
		"spec.supports", "spec.supports.swarm", "spec.supports.arm64", "spec.supports.ingress", "spec.supports.monitoring",
		"spec.supports.statusPage", "spec.supports.dashboard", "spec.supports.logs", "spec.supports.autoUpdate",
		"spec.supports.backup", "spec.supports.sso", "spec.supports.metrics",
		"spec.inputs", "spec.inputs[].name", "spec.inputs[].type", "spec.inputs[].title", "spec.inputs[].description",
		"spec.inputs[].required", "spec.inputs[].default", "spec.inputs[].options", "spec.inputs[].pattern",
		"spec.egress", "spec.egress[].host", "spec.egress[].why",
		"spec.generate", "spec.generate[].name", "spec.generate[].kind", "spec.generate[].length", "spec.generate[].encoding",
		"spec.files", "spec.files[].src", "spec.files[].dest",
		"spec.volumes", "spec.volumes[].name", "spec.volumes[].backup", "spec.volumes[].snapshot", "spec.volumes[].shared",
		"spec.migrations", "spec.migrations[].from", "spec.migrations[].to", "spec.migrations[].description",
		"spec.migrations[].backup", "spec.migrations[].rollback", "spec.migrations[].steps",
		"spec.migrations[].steps[].name", "spec.migrations[].steps[].service", "spec.migrations[].steps[].run",
		"spec.migrations[].steps[].deploy", "spec.migrations[].steps[].wait",
		"spec.hardware", "spec.hardware[].input", "spec.hardware[].services", "spec.hardware[].target",
		"spec.web", "spec.web.service", "spec.web.port",
		"spec.botCheck", "spec.botCheck.allow", "spec.botCheck.supported", "spec.botCheck.service", "spec.botCheck.port",
	}
	// laterFields are the fields the feature tables cover, by the feature
	// that names them.
	laterFields = map[string]string{
		"spec.files[].keep":      "spec.files[].keep",
		"spec.inputs[].helpFrom": "spec.inputs[].helpFrom",
		"spec.inputs[].help":     "spec.inputs[].helpFrom",
		"spec.generate[].from":   "spec.generate[].kind " + KindBcrypt,
		"spec.oidc":              "spec.oidc",
		"spec.requires":          "spec.requires",

		"spec.migrations[].steps[].timeout": "spec.migrations[].steps[].timeout",
	}
)

// yamlFields lists a type's template.yaml fields, as dotted paths, and the
// schema tag of each.
func yamlFields(t reflect.Type, prefix string) []string {
	var out []string
	for _, f := range taggedFields(t, prefix) {
		out = append(out, f[0])
	}
	return out
}

// taggedFields is each field's path and schema tag.
func taggedFields(t reflect.Type, prefix string) [][2]string {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
		if t.Kind() == reflect.Slice {
			prefix += "[]"
		}
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil
	}
	var out [][2]string
	for f := range t.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		if name == "" || name == "-" {
			continue
		}
		path := strings.TrimPrefix(prefix+"."+name, ".")
		out = append(out, [2]string{path, f.Tag.Get("schema")})
		out = append(out, taggedFields(f.Type, path)...)
	}
	return out
}

// TestFeatureTables: whatever a template can use that the first release
// didn't have has the release that brought it, at most the next one.
func TestFeatureTables(t *testing.T) {
	next, _ := parseSemver(nepfleet.NextRelease())
	since := func(what, v string) {
		s, err := parseSemver(v)
		if err != nil || s.compare(next) > 0 {
			t.Errorf("%s: release %q is not one up to the next (%s)", what, v, nepfleet.NextRelease())
		}
	}
	for _, b := range Builtins {
		if v, ok := builtinSince[b]; ok {
			since(b, v)
		} else if !slices.Contains(firstBuiltins, b) {
			t.Errorf("built-in %s has no release in builtinSince", b)
		}
	}
	names := map[string]bool{}
	fields := map[string]bool{}
	for _, f := range valueFields {
		fields[f.name] = true
		first, ok := firstValues[f.name]
		if !ok {
			t.Errorf("%s: no first-release values in the test", f.name)
		}
		for _, v := range f.values {
			if s, ok := valueSince[f.name][v]; ok {
				since(f.name+" "+v, s)
				names[f.name+" "+v] = true
			} else if !slices.Contains(first, v) {
				t.Errorf("%s %q came after the first release: add it to valueSince", f.name, v)
			}
		}
	}
	for name := range valueSince {
		if !fields[name] {
			t.Errorf("valueSince %s is not in valueFields", name)
		}
	}
	// Every field with a list of values is in valueFields.
	for _, f := range taggedFields(reflect.TypeFor[Template](), "") {
		if strings.Contains(f[1], "enum=") && !fields[f[0]] {
			t.Errorf("field %s takes a list of values: add it to valueFields", f[0])
		}
	}
	for _, f := range specFeatures {
		since(f.name, f.since)
		names[f.name] = true
	}
	for _, f := range yamlFields(reflect.TypeFor[Template](), "") {
		if feature, ok := laterFields[f]; ok {
			if !names[feature] {
				t.Errorf("field %s: no feature %q", f, feature)
			}
		} else if !slices.Contains(firstFields, f) && !strings.HasPrefix(f, "spec.oidc.") && !strings.HasPrefix(f, "spec.requires.") {
			t.Errorf("field %s came after the first release: add it to specFeatures and laterFields", f)
		}
	}
}

func TestRequires(t *testing.T) {
	dir := copyDemo(t)
	tpl, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if v, why := tpl.MinNepFleet(); v != "0.1.0" || len(why) != 0 {
		t.Errorf("the demo needs %s for %v", v, why)
	}
	if err := tpl.Validate(); err != nil {
		t.Fatal(err)
	}

	// A feature of a release before spec.requires: nothing to declare.
	tpl.Spec.Files = []File{{Src: "compose.yaml", Dest: "x.yaml", Keep: true}}
	if v, why := tpl.MinNepFleet(); v != "0.2.0" || !slices.Equal(why, []string{"spec.files[].keep"}) {
		t.Errorf("keep: %s %v", v, why)
	}
	if err := tpl.Validate(); err != nil {
		t.Errorf("keep without spec.requires: %v", err)
	}

	// Built-ins in the compose file, and generate kinds.
	replaceIn(t, filepath.Join(dir, "compose.yaml"), "      KEY: ${SECRET_KEY}\n", "      KEY: ${SECRET_KEY}\n      MAIL: ${NEPFLEET_SMTP_HOST}\n      LIT: $${NEPFLEET_API_URL} $$NEPFLEET_API_HOST\n      GID: $NEPFLEET_DOCKER_GID\n")
	if tpl, err = Load(dir); err != nil {
		t.Fatal(err)
	}
	tpl.Spec.Generate = append(tpl.Spec.Generate, Generate{Name: "ALERTS", Kind: KindNotifyToken})
	v, why := tpl.MinNepFleet()
	if v != "0.4.0" || !slices.Equal(why, []string{"spec.generate[].kind notify-token", "${NEPFLEET_SMTP_HOST}", "${NEPFLEET_DOCKER_GID}"}) {
		t.Errorf("got %s %v", v, why)
	}
	// A published revision without the declaration still runs here: a stack's
	// lock.yaml may pin one from before templates had to declare it.
	if err := tpl.Validate(); err != nil {
		t.Errorf("a revision this NepFleet runs is refused: %v", err)
	}
	err = tpl.ValidateForPublishing()
	if err == nil || !strings.Contains(err.Error(), `spec.requires.nepfleet is missing: NepFleet 0.4.0 is the first release with spec.generate[].kind notify-token, ${NEPFLEET_SMTP_HOST}, ${NEPFLEET_DOCKER_GID}; set it to ">=0.4.0"`) {
		t.Errorf("missing: %v", err)
	}
	for req, want := range map[string]string{
		">=0.3.4": `spec.requires.nepfleet is ">=0.3.4", but NepFleet 0.4.0 is the first release with`,
		"0.4.0":   `must be >= and a release`,
		">=0.4":   `must be >= and a release`,
		">=0.4.0": "",
		">=0.5.0": "",
	} {
		tpl.Spec.Requires = &Requires{NepFleet: req}
		err := tpl.ValidateForPublishing()
		if (want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v", req, err)
		}
	}

	// spec.requires itself is read from its release on.
	tpl, _ = Load("testdata/demo")
	tpl.Spec.Requires = &Requires{NepFleet: ">=0.2.0"}
	if err := tpl.ValidateForPublishing(); err == nil || !strings.Contains(err.Error(), "first release with spec.requires") {
		t.Errorf("requires below its own release: %v", err)
	}
}

func TestNeedsNewer(t *testing.T) {
	defer func(v string) { NepFleetVersion = v }(NepFleetVersion)
	NepFleetVersion = "0.3.4"
	dir := copyDemo(t)
	path := filepath.Join(dir, "template.yaml")

	replaceIn(t, path, "  version: 1.0.0\n", "  version: 1.0.0\n  requires:\n    nepfleet: \">=0.4.0\"\n  oidc:\n    redirect: /cb\n")
	_, err := Load(dir)
	var nn *NeedsNewerError
	if !errors.As(err, &nn) || nn.Needs != "0.4.0" || nn.Name != "demo" || nn.Version != "1.0.0" ||
		err.Error() != "demo 1.0.0 needs NepFleet 0.4.0 or newer; this is 0.3.4. Update NepFleet to get it." {
		t.Fatalf("too old: %v", err)
	}
	NepFleetVersion = "0.4.0"
	if _, err := Load(dir); err != nil {
		t.Errorf("new enough: %v", err)
	}

	// Without spec.requires, fields a release doesn't know: a newer one's.
	replaceIn(t, path, "  requires:\n    nepfleet: \">=0.4.0\"\n", "  future: {x: 1}\n")
	NepFleetVersion = "0.3.4"
	_, err = Load(dir)
	if !errors.As(err, &nn) || nn.Needs != "" || !strings.Contains(err.Error(), "demo 1.0.0 needs a newer NepFleet: this one (0.3.4) doesn't know line") ||
		!strings.Contains(err.Error(), "field future") || strings.Contains(err.Error(), "not found in type") {
		t.Errorf("unknown field: %v", err)
	}
	// To a build from main, the next release, they are typos.
	NepFleetVersion = nepfleet.NextRelease()
	if _, err = Load(dir); err == nil || errors.As(err, &nn) || !strings.Contains(err.Error(), "field future not found") {
		t.Errorf("unknown field on main: %v", err)
	}
	// Anything else wrong is just that.
	raw, _ := os.ReadFile(path)
	if err := os.WriteFile(path, append(raw, []byte("  version: [\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil || errors.As(err, &nn) {
		t.Errorf("broken yaml: %v", err)
	}
}
