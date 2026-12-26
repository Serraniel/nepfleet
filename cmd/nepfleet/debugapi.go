// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"strings"

	"github.com/Serraniel/nepfleet/internal/api"
	"github.com/Serraniel/nepfleet/internal/fleet"
)

// composeContainer finds a container of a Compose stack by the name its
// containers list gives: no other container is ever touched.
func composeContainer(ctx context.Context, c common, stack, container string) (api.Container, error) {
	out, err := withStack(c, stack, func(_ *env, s *fleet.Stack) (any, error) {
		if s.Spec.Mode == "swarm" {
			return nil, api.ErrNotSupported
		}
		cs, err := stackComposeContainers(ctx, stack)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(cs, func(c api.Container) bool { return c.Name == container })
		if i < 0 {
			return nil, api.ErrNotFound
		}
		return cs[i], nil
	})
	if err != nil {
		return api.Container{}, err
	}
	return out.(api.Container), nil
}

// inspectAPI is GET /api/v1/stacks/{name}/containers/{container}/inspect.
func inspectAPI(ctx context.Context, c common, stack, container string) (api.ContainerDetails, error) {
	ct, err := composeContainer(ctx, c, stack, container)
	if err != nil {
		return api.ContainerDetails{}, err
	}
	raw, err := output(ctx, "container", "inspect", container)
	if err != nil {
		return api.ContainerDetails{}, fmt.Errorf("inspecting %s: %w", container, err)
	}
	d, err := parseInspect(raw)
	if err != nil {
		return d, fmt.Errorf("inspecting %s: %w", container, err)
	}
	d.Service = ct.Service
	if d.State == "running" {
		// A second or two: docker stats measures. Without it, the rest still helps.
		if raw, err := output(ctx, "stats", "--no-stream", "--format", "{{json .}}", container); err == nil {
			d.Usage = parseStats(raw)
		}
	}
	return d, nil
}

// dockerInspect is what we read of docker container inspect.
type dockerInspect struct {
	Name, Image  string
	Path         string
	Args         []string
	RestartCount int
	State        struct {
		Status, Error, StartedAt, FinishedAt string
		ExitCode                             int
		OOMKilled                            bool
		Health                               *struct {
			Status string
			Log    []struct {
				Start, Output string
				ExitCode      int
			}
		}
	}
	Config struct {
		Image, User string
		Env         []string
	}
	HostConfig struct {
		Memory        int64
		RestartPolicy struct{ Name string }
	}
	Mounts []struct {
		Type, Name, Source, Destination string
		RW                              bool
	}
	NetworkSettings struct {
		Networks map[string]struct {
			IPAddress string
			Aliases   []string
		}
		Ports map[string][]struct{ HostIP, HostPort string }
	}
}

// maxHealthOutput bounds one health check run's output.
const maxHealthOutput = 2000

func parseInspect(raw string) (api.ContainerDetails, error) {
	var all []dockerInspect
	if err := json.Unmarshal([]byte(raw), &all); err != nil {
		return api.ContainerDetails{}, err
	}
	if len(all) != 1 {
		return api.ContainerDetails{}, fmt.Errorf("docker described %d containers", len(all))
	}
	in := all[0]
	d := api.ContainerDetails{Name: strings.TrimPrefix(in.Name, "/"), Image: in.Config.Image, ImageID: in.Image,
		State: in.State.Status, ExitCode: in.State.ExitCode, OOMKilled: in.State.OOMKilled, Error: in.State.Error,
		Started: dockerTime(in.State.StartedAt), Finished: dockerTime(in.State.FinishedAt),
		Restarts: in.RestartCount, RestartPolicy: in.HostConfig.RestartPolicy.Name, User: in.Config.User,
		Command: append([]string{in.Path}, in.Args...), MemoryLimit: in.HostConfig.Memory,
		Env: []string{}, HealthLog: []api.HealthRun{}, Mounts: []api.ContainerMount{}, Networks: []api.ContainerNet{}, Ports: []string{}}
	for _, e := range in.Config.Env {
		name, _, _ := strings.Cut(e, "=") // the values are often secrets
		d.Env = append(d.Env, name)
	}
	slices.Sort(d.Env)
	if h := in.State.Health; h != nil {
		d.Health = h.Status
		for _, l := range h.Log {
			out := l.Output
			if len(out) > maxHealthOutput {
				out = strings.ToValidUTF8(out[:maxHealthOutput], "") + "…"
			}
			d.HealthLog = append(d.HealthLog, api.HealthRun{Start: l.Start, ExitCode: l.ExitCode, Output: out})
		}
	}
	for _, m := range in.Mounts {
		d.Mounts = append(d.Mounts, api.ContainerMount{Type: m.Type, Source: cmp.Or(m.Name, m.Source), Destination: m.Destination, ReadOnly: !m.RW})
	}
	for _, name := range slices.Sorted(maps.Keys(in.NetworkSettings.Networks)) {
		n := in.NetworkSettings.Networks[name]
		d.Networks = append(d.Networks, api.ContainerNet{Name: name, IP: n.IPAddress, Aliases: append([]string{}, n.Aliases...)})
	}
	for _, port := range slices.Sorted(maps.Keys(in.NetworkSettings.Ports)) {
		for _, b := range in.NetworkSettings.Ports[port] {
			d.Ports = append(d.Ports, fmt.Sprintf("%s:%s->%s", b.HostIP, b.HostPort, port))
		}
	}
	return d, nil
}

// dockerTime is a time as Docker gives it, or "" for its "never".
func dockerTime(s string) string {
	if strings.HasPrefix(s, "0001-") {
		return ""
	}
	return s
}

func parseStats(raw string) *api.ContainerUsage {
	var s struct{ CPUPerc, MemUsage, NetIO, BlockIO, PIDs string }
	if json.Unmarshal([]byte(strings.TrimSpace(raw)), &s) != nil {
		return nil
	}
	return &api.ContainerUsage{CPU: s.CPUPerc, Memory: s.MemUsage, NetIO: s.NetIO, BlockIO: s.BlockIO, Processes: s.PIDs}
}

// execAPI is POST /api/v1/stacks/{name}/containers/{container}/exec.
func execAPI(ctx context.Context, c common, stack, container string, command []string) (api.ExecResult, error) {
	ct, err := composeContainer(ctx, c, stack, container)
	if err != nil {
		return api.ExecResult{}, err
	}
	if ct.State != "running" {
		return api.ExecResult{}, &api.UnplannableError{Reason: container + " is " + ct.State + ", not running: nothing can run in it"}
	}
	return runExec(ctx, append([]string{"exec", container}, command...))
}

func runExec(ctx context.Context, args []string) (api.ExecResult, error) {
	cmd := exec.CommandContext(ctx, "docker", args...) //nolint:gosec // argv, no shell; the container is one of the stack's
	buf := limitedBuffer{max: maxLogBytes}
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	res := api.ExecResult{}
	var exit *exec.ExitError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		res.TimedOut, res.ExitCode = true, -1
	case errors.As(err, &exit):
		res.ExitCode = exit.ExitCode()
	case err != nil:
		return res, fmt.Errorf("docker exec: %w", err)
	}
	res.Output = strings.ToValidUTF8(buf.String(), "\uFFFD")
	return res, nil
}
