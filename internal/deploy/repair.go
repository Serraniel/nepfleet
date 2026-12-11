// SPDX-License-Identifier: AGPL-3.0-or-later

package deploy

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/Serraniel/nepfleet/internal/render"
)

// Repairable are the findings Repair puts right: containers that are gone,
// and running ones with other settings than the repository's. The rest is
// only reported, because it can be meant:
//   - a stopped container: someone stopped it, or a backup is running
//   - another image: neptide updated it
//   - an unknown container in the project: not NepFleet's to remove
//   - only another compose hash: a new version of compose hashes differently
//   - on swarm, anything but a missing service
func Repairable(found []Finding) []Finding {
	var out []Finding
	for _, f := range found {
		if f.Repair {
			out = append(out, f)
		}
	}
	return out
}

// Repair brings a stack whose files are in place back to what they say, for
// the findings of Verify. It touches only the services found, and leaves the
// images the others run alone.
func Repair(ctx context.Context, r Runner, stack, mode, dir string, out *render.Output, pins map[string]string, found []Finding, wait time.Duration) error {
	names := map[string]bool{}
	for _, f := range Repairable(found) {
		if f.Service == "" { // nothing of the stack is left
			return up(ctx, r, stack, mode, dir, pins, wait, out)
		}
		names[f.Service] = true
	}
	if len(names) == 0 {
		return nil
	}
	if mode == "swarm" {
		// docker stack deploy takes the whole stack: keep the others' images.
		keep := maps.Clone(pins)
		if keep == nil {
			keep = map[string]string{}
		}
		maps.Copy(keep, (&runningFirst{r: r, stack: stack, swarm: true}).collect(ctx))
		return up(ctx, r, stack, mode, dir, keep, wait, out)
	}
	raw, err := r.Run(ctx, dir, compose(stack, dir, "config", "--format", "yaml")...)
	if err != nil {
		return err
	}
	want, err := parseWant(raw)
	if err != nil {
		return err
	}
	services := slices.Sorted(maps.Keys(names))
	for _, name := range services {
		img := want.Services[name].Image
		if pins[img] == "" {
			continue
		}
		// An image still here is what the stack ran last, also when neptide
		// moved its tag on. Only a lost one comes from the pin.
		if _, err := r.Run(ctx, "", "image", "inspect", "--format", "{{.Id}}", img); err != nil {
			if err := pinLocal(ctx, r, img, pins[img]); err != nil {
				return fmt.Errorf("pin %s: %w", img, err)
			}
		}
	}
	// --force-recreate: compose's own check misses a network that was
	// disconnected by hand.
	args := append([]string{"up", "--detach", "--no-deps", "--force-recreate", "--wait", "--wait-timeout", fmt.Sprint(int(wait.Seconds()))}, services...)
	_, err = r.Run(ctx, dir, compose(stack, dir, args...)...)
	return err
}
