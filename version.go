// SPDX-License-Identifier: AGPL-3.0-or-later

package nepfleet

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"runtime/debug"
	"strconv"
)

// manifest is release-please's record of the last release.
//
//go:embed .release-please-manifest.json
var manifest []byte

var releaseRe = regexp.MustCompile(`^v?(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$`)

// Version is the release a build counts as when templates ask for a minimum
// NepFleet version (spec.requires.nepfleet). A release build is its own
// version (with or without a leading v). Anything else (edge, dev, a local
// build) is built from main, which has every feature released so far and
// those of the next release: it counts as that next release, the minor after
// the last one. release-please makes a release with new features a minor
// (also below 1.0), so templates that need main's features ask for exactly
// that version.
//
// A build without a version of its own (go install …@vX.Y.Z sets none) is
// the release its module version names, when that is a release tag rather
// than a pseudo-version of a commit.
func Version(build string) string {
	if m := releaseRe.FindStringSubmatch(build); m != nil {
		return m[1] + "." + m[2] + "." + m[3]
	}
	if m := moduleRe.FindStringSubmatch(moduleVersion()); m != nil {
		return m[1] + "." + m[2] + "." + m[3]
	}
	return NextRelease()
}

// moduleRe is a release tag as a module version.
var moduleRe = regexp.MustCompile(`^v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$`)

// moduleVersion is the main module's version as the go command recorded it:
// vX.Y.Z for go install …@vX.Y.Z, a pseudo-version for a commit, (devel) for
// a build from a checkout.
var moduleVersion = func() string {
	if bi, ok := debug.ReadBuildInfo(); ok {
		return bi.Main.Version
	}
	return ""
}

// NextRelease is the minor after the last release in the manifest.
func NextRelease() string {
	var m map[string]string
	if err := json.Unmarshal(manifest, &m); err != nil {
		panic(fmt.Sprintf("release-please manifest: %v", err))
	}
	last := releaseRe.FindStringSubmatch(m["."])
	if last == nil {
		panic(fmt.Sprintf("release-please manifest: %q is not a release", m["."]))
	}
	minor, _ := strconv.Atoi(last[2])
	return fmt.Sprintf("%s.%d.0", last[1], minor+1)
}
