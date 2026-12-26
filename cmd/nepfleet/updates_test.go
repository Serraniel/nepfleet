// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"strings"
	"testing"
)

func TestPrintUpdates(t *testing.T) {
	var b strings.Builder
	printUpdates(&b, []imageUpdate{
		{Stack: "jf", Image: "jellyfin/jellyfin", Track: "minor", Current: "10.11.11", Next: "10.12.0", Beyond: "11.0.0"},
		{Stack: "jf", Image: "postgres", Track: "minor", Current: "18-alpine", Rebuilt: true},
		{Stack: "m", Image: "mealie", Track: "minor", Current: "v3.30.0"},
		{Stack: "x", Image: "private/app", Track: "minor", Current: "1", Error: "couldn't list its tags: 401"},
	}, false)
	out := b.String()
	for _, want := range []string{"10.11.11 → 10.12.0 within track minor", "11.0.0 is out, beyond track minor", ":18-alpine was rebuilt upstream (nepfleet apply --update-lock jf)", "⚠ couldn't list its tags: 401"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "mealie") {
		t.Errorf("a current image is listed:\n%s", out)
	}
	for _, c := range []struct {
		all     []imageUpdate
		partial bool
		want    string
	}{
		{nil, false, "all images are current\n"},
		// Stacks that couldn't be checked aren't called current.
		{nil, true, "no stack could be checked\n"},
		{[]imageUpdate{{Stack: "m", Image: "mealie", Current: "v3"}}, true, "the images of the stacks that could be checked are current\n"},
	} {
		b.Reset()
		printUpdates(&b, c.all, c.partial)
		if b.String() != c.want {
			t.Errorf("%v partial %v: %q, want %q", c.all, c.partial, b.String(), c.want)
		}
	}
}
