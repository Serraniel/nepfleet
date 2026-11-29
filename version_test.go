// SPDX-License-Identifier: AGPL-3.0-or-later

package nepfleet

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestVersion(t *testing.T) {
	var m map[string]string
	if err := json.Unmarshal(manifest, &m); err != nil {
		t.Fatal(err)
	}
	next := NextRelease()
	if !releaseRe.MatchString(next) || next == m["."] || !strings.HasSuffix(next, ".0") {
		t.Fatalf("NextRelease() = %q after %q", next, m["."])
	}
	defer func(f func() string) { moduleVersion = f }(moduleVersion)
	moduleVersion = func() string { return "(devel)" }
	for build, want := range map[string]string{
		"v0.3.4": "0.3.4", "0.3.4": "0.3.4", "v1.2.0": "1.2.0",
		"edge": next, "dev": next, "": next, "v0.4.0-rc.1": next, "sha-abc1234": next,
	} {
		if got := Version(build); got != want {
			t.Errorf("Version(%q) = %q, want %q", build, got, want)
		}
	}

	// go install …@version: no version of its own, the module's instead.
	for mod, want := range map[string]string{
		"v0.5.1":                               "0.5.1",
		"v0.3.5-0.20261129093000-abcdef123456": next, // a commit (go install …@main)
		"v0.5.0-rc.1":                          next,
		"(devel)":                              next,
		"":                                     next,
	} {
		moduleVersion = func() string { return mod }
		if got := Version("dev"); got != want {
			t.Errorf("module %q: Version(dev) = %q, want %q", mod, got, want)
		}
	}
	moduleVersion = func() string { return "v0.5.1" }
	if got := Version("edge"); got != "0.5.1" {
		t.Errorf("edge from a tagged module: %q", got)
	}
	if got := Version("v0.4.0"); got != "0.4.0" {
		t.Errorf("the build's own version wins: %q", got)
	}
}
