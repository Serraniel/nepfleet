// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/Serraniel/neptide/pkg/snapshot"

	"github.com/Serraniel/nepfleet/internal/api"
	"github.com/Serraniel/nepfleet/internal/deploy"
	"github.com/Serraniel/nepfleet/internal/doctor"
)

// IPv6Fix is what nepfleet doctor --fix takes for the IPv6 check, and the
// doctor's action for it (POST /api/v1/network/ipv6).
const IPv6Fix = "ipv6"

// ipv6Probe is an address on the internet the host's route to which says
// whether it has public IPv6 (Google's resolver; nothing is sent to it).
const ipv6Probe = "2001:4860:4860::8888"

// ingressNet is what NepFleet needs to know of the ingress network.
type ingressNet struct {
	EnableIPv6 bool              `json:"EnableIPv6"`
	Driver     string            `json:"Driver"`
	Labels     map[string]string `json:"Labels"`
	Containers map[string]struct {
		Name string `json:"Name"`
	} `json:"Containers"`
}

func inspectIngress(ctx context.Context, r deploy.Runner, name string) (*ingressNet, error) {
	out, err := r.Run(ctx, "", "network", "inspect", name, "--format", "{{json .}}")
	if err != nil {
		return nil, err
	}
	var n ingressNet
	if err := json.Unmarshal(out, &n); err != nil {
		return nil, fmt.Errorf("network %s: %w", name, err)
	}
	return &n, nil
}

// caddyImage is the image a container of the host's Caddy stack runs: it
// has ip(8), and is on the host whenever the ingress network matters.
func caddyImage(ctx context.Context, r deploy.Runner, e *env) (string, error) {
	s, err := caddyStack(e)
	if err != nil {
		return "", err
	}
	out, err := r.Run(ctx, "", "ps", "--filter", "label=com.docker.compose.project="+s, "--format", "{{.Image}}")
	if err != nil {
		return "", err
	}
	img, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	if img == "" {
		return "", fmt.Errorf("%s doesn't run", s)
	}
	return img, nil
}

// caddyStack is the name of this host's Caddy stack, from the official
// template or any other named caddy.
func caddyStack(e *env) (string, error) {
	all, err := e.fleet.Stacks()
	if err != nil {
		return "", err
	}
	for _, s := range all {
		if ref := s.Spec.Template; ref != nil && ref.Name == "caddy" && (s.Spec.Target == e.host || s.Spec.Target == "local") {
			return s.Metadata.Name, nil
		}
	}
	return "", errors.New("no Caddy stack on this host")
}

// hostIPv6 is the host's source address for public IPv6, or "" when it has
// no route there. It asks the host's network, not this container's: in a
// short-lived container with --network host, from the first of images that
// is there (--pull never: the check downloads nothing).
func hostIPv6(ctx context.Context, r deploy.Runner, images ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	err := errors.New("no image to probe with")
	for _, img := range images {
		var out []byte
		out, err = r.Run(ctx, "", "run", "--rm", "--pull", "never", "--network", "host", "--log-driver", "none",
			"--entrypoint", "ip", img, "-6", "route", "get", ipv6Probe)
		if err == nil {
			return publicSource(out), nil
		}
		if strings.Contains(err.Error(), "unreachable") {
			return "", nil
		}
	}
	return "", err
}

// publicIPv6 is the host's public IPv6 source address, or "": from ip(8)
// when NepFleet runs on the host, else from a probe container of NepFleet's
// own image, one of images, or the backup helper.
func publicIPv6(ctx context.Context, r deploy.Runner, images ...string) (string, error) {
	host := doctor.Host()
	if !host.InContainer {
		return nativeIPv6(ctx)
	}
	if own := doctor.OwnImage(ctx, host); own != "" {
		images = append([]string{own}, images...)
	}
	return hostIPv6(ctx, r, append(images, snapshot.HelperImage)...)
}

// hasPublicIPv6 is deploy.Options.HostIPv6: false when it can't tell.
func hasPublicIPv6(ctx context.Context) bool {
	addr, err := publicIPv6(ctx, deploy.Docker{})
	return err == nil && addr != ""
}

