// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Serraniel/neptide/pkg/kuma"

	"github.com/Serraniel/nepfleet/internal/deploy"
	"github.com/Serraniel/nepfleet/internal/fleet"
)

// integration is a service that acts on other stacks' labels: Caddy,
// Homepage or Uptime Kuma, when the fleet runs it on this host.
type integration struct {
	template string
	// wants are the names service labels ask it for.
	wants func(labels map[string]string) []string
	// has are the names it knows.
	has func(ctx context.Context, e *env, r deploy.Runner, s *fleet.Stack) (map[string]known, error)
	// missing says that it doesn't have a name.
	missing string
}

// known is what an integration says about a name it knows.
type known struct {
	// unlisted: Kuma's status page doesn't list the monitor.
	unlisted bool
	// down: the monitor has been down for its last checks, and why.
	down string
}

var integrations = []integration{
	{"caddy", caddyHosts, askCaddy, "Caddy has no route for %s"},
	{"homepage", homepageTiles, askHomepage, "Homepage has no tile %s"},
	{"uptime-kuma", kumaMonitors, askKuma, "Uptime Kuma has no monitor %s"},
}

// verifyIntegrations asks each integration stack of this host for what the
// stacks' labels ask of it. labels are each stack's, per service.
func (e *env) verifyIntegrations(ctx context.Context, r deploy.Runner, labels map[string]map[string]map[string]string) (map[string][]deploy.Finding, []string, error) {
	all, err := e.fleet.Stacks()
	if err != nil {
		return nil, nil, err
	}
	found := map[string][]deploy.Finding{}
	var failed []string
	for _, in := range integrations {
		for _, s := range all {
			t := s.Spec.Template
			if t == nil || t.Name != in.template || (s.Spec.Target != e.host && s.Spec.Target != "local") {
				continue
			}
			has, err := askIntegration(ctx, in, e, r, s)
			if err != nil {
				failed = append(failed, fmt.Sprintf("%s can't be asked what it knows: %v", s.Metadata.Name, err))
				continue
			}
			for stack, services := range labels {
				for service, l := range services {
					for _, name := range in.wants(l) {
						detail := fmt.Sprintf(in.missing, name)
						if k, ok := has[name]; ok {
							// A group is down because a member is: that one says so.
							group := slices.Contains(kumaGroups(l), name)
							switch {
							case k.down != "" && !group:
								detail = fmt.Sprintf("Uptime Kuma's monitor %s has been down for its last %d checks: %s", name, kumaDownChecks, k.down)
							case !k.unlisted || group:
								continue
							default:
								detail = fmt.Sprintf("Uptime Kuma's status page doesn't list %s", name)
							}
						}
						found[stack] = append(found[stack], deploy.Finding{Service: service, Kind: deploy.FindingIntegration, Detail: detail})
					}
				}
			}
		}
	}
	for _, f := range found {
		slices.SortFunc(f, func(a, b deploy.Finding) int { return strings.Compare(a.Service+a.Detail, b.Service+b.Detail) })
	}
	return found, failed, nil
}

// integrationWait bounds one question to an integration. It answers from
// inside its own container, usually at once; only a host under heavy load
// makes it wait.
var integrationWait = 30 * time.Second

// askIntegration asks an integration stack what it knows. A question that
// runs out of time is asked once more, so a moment of load on the host
// doesn't make verify unclean; any other error is returned at once.
func askIntegration(ctx context.Context, in integration, e *env, r deploy.Runner, s *fleet.Stack) (map[string]known, error) {
	for try := 1; ; try++ {
		actx, cancel := context.WithTimeout(ctx, integrationWait)
		has, err := in.has(actx, e, r, s)
		timedOut := errors.Is(actx.Err(), context.DeadlineExceeded)
		cancel()
		switch {
		case err == nil || !timedOut || ctx.Err() != nil:
			return has, err
		case try == 2:
			return nil, fmt.Errorf("it didn't answer within %s, twice", integrationWait)
		}
	}
}

