// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Serraniel/nepfleet/internal/auth"
)

func TestTaskEndpoints(t *testing.T) {
	store := &auth.Store{Dir: t.TempDir()}
	read, _, _ := store.Create("r", auth.ScopeRead, nil, time.Hour)
	apply, _, _ := store.Create("a", auth.ScopeApply, nil, time.Hour)
	edit, _, _ := store.Create("e", auth.ScopeEdit, nil, time.Hour)
	onlyDB, _, _ := store.Create("d", auth.ScopeEdit, []string{"db"}, time.Hour)
	var ran []string
	h := Handler(Options{Tokens: store,
		Tasks: func(context.Context, string) ([]TaskInfo, error) {
			return []TaskInfo{{Name: "scan", Service: "app", Command: []string{"occ", "scan"}, Schedule: "daily at 03:00"}}, nil
		},
		StartTask: func(_ context.Context, stack, task, by string) (func(io.Writer) error, error) {
			switch task {
			case "nope":
				return nil, ErrNotFound
			case "busy":
				return nil, ErrBusy
			}
			ran = append(ran, stack+"/"+task+" by "+by)
			return func(io.Writer) error { return nil }, nil
		}})
	do := func(method, path, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	for _, c := range []struct {
		method, path, token string
		want                int
	}{
		{"GET", "/api/v1/stacks/web/tasks", read, http.StatusForbidden},
		{"GET", "/api/v1/stacks/web/tasks", apply, http.StatusForbidden},
		{"GET", "/api/v1/stacks/web/tasks", edit, 200},
		{"GET", "/api/v1/stacks/web/tasks", onlyDB, http.StatusNotFound}, // other stacks are hidden
		{"POST", "/api/v1/stacks/web/tasks/scan/run", read, http.StatusForbidden},
		{"POST", "/api/v1/stacks/web/tasks/scan/run", apply, http.StatusAccepted},
		{"POST", "/api/v1/stacks/web/tasks/Bad_Name/run", apply, http.StatusBadRequest},
		{"POST", "/api/v1/stacks/web/tasks/nope/run", apply, http.StatusNotFound},
		{"POST", "/api/v1/stacks/web/tasks/busy/run", apply, http.StatusConflict},
		{"POST", "/api/v1/stacks/web/tasks/scan/run", onlyDB, http.StatusNotFound},
	} {
		if rec := do(c.method, c.path, c.token); rec.Code != c.want {
			t.Errorf("%s %s: %d, want %d (%s)", c.method, c.path, rec.Code, c.want, rec.Body)
		}
	}
	if rec := do("GET", "/api/v1/stacks/web/tasks", edit); !strings.Contains(rec.Body.String(), `"schedule":"daily at 03:00"`) {
		t.Errorf("tasks: %s", rec.Body)
	}
	if len(ran) != 1 || ran[0] != "web/scan by a" {
		t.Errorf("ran %v", ran)
	}
}