// nativeIPv6 asks this host's ip(8) directly, when NepFleet runs on it.
func nativeIPv6(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "ip", "-6", "route", "get", ipv6Probe).CombinedOutput()
	if err != nil {
		if strings.Contains(string(out), "unreachable") {
			return "", nil
		}
		return "", fmt.Errorf("ip -6 route get: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return publicSource(out), nil
}

// publicSource is the src of an ip -6 route get answer when it is a public
// address: not link-local, not a ULA.
func publicSource(out []byte) string {
	f := strings.Fields(string(out))
	if i := slices.Index(f, "src"); i >= 0 && i+1 < len(f) {
		if src := f[i+1]; !strings.HasPrefix(src, "fe80:") && !strings.HasPrefix(src, "fd") && !strings.HasPrefix(src, "fc") {
			return src
		}
	}
	return ""
}

// ipv6Check is doctor's IPv6 check: the ingress network should have IPv6
// when the host has it, or Caddy can't keep AAAA records and sees IPv6
// clients as Docker's proxy. ok is false when there is nothing to say: no
// ingress network, Swarm, or no Caddy running.
func ipv6Check(ctx context.Context, r deploy.Runner, e *env) (doctor.Check, bool) {
	name := e.fleet.Spec.IngressNetwork
	n, err := inspectIngress(ctx, r, name)
	if err != nil || n.Driver != "bridge" {
		return doctor.Check{}, false
	}
	if n.EnableIPv6 {
		return doctor.Check{Name: "IPv6", Status: doctor.OK, Detail: name + " has IPv6"}, true
	}
	// Only Caddy uses the ingress network towards the internet.
	if _, err := caddyStack(e); err != nil {
		return doctor.Check{}, false
	}
	var extra []string
	if img, cerr := caddyImage(ctx, r, e); cerr == nil {
		extra = append(extra, img)
	}
	addr, err := publicIPv6(ctx, r, extra...)
	switch {
	case err != nil:
		return doctor.Check{Name: "IPv6", Status: doctor.Warn, Detail: "can't tell whether this host has IPv6: " + err.Error()}, true
	case addr == "":
		return doctor.Check{Name: "IPv6", Status: doctor.OK, Detail: "this host has no public IPv6; " + name + " is IPv4 only"}, true
	}
	return doctor.Check{Name: "IPv6", Status: doctor.Warn,
		Detail: fmt.Sprintf("this host has IPv6 (%s), but %s doesn't: Caddy can't keep AAAA records, and sees IPv6 clients as Docker's proxy", addr, name),
		Fix:    "nepfleet doctor --fix " + IPv6Fix + " (recreates the network; the sites are away for a few seconds)"}, true
}

// ipv6API is POST /api/v1/network/ipv6: it checks that the ingress network
// can take IPv6, then recreates it a second later in the background, as the
// fix restarts Caddy, which the answer may pass through. The result goes to
// the server's log; the app runs the doctor again to see it.
func ipv6API(c common, by string) error {
	if !apiMu.TryLock() {
		return api.ErrBusy
	}
	e, err := c.open()
	if err != nil {
		apiMu.Unlock()
		return err
	}
	ctx := context.Background()
	r := deploy.Docker{}
	n, err := inspectIngress(ctx, r, e.fleet.Spec.IngressNetwork)
	switch {
	case err != nil:
		apiMu.Unlock()
		return api.InvalidError{Reason: "no ingress network " + e.fleet.Spec.IngressNetwork + " on this host"}
	case n.EnableIPv6:
		apiMu.Unlock()
		return api.InvalidError{Reason: e.fleet.Spec.IngressNetwork + " has IPv6 already"}
	case n.Driver != "bridge":
		apiMu.Unlock()
		return api.InvalidError{Reason: e.fleet.Spec.IngressNetwork + " is a " + n.Driver + " network: only a Compose host's network is recreated"}
	}
	go func() {
		defer apiMu.Unlock()
		time.Sleep(time.Second)
		var out strings.Builder
		ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		if err := fixIngressIPv6(ctx, r, e, &out); err != nil {
			log.Printf("api: IPv6 for %s, asked by %q, failed: %v", e.fleet.Spec.IngressNetwork, by, err)
			return
		}
		log.Printf("api: %s", strings.ReplaceAll(strings.TrimSpace(out.String()), "\n", "; "))
	}()
	return nil
}

// endpoint is how a container is attached to the ingress network.
type endpoint struct {
	Aliases    []string `json:"Aliases"`
	IPAMConfig *struct {
		IPv4Address string `json:"IPv4Address"`
	} `json:"IPAMConfig"`
}

// fixIngressIPv6 recreates the ingress network with IPv6: it disconnects its
// containers, recreates it, and connects them again with their aliases, then
// restarts the Caddy stack's containers so they take the new addresses. If
// it fails on the way, it puts the network back as it was.
func fixIngressIPv6(ctx context.Context, r deploy.Runner, e *env, out io.Writer) error {
	name := e.fleet.Spec.IngressNetwork
	n, err := inspectIngress(ctx, r, name)
	if err != nil {
		return err
	}
	switch {
	case n.EnableIPv6:
		fmt.Fprintf(out, "%s has IPv6 already\n", name)
		return nil
	case n.Driver != "bridge":
		return fmt.Errorf("%s is a %s network: only a Compose host's bridge network is recreated", name, n.Driver)
	}
	type member struct {
		id, name string
		aliases  []string
	}
	var members []member
	for id, c := range n.Containers {
		raw, err := r.Run(ctx, "", "inspect", id, "--format", "{{json (index .NetworkSettings.Networks \""+name+"\")}}")
		if err != nil {
			return err
		}
		var ep endpoint
		if err := json.Unmarshal(raw, &ep); err != nil {
			return fmt.Errorf("%s: %w", c.Name, err)
		}
		if ep.IPAMConfig != nil && ep.IPAMConfig.IPv4Address != "" {
			return fmt.Errorf("%s has a fixed address on %s; recreating the network would lose it", c.Name, name)
		}
		var aliases []string
		for _, a := range ep.Aliases {
			if a != "" && !strings.HasPrefix(id, a) && !slices.Contains(aliases, a) {
				aliases = append(aliases, a) // not the short ID, which Docker adds itself
			}
		}
		members = append(members, member{id: id, name: c.Name, aliases: aliases})
	}
	slices.SortFunc(members, func(a, b member) int { return strings.Compare(a.name, b.name) })
	var labels []string
	for _, k := range slices.Sorted(maps.Keys(n.Labels)) {
		labels = append(labels, "--label", k+"="+n.Labels[k])
	}
	connect := func() error {
		var errs []error
		for _, m := range members {
			args := []string{"network", "connect"}
			for _, a := range m.aliases {
				args = append(args, "--alias", a)
			}
			if _, err := r.Run(ctx, "", append(args, name, m.id)...); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", m.name, err))
			}
		}
		return errors.Join(errs...)
	}
	fmt.Fprintf(out, "recreating %s with IPv6: %d container(s) are away from it for a moment\n", name, len(members))
	for _, m := range members {
		if _, err := r.Run(ctx, "", "network", "disconnect", "--force", name, m.id); err != nil {
			_ = connect()
			return fmt.Errorf("%s: %w", m.name, err)
		}
	}
	if _, err := r.Run(ctx, "", "network", "rm", name); err != nil {
		_ = connect()
		return err
	}
	if _, err := r.Run(ctx, "", append(append(append([]string{"network", "create"}, labels...), "--ipv6"), name)...); err != nil {
		// Back as it was, without IPv6.
		if _, berr := r.Run(ctx, "", append(append([]string{"network", "create"}, labels...), name)...); berr != nil {
			return errors.Join(err, berr)
		}
		return errors.Join(err, connect())
	}
	if err := connect(); err != nil {
		return err
	}
	// Caddy routes to the containers' addresses on the network, which are
	// new now, and asks for its public IPv6 when it starts.
	if s, err := caddyStack(e); err == nil {
		ids, err := r.Run(ctx, "", "ps", "-q", "--filter", "label=com.docker.compose.project="+s)
		if err == nil && strings.TrimSpace(string(ids)) != "" {
			if _, err := r.Run(ctx, "", append([]string{"restart"}, strings.Fields(string(ids))...)...); err != nil {
				return fmt.Errorf("restart %s: %w", s, err)
			}
		}
	}
	fmt.Fprintf(out, "%s has IPv6 now; %d container(s) connected again\n", name, len(members))
	return nil
}