// caddyHosts are the host names of caddy-docker-proxy's site labels: caddy,
// caddy_0, …. A snippet, a placeholder or an address without a name is none.
func caddyHosts(labels map[string]string) []string {
	var out []string
	for k, v := range labels {
		if n, ok := strings.CutPrefix(k, "caddy"); !ok || strings.Contains(n, ".") || (n != "" && n[0] != '_') {
			continue
		}
		for _, addr := range strings.FieldsFunc(v, func(r rune) bool { return r == ' ' || r == ',' }) {
			if strings.ContainsAny(addr, "(){}") {
				continue
			}
			if !strings.Contains(addr, "://") {
				addr = "//" + addr
			}
			if u, err := url.Parse(addr); err == nil && u.Hostname() != "" {
				out = append(out, strings.ToLower(u.Hostname()))
			}
		}
	}
	return out
}

func homepageTiles(labels map[string]string) []string {
	if n := labels["homepage.name"]; n != "" && labels["homepage.group"] != "" {
		return []string{n}
	}
	return nil
}

// kumaMonitors are the names AutoKuma's labels give monitors:
// kuma.<id>.<type>.name. AutoKuma makes other things than monitors from
// them too.
func kumaMonitors(labels map[string]string) []string {
	var out []string
	for k, v := range labels {
		p := strings.Split(k, ".")
		if len(p) == 4 && p[0] == "kuma" && p[3] == "name" && !slices.Contains([]string{"docker_host", "notification", "status_page", "tag"}, p[2]) {
			out = append(out, v)
		}
	}
	return out
}

// kumaGroups are the names of the group monitors among kumaMonitors. The
// status page leaves them out, as they only repeat their members.
func kumaGroups(labels map[string]string) []string {
	var out []string
	for k, v := range labels {
		if p := strings.Split(k, "."); len(p) == 4 && p[0] == "kuma" && p[2] == "group" && p[3] == "name" {
			out = append(out, v)
		}
	}
	return out
}

// statusPage is the slug of the page an uptime-kuma stack keeps listing every
// monitor NepFleet deployed, or "" when it has none.
func (e *env) statusPage(s *fleet.Stack) (string, error) {
	tpl, err := e.pinnedTemplate(s)
	if err != nil {
		return "", err
	}
	for _, in := range tpl.Spec.Inputs {
		if in.Name != "STATUS_PAGE" {
			continue
		}
		if v, ok := s.Spec.Values[in.Name]; ok {
			return strings.TrimSpace(v.Literal), nil
		}
		return in.Default, nil
	}
	return "", nil // a template version from before it kept one
}

// askCaddy reads the host names in the configuration Caddy runs, from its
// admin API, which only answers inside the container.
func askCaddy(ctx context.Context, _ *env, r deploy.Runner, s *fleet.Stack) (map[string]known, error) {
	var cfg any
	if err := getInside(ctx, r, s, "caddy", "http://127.0.0.1:2019/config/", &cfg); err != nil {
		return nil, err
	}
	has := map[string]known{}
	collect(cfg, "host", func(v any) {
		names, _ := v.([]any)
		for _, n := range names {
			if h, ok := n.(string); ok {
				has[strings.ToLower(h)] = known{}
			}
		}
	})
	return has, nil
}

// askHomepage reads the names of the services on the dashboard.
func askHomepage(ctx context.Context, _ *env, r deploy.Runner, s *fleet.Stack) (map[string]known, error) {
	var groups any
	if err := getInside(ctx, r, s, "homepage", "http://127.0.0.1:3000/api/services", &groups); err != nil {
		return nil, err
	}
	has := map[string]known{}
	collect(groups, "services", func(v any) {
		services, _ := v.([]any)
		for _, s := range services {
			if m, ok := s.(map[string]any); ok {
				if n, ok := m["name"].(string); ok {
					has[n] = known{}
				}
			}
		}
	})
	return has, nil
}

