// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Serraniel/nepfleet/internal/auth"
)

func TestRemoveEndpoints(t *testing.T) {
	store := &auth.Store{Dir: t.TempDir()}
	editor, _, err := store.Create("ci", auth.ScopeEdit, nil, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	applier, _, _ := store.Create("ap", auth.ScopeApply, nil, time.Hour)
	admin, _, _ := store.Create("ad", auth.ScopeAdmin, nil, time.Hour)
	other, _, _ := store.Create("o", auth.ScopeEdit, []string{"db"}, time.Hour)
	var got RemoveRequest
	h := Handler(Options{Tokens: store,
		RemovalPlan: func(_ context.Context, stack string) (RemovalPlan, error) {
			if stack != "web" {
				return RemovalPlan{}, ErrNotFound
			}
			return RemovalPlan{ID: "p1", Stack: stack}, nil
		},
		StartRemove: func(_ context.Context, _ string, req RemoveRequest, _ string) (RemoveFunc, error) {
			got = req
			switch req.Plan {
			case "stale":
				return nil, ErrPlanChanged
			case "blocked":
				return nil, RefusedError{Reason: "caddy is the ingress of web"}
			}
			return func(log io.Writer) (RemovalReport, error) {
				_, _ = io.WriteString(log, "web: step 1/1: remove\n")
				return RemovalReport{Commit: "abc", Removed: []string{"stacks/web"}, Kept: []string{}, Warnings: []string{}}, nil
			}, nil
		}})
	do := func(method, token, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := do(http.MethodGet, editor, "/api/v1/stacks/web/removal", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"id":"p1"`) {
		t.Errorf("plan: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(http.MethodGet, applier, "/api/v1/stacks/web/removal", ""); rec.Code != http.StatusForbidden {
		t.Errorf("apply scope reads the removal plan: %d", rec.Code)
	}
	for _, c := range []struct {
		name, token, stack, body string
		want                     int
	}{
		{"apply scope", applier, "web", `{"plan":"p1"}`, http.StatusForbidden},
		{"another stack's token", other, "web", `{"plan":"p1"}`, http.StatusNotFound},
		{"no plan", editor, "web", `{}`, http.StatusBadRequest},
		{"unknown field", editor, "web", `{"plan":"p1","volumes":true}`, http.StatusBadRequest},
		{"data with an edit token", editor, "web", `{"plan":"p1","deleteData":true,"confirm":"web"}`, http.StatusForbidden},
		{"data without the name", admin, "web", `{"plan":"p1","deleteData":true}`, http.StatusConflict},
		{"data with another name", admin, "web", `{"plan":"p1","deleteData":true,"confirm":"db"}`, http.StatusConflict},
		{"stale plan", editor, "web", `{"plan":"stale"}`, http.StatusConflict},
		{"blocked", editor, "web", `{"plan":"blocked"}`, http.StatusConflict},
	} {
		if rec := do(http.MethodDelete, c.token, "/api/v1/stacks/"+c.stack, c.body); rec.Code != c.want {
			t.Errorf("%s: %d, want %d (%s)", c.name, rec.Code, c.want, rec.Body.String())
		}
	}
	rec := do(http.MethodDelete, admin, "/api/v1/stacks/web", `{"plan":"p1","deleteData":true,"confirm":"web","skipBackup":true}`)
	if rec.Code != http.StatusAccepted || !got.DeleteData || !got.SkipBackup {
		t.Fatalf("valid: %d %s %+v", rec.Code, rec.Body.String(), got)
	}
	var job Job
	_ = json.Unmarshal(rec.Body.Bytes(), &job)
	if job.Kind != "remove" || job.Stack != "web" {
		t.Errorf("job %+v", job)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		r := do(http.MethodGet, editor, "/api/v1/jobs/"+job.ID, "")
		var j struct {
			State  string        `json:"state"`
			Result RemovalReport `json:"result"`
		}
		_ = json.Unmarshal(r.Body.Bytes(), &j)
		if j.State == "succeeded" {
			if j.Result.Commit != "abc" || len(j.Result.Removed) != 1 {
				t.Errorf("result %+v", j.Result)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("job: %s", r.Body.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}
