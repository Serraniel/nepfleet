// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"cmp"
	"context"
	"net"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Serraniel/nepfleet/internal/fleet"
)

// kumaInstance is an Uptime Kuma NepFleet opens maintenance windows in and
// lists them from, with its password.
type kumaInstance struct {
	fleet.KumaInstance
	password string
}

// kumas lists the Uptime Kumas of this host: those fleet.yaml names
// (spec.uptimeKuma), and the uptime-kuma stacks planned here that it
// doesn't name. A stack's Kuma is reached on the NepFleet API network, which
// the template joins, by its container's name, with the admin user the stack
// set it up with.
func (e *env) kumas() ([]kumaInstance, error) {
	var out []kumaInstance
	if len(e.fleet.Spec.UptimeKuma) > 0 {
		secrets, err := e.store.Load(filepath.Join(e.fleet.Dir, fleet.FleetSecretsFile))
		if err != nil {
			return nil, err
		}
		for _, k := range e.fleet.Spec.UptimeKuma {
			out = append(out, kumaInstance{KumaInstance: k, password: secrets[k.PasswordSecret]})
		}
	}
	all, err := e.fleet.Stacks()
	if err != nil {
		return nil, err
	}
	for _, s := range all {
		t := s.Spec.Template
		if t == nil || t.Name != "uptime-kuma" || (s.Spec.Target != e.host && s.Spec.Target != "local") {
			continue
		}
		name := s.Metadata.Name
		if slices.ContainsFunc(out, func(k kumaInstance) bool { return k.Name == name }) {
			continue
		}
		secrets, err := e.store.Load(filepath.Join(s.Dir, fleet.SecretsFile))
		if err != nil {
			return nil, err
		}
		out = append(out, kumaInstance{
			KumaInstance: fleet.KumaInstance{
				Name:           name,
				URL:            stackKumaURL(name + "-uptime-kuma-1"),
				Username:       cmp.Or(s.Spec.Values["KUMA_USERNAME"].Literal, "admin"),
				RollingUpdates: "incident",
			},
			password: secrets["KUMA_PASSWORD"],
		})
	}
	return out, nil
}

// kumaPort is where the uptime-kuma template's Kuma listens.
const kumaPort = "3001"

// stackKumaURL is how this process reaches a stack's Kuma container. In a
// container on the API network, by its name. On the host itself, where
// Docker's names don't resolve, by an address of the container that
// answers: without it, maintenance windows never opened there.
func stackKumaURL(container string) string {
	byName := "http://" + container + ":" + kumaPort
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// A container of this Docker shares its names. One of another Docker
	// (Docker in Docker) is as good as the host.
	if id := ownContainer(); id != "" && exec.CommandContext(ctx, "docker", "container", "inspect", id).Run() == nil { //nolint:gosec // a 64-hex container ID
		return byName
	}
	raw, err := exec.CommandContext(ctx, "docker", "inspect", "--format", "{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}", container).Output() //nolint:gosec // a compose container name
	if err != nil {
		return byName
	}
	if ip := reachable(strings.Fields(string(raw)), kumaPort, 2*time.Second); ip != "" {
		return "http://" + net.JoinHostPort(ip, kumaPort)
	}
	return byName
}

// reachable is the first address that takes a TCP connection on port (some
// of a container's networks, such as internal ones, may not route from
// here), or "".
func reachable(ips []string, port string, timeout time.Duration) string {
	for _, ip := range ips {
		c, err := net.DialTimeout("tcp", net.JoinHostPort(ip, port), timeout) //nolint:gosec // addresses of our own Kuma container, from docker inspect
		if err == nil {
			_ = c.Close()
			return ip
		}
	}
	return ""
}
