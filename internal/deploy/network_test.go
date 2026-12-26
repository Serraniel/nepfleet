// SPDX-License-Identifier: AGPL-3.0-or-later

package deploy

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

// noNetworks has no networks yet: inspect fails, create is recorded. With
// noIPv6, the daemon refuses --ipv6.
type noNetworks struct {
	created []string
	noIPv6  bool
}

func (n *noNetworks) Run(_ context.Context, _ string, args ...string) ([]byte, error) {
	if len(args) > 1 && args[1] == "inspect" {
		return nil, errors.New("no such network")
	}
	n.created = append(n.created, strings.Join(args, " "))
	if n.noIPv6 && slices.Contains(args, "--ipv6") {
		return nil, errors.New("IPv6 is not supported")
	}
	return nil, nil
}

func TestEnsureNetwork(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		swarm, internal, noIPv6 bool
		want                    []string
	}{
		{false, false, false, []string{"network create --ipv6 nepfleet_ingress"}},
		// A daemon without IPv6: the network as before.
		{false, false, true, []string{"network create --ipv6 nepfleet_ingress", "network create nepfleet_ingress"}},
		{true, false, false, []string{"network create --driver overlay --attachable nepfleet_ingress"}},
		{false, true, false, []string{"network create --internal nepfleet_api"}},
		{true, true, false, []string{"network create --driver overlay --attachable --internal nepfleet_api"}},
	} {
		r := &noNetworks{noIPv6: c.noIPv6}
		name := "nepfleet_ingress"
		if c.internal {
			name = "nepfleet_api"
		}
		if err := ensureNetwork(ctx, r, name, c.swarm, c.internal, nil); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(r.created, c.want) {
			t.Errorf("swarm %v internal %v noIPv6 %v: %v, want %q", c.swarm, c.internal, c.noIPv6, r.created, c.want)
		}
	}
	// A host without public IPv6: none on the network either.
	r := &noNetworks{}
	if err := ensureNetwork(ctx, r, "nepfleet_ingress", false, false, func(context.Context) bool { return false }); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.created, []string{"network create nepfleet_ingress"}) {
		t.Errorf("no IPv6 on the host: %v", r.created)
	}
}
