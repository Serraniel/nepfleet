// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Serraniel/nepfleet/internal/auth"
)

type bearer struct{ token, host string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	if b.host != "" {
		r.Host = b.host
	}
	return http.DefaultTransport.RoundTrip(r)
}

// mcpClient connects a real MCP client to a server, as a reverse proxy with
// a public name would reach it.
func mcpClient(t *testing.T, srv *httptest.Server, token string) *mcp.ClientSession {
	t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	s, err := c.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: srv.URL + "/api/v1/mcp",
		HTTPClient: &http.Client{Transport: bearer{token, "fleet.example.org"}}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func callTool(t *testing.T, s *mcp.ClientSession, name string, args any) (string, bool) {
	t.Helper()
	res, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res.Content[0].(*mcp.TextContent).Text, res.IsError
}

func toolNames(t *testing.T, s *mcp.ClientSession) []string {
	t.Helper()
	res, err := s.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func mcpFixture(t *testing.T, exec bool) (*httptest.Server, func(scope string, stacks ...string) string) {
	store := &auth.Store{Dir: t.TempDir()}
	o := Options{Tokens: store, MCP: true, Info: Info{Name: "vps", Version: "v1"},
		Stacks: func() ([]StackInfo, error) { return []StackInfo{{Name: "web"}, {Name: "db"}}, nil },
		Plan: func(_ context.Context, stack string, _ bool) (any, error) {
			return map[string]string{"id": "plan-" + stack}, nil
		},
		StartApply: func(_ context.Context, _, plan string, _, _ bool, by string) (func(io.Writer) error, error) {
			if plan != "plan-web" {
				return nil, ErrPlanChanged
			}
			return func(w io.Writer) error {
				_, _ = io.WriteString(w, strings.Repeat("x", 30_000)+" applied by "+by)
				time.Sleep(50 * time.Millisecond)
				return nil
			}, nil
		},
		Logs: func(_ context.Context, _, _ string, lines int) (string, error) {
			if lines == 7 {
				return "start" + strings.Repeat("l", maxToolText) + "end", nil
			}
			return "hello", nil
		},
		Inspect: func(_ context.Context, stack, _ string) (ContainerDetails, error) {
			if stack == "db" {
				return ContainerDetails{}, ErrNotSupported
			}
			return ContainerDetails{Name: "web-1", OOMKilled: true}, nil
		},
		Verify: func(_ context.Context, stack string) (*StackVerify, error) {
			return &StackVerify{Stack: stack, Findings: []VerifyFinding{{Service: "web", Kind: "health", Detail: "web is stopped"}}}, nil
		},
	}
	if exec {
		o.Exec = func(ctx context.Context, _, _ string, command []string) (ExecResult, error) {
			if command[0] == "sleep" {
				<-ctx.Done()
				return ExecResult{TimedOut: true, ExitCode: -1}, nil
			}
			return ExecResult{ExitCode: 3, Output: strings.Join(command, "|")}, nil
		}
	}
	srv := httptest.NewServer(Handler(o))
	t.Cleanup(srv.Close)
	return srv, func(scope string, stacks ...string) string {
		secret, _, err := store.Create("claude", scope, stacks, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return secret
	}
}

func TestMCPToolsFollowTheScope(t *testing.T) {
	srv, token := mcpFixture(t, true)
	noExec, token2 := mcpFixture(t, false)
	read := toolNames(t, mcpClient(t, srv, token(auth.ScopeRead)))
	apply := toolNames(t, mcpClient(t, srv, token(auth.ScopeApply)))
	edit := toolNames(t, mcpClient(t, srv, token(auth.ScopeEdit)))
	admin := toolNames(t, mcpClient(t, srv, token(auth.ScopeAdmin)))
	for _, c := range []struct {
		tool                     string
		read, apply, edit, admin bool
	}{
		{"get_plan", true, true, true, true},
		{"get_job", true, true, true, true},
		{"verify_stack", true, true, true, true},
		{"apply_stack", false, true, true, true},
		{"container_logs", false, false, true, true},
		{"exec_in_container", false, false, true, true},
		{"doctor", false, false, false, true},
	} {
		for i, have := range [][]string{read, apply, edit, admin} {
			if want := []bool{c.read, c.apply, c.edit, c.admin}[i]; slices.Contains(have, c.tool) != want {
				t.Errorf("%s for scope %d: want %v", c.tool, i, want)
			}
		}
	}
	if slices.Contains(toolNames(t, mcpClient(t, noExec, token2(auth.ScopeAdmin))), "exec_in_container") {
		t.Error("exec is offered though the server doesn't allow it")
	}
}

func TestMCPReviewAndApply(t *testing.T) {
	srv, token := mcpFixture(t, false)
	s := mcpClient(t, srv, token(auth.ScopeEdit, "web"))
	if out, failed := callTool(t, s, "list_stacks", nil); failed || !strings.Contains(out, "web") || strings.Contains(out, "db") {
		t.Errorf("stacks: %s", out)
	}
	if out, failed := callTool(t, s, "get_plan", map[string]any{"stack": "web"}); failed || !strings.Contains(out, "plan-web") {
		t.Errorf("plan: %s", out)
	}
	if out, failed := callTool(t, s, "verify_stack", map[string]any{"stack": "web"}); failed || !strings.Contains(out, "web is stopped") {
		t.Errorf("verify: %s", out)
	}
	if out, failed := callTool(t, s, "apply_stack", map[string]any{"stack": "web", "plan": "old"}); !failed || !strings.Contains(out, "409") {
		t.Errorf("an unreviewed plan: %v %s", failed, out)
	}
	out, failed := callTool(t, s, "apply_stack", map[string]any{"stack": "web", "plan": "plan-web"})
	if failed {
		t.Fatal(out)
	}
	_, rest, _ := strings.Cut(out, `"id":"`)
	id, _, _ := strings.Cut(rest, `"`)
	out, failed = callTool(t, s, "get_job", map[string]any{"id": id, "wait": 10})
	if failed || !strings.Contains(out, "succeeded") || !strings.Contains(out, "applied by claude") || !strings.Contains(out, "left out") {
		t.Errorf("job: %v %.300s", failed, out)
	}
	// The limit holds for every tool, and odd names don't reach other routes.
	for _, stack := range []string{"db", "..", "../tokens", "web/files", "web?x=1", ""} {
		if out, failed := callTool(t, s, "get_plan", map[string]any{"stack": stack}); !failed {
			t.Errorf("stack %q: %s", stack, out)
		}
	}
}

func TestMCPDebugging(t *testing.T) {
	srv, token := mcpFixture(t, true)
	s := mcpClient(t, srv, token(auth.ScopeEdit))
	args := func(more ...any) map[string]any {
		m := map[string]any{"stack": "web", "container": "web-1"}
		for i := 0; i < len(more); i += 2 {
			m[more[i].(string)] = more[i+1]
		}
		return m
	}
	if out, failed := callTool(t, s, "inspect_container", args()); failed || !strings.Contains(out, `"oomKilled":true`) {
		t.Errorf("inspect: %s", out)
	}
	if out, failed := callTool(t, s, "inspect_container", args("stack", "db")); !failed || !strings.Contains(out, "422") {
		t.Errorf("swarm: %s", out)
	}
	if out, _ := callTool(t, s, "container_logs", args("lines", 7)); !strings.HasSuffix(out, "end") || strings.Contains(out, "start") {
		t.Errorf("long logs keep their end: %.60s", out)
	}
	if out, failed := callTool(t, s, "exec_in_container", args("command", []string{"cat", "/x y"})); failed || !strings.Contains(out, "cat|/x y") || !strings.Contains(out, `"exitCode":3`) {
		t.Errorf("exec: %s", out)
	}
	if out, _ := callTool(t, s, "exec_in_container", args("command", []string{"sleep"}, "timeout", 1)); !strings.Contains(out, `"timedOut":true`) {
		t.Errorf("exec timeout: %s", out)
	}
	for _, bad := range []map[string]any{args("command", []string{}), args("command", []string{"a"}, "timeout", 91), args("command", []string{"a"}, "container", "-x")} {
		if out, failed := callTool(t, s, "exec_in_container", bad); !failed {
			t.Errorf("%v ran: %s", bad, out)
		}
	}
}

func TestMCPNeedsATokenAndTheFlag(t *testing.T) {
	srv, token := mcpFixture(t, false)
	post := func(h http.Handler, authz string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Content-Type", "application/json")
		if authz != "" {
			req.Header.Set("Authorization", authz)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	h := srv.Config.Handler
	if c := post(h, ""); c != http.StatusUnauthorized {
		t.Errorf("no token: %d", c)
	}
	if c := post(h, "Bearer nft_wrong"); c != http.StatusUnauthorized {
		t.Errorf("wrong token: %d", c)
	}
	if c := post(h, "Bearer "+token(auth.ScopeNotify)); c != http.StatusForbidden {
		t.Errorf("a notify token: %d", c)
	}
	store := &auth.Store{Dir: t.TempDir()}
	secret, _, _ := store.Create("x", auth.ScopeAdmin, nil, time.Hour)
	if c := post(Handler(Options{Tokens: store}), "Bearer "+secret); c != http.StatusNotFound {
		t.Errorf("without --mcp: %d", c)
	}
}

func TestExecEndpointGates(t *testing.T) {
	store := &auth.Store{Dir: t.TempDir()}
	apply, _, _ := store.Create("a", auth.ScopeApply, nil, time.Hour)
	db, _, _ := store.Create("d", auth.ScopeEdit, []string{"db"}, time.Hour)
	edit, _, _ := store.Create("e", auth.ScopeEdit, nil, time.Hour)
	ran := 0
	on := Handler(Options{Tokens: store, Exec: func(context.Context, string, string, []string) (ExecResult, error) {
		ran++
		return ExecResult{}, errors.New("secret detail")
	}})
	do := func(h http.Handler, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/stacks/web/containers/web-1/exec", strings.NewReader(`{"command":["id"]}`))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := do(on, apply); rec.Code != http.StatusForbidden {
		t.Errorf("apply scope: %d", rec.Code)
	}
	if rec := do(on, db); rec.Code != http.StatusNotFound {
		t.Errorf("another stack's token: %d", rec.Code)
	}
	if rec := do(Handler(Options{Tokens: store}), edit); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "--allow-exec") {
		t.Errorf("off: %d %s", rec.Code, rec.Body)
	}
	if ran != 0 {
		t.Fatal("it ran")
	}
	if rec := do(on, edit); rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "secret detail") {
		t.Errorf("internal error: %d %s", rec.Code, rec.Body)
	}
}