// askKuma reads the names of Kuma's monitors, and which of them its status
// page lists. AutoKuma (since 1.0) keeps
// which ones it made in its own database: they carry no tag that says so.
func askKuma(ctx context.Context, e *env, r deploy.Runner, s *fleet.Stack) (map[string]known, error) {
	kumas, err := e.kumas()
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(kumas, func(k kumaInstance) bool { return k.Name == s.Metadata.Name })
	if i < 0 {
		return nil, errors.New("no credentials for it")
	}
	k := kumas[i]
	base := k.URL
	c, err := kuma.Login(ctx, base, k.Username, k.password, kumaHTTP)
	var dns *net.DNSError
	if errors.As(err, &dns) {
		// Its name only resolves for containers on its network. From the host
		// itself, its address works.
		id, aerr := containerOf(ctx, r, s, "uptime-kuma")
		if aerr != nil {
			return nil, aerr
		}
		raw, aerr := r.Run(ctx, "", "inspect", "--format", "{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}", id)
		if aerr != nil {
			return nil, aerr
		}
		for _, ip := range strings.Fields(string(raw)) {
			base = "http://" + net.JoinHostPort(ip, "3001")
			if c, err = kuma.Login(ctx, base, k.Username, k.password, kumaHTTP); err == nil {
				break
			}
		}
	}
	if err != nil {
		return nil, err
	}
	defer c.Close()
	monitors, err := c.Monitors(ctx)
	if err != nil {
		return nil, err
	}
	slug, err := e.statusPage(s)
	if err != nil {
		return nil, fmt.Errorf("its status page: %w", err)
	}
	var listed []int
	var down map[int]string
	if slug != "" {
		// Without the page, nothing is listed.
		if listed, err = c.StatusPageMonitors(ctx, slug); err != nil && !strings.HasSuffix(err.Error(), "HTTP 404") {
			return nil, err
		}
		// What its checks found, for the monitors on the page: the page's
		// own heartbeats, which need no login.
		// Without them (a slow Kuma, another response shape), the other
		// checks still count: nothing is reported as down.
		down, _ = kumaDown(ctx, base, slug, time.Now())
	}
	return onStatusPage(monitors, slug, listed, down), nil
}

// onStatusPage says for each monitor whether the status page lists it, or
// doesn't have to: only what NepFleet tagged goes there by itself. And
// whether it has been down.
func onStatusPage(monitors []kuma.Monitor, slug string, listed []int, down map[int]string) map[string]known {
	has := map[string]known{}
	for _, m := range monitors {
		ours := false
		for _, t := range m.Tags {
			ours = ours || t.Name == kuma.MatchTag
		}
		k, seen := has[m.Name]
		ok := slug == "" || !ours || slices.Contains(listed, m.ID)
		k.unlisted = !ok && (!seen || k.unlisted)
		if why, isDown := down[m.ID]; isDown {
			k.down = why
		}
		has[m.Name] = k
	}
	return has
}

// kumaDownChecks is how many checks in a row a monitor has to fail to count
// as down: a single failure, or one while it starts, is no finding.
const kumaDownChecks = 5

// kumaHTTP is the one client for a Kuma: its login and its status page go
// the same way.
var kumaHTTP = &http.Client{Timeout: 15 * time.Second}

