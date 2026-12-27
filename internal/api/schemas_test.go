// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestSchemasAreServed(t *testing.T) {
	h := Handler(Options{})
	for _, name := range []string{"fleet", "stack", "host", "template"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/schemas/"+name+".schema.json", nil))
		var s struct {
			Schema string `json:"$schema"`
		}
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &s) != nil || s.Schema == "" {
			t.Errorf("%s: %d %.80s", name, rec.Code, rec.Body)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/schema+json" {
			t.Errorf("%s: content type %q", name, ct)
		}
	}
	for _, path := range []string{"/api/v1/schemas/embed.go", "/api/v1/schemas/..%2Fapi.go", "/api/v1/schemas/nope.schema.json"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != 404 {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
}
