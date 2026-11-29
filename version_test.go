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
	for build, want := range map[string]string{
		"v0.3.4": "0.3.4", "0.3.4": "0.3.4", "v1.2.0": "1.2.0",
		"edge": next, "dev": next, "": next, "v0.4.0-rc.1": next, "sha-abc1234": next,
	} {
		if got := Version(build); got != want {
			t.Errorf("Version(%q) = %q, want %q", build, got, want)
		}
	}
}