// kumaDown reads a status page's heartbeats: the monitors whose last
// kumaDownChecks checks all failed, with the last one's message.
func kumaDown(ctx context.Context, base, slug string, now time.Time) (map[int]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(base, "/")+"/api/status-page/heartbeat/"+url.PathEscape(slug), nil)
	if err != nil {
		return nil, err
	}
	res, err := kumaHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode == http.StatusNotFound {
		return nil, nil
	} else if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	var page struct {
		HeartbeatList map[string][]kumaBeat `json:"heartbeatList"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&page); err != nil {
		return nil, err
	}
	return downMonitors(page.HeartbeatList, now), nil
}

// kumaTime is how Kuma writes a beat's time, in UTC.
const kumaTime = "2006-01-02 15:04:05.000"

// kumaStale: the newest of the beats (sorted) is older than three of their
// intervals and some slack, so the monitor stopped checking (paused):
// its last failures say nothing about now.
func kumaStale(beats []kumaBeat, now time.Time) bool {
	first, err1 := time.Parse(kumaTime, beats[0].Time)
	last, err2 := time.Parse(kumaTime, beats[len(beats)-1].Time)
	if err1 != nil || err2 != nil {
		return false // can't tell: report what the beats say
	}
	every := last.Sub(first) / time.Duration(len(beats)-1)
	return now.Sub(last) > 3*every+10*time.Minute
}

// kumaMsg is a beat's message fit for a finding: it comes from the
// monitored target (an error page, say), so no control characters, one
// line, and short.
func kumaMsg(s string) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)), " ")
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200]) + "…"
	}
	return s
}

type kumaBeat struct {
	Status int    `json:"status"` // 0 down, 1 up, 2 pending, 3 maintenance
	Time   string `json:"time"`
	Msg    string `json:"msg"`
}

func downMonitors(beats map[string][]kumaBeat, now time.Time) map[int]string {
	down := map[int]string{}
	for key, hb := range beats {
		id, err := strconv.Atoi(key)
		if err != nil || len(hb) < kumaDownChecks {
			continue
		}
		hb = slices.Clone(hb)
		// "2006-01-02 15:04:05.000" in UTC sorts as text.
		slices.SortFunc(hb, func(a, b kumaBeat) int { return strings.Compare(a.Time, b.Time) })
		last := hb[len(hb)-kumaDownChecks:]
		if slices.ContainsFunc(last, func(b kumaBeat) bool { return b.Status != 0 }) || kumaStale(last, now) {
			continue
		}
		// The public page often leaves the message out: then the monitor in
		// Kuma itself says why.
		why := kumaMsg(last[len(last)-1].Msg)
		if why == "" {
			why = "see the monitor in Uptime Kuma for why"
		}
		down[id] = why
	}
	return down
}

// getInside fetches a URL from inside the container of a stack's service.
func getInside(ctx context.Context, r deploy.Runner, s *fleet.Stack, service, from string, into any) error {
	id, err := containerOf(ctx, r, s, service)
	if err != nil {
		return err
	}
	raw, err := r.Run(ctx, "", "exec", id, "wget", "-q", "-O-", from)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return fmt.Errorf("reading %s: %w", from, err)
	}
	return nil
}

// containerOf is a running container of a stack's service on this machine.
func containerOf(ctx context.Context, r deploy.Runner, s *fleet.Stack, service string) (string, error) {
	name := s.Metadata.Name
	args := []string{"ps", "--quiet", "--filter", "label=com.docker.compose.project=" + name, "--filter", "label=com.docker.compose.service=" + service}
	if s.Spec.Mode == "swarm" {
		args = []string{"ps", "--quiet", "--filter", "label=com.docker.swarm.service.name=" + name + "_" + service}
	}
	raw, err := r.Run(ctx, "", args...)
	if err != nil {
		return "", err
	}
	ids := strings.Fields(string(raw))
	if len(ids) == 0 {
		return "", fmt.Errorf("no container of %s runs on this machine", service)
	}
	return ids[0], nil
}

// collect calls f with every value under key, at any depth of decoded JSON.
func collect(v any, key string, f func(any)) {
	switch v := v.(type) {
	case map[string]any:
		for k, child := range v {
			if k == key {
				f(child)
			}
			collect(child, key, f)
		}
	case []any:
		for _, child := range v {
			collect(child, key, f)
		}
	}
}
