// SPDX-License-Identifier: AGPL-3.0-or-later

package dnsrec

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
)

// fake is a zone's records in memory, by "name type".
type fake struct {
	mu      sync.Mutex
	sets    map[string][]string
	deleted []string
}

func (f *fake) Values(_ context.Context, _, name, typ string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.sets[name+" "+typ]...), nil
}

func (f *fake) Delete(_ context.Context, _, name, typ string, _ []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.sets, name+" "+typ)
	f.deleted = append(f.deleted, name+" "+typ)
	return nil
}

var ours = []netip.Addr{netip.MustParseAddr("203.0.113.7"), netip.MustParseAddr("2001:db8::7")}

// Only sets that point at this host alone go; another host's record, a
// shared set, other names and the apex stay.
func TestPruneOnlyMatchingRecords(t *testing.T) {
	f := &fake{sets: map[string][]string{
		"app.example.test A":       {"203.0.113.7"},
		"app.example.test AAAA":    {"2001:db8:0::7"}, // the same address, written differently
		"other.example.test A":     {"203.0.113.7"},   // not this stack's name
		"moved.example.test A":     {"198.51.100.1"},  // points at another host now
		"shared.example.test A":    {"203.0.113.7", "198.51.100.1"},
		"example.test A":           {"203.0.113.7"},
		"app.elsewhere.example A":  {"203.0.113.7"},
		"broken.example.test AAAA": {"not-an-address"},
	}}
	names := []string{"app.example.test", "moved.example.test", "shared.example.test", "example.test", "app.elsewhere.example", "broken.example.test", "gone.example.test"}
	res, err := Prune(context.Background(), f, "example.test", names, ours)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(f.deleted)
	if want := []string{"app.example.test A", "app.example.test AAAA"}; !slices.Equal(f.deleted, want) {
		t.Errorf("deleted %v, want %v", f.deleted, want)
	}
	for _, k := range []string{"other.example.test A", "moved.example.test A", "shared.example.test A", "example.test A", "app.elsewhere.example A", "broken.example.test AAAA"} {
		if _, ok := f.sets[k]; !ok {
			t.Errorf("%s was deleted", k)
		}
	}
	if len(res.Deleted) != 2 || !strings.Contains(res.Deleted[0], "203.0.113.7") {
		t.Errorf("deleted: %v", res.Deleted)
	}
	kept := strings.Join(res.Kept, "\n")
	for _, want := range []string{"moved.example.test (198.51.100.1): points elsewhere", "shared.example.test", "example.test: not under the zone", "app.elsewhere.example: not under", "broken.example.test"} {
		if !strings.Contains(kept, want) {
			t.Errorf("kept should name %q:\n%s", want, kept)
		}
	}
}

func TestNew(t *testing.T) {
	for _, p := range Providers {
		if _, err := New(p, "t"); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
	if _, err := New("none", "t"); err == nil {
		t.Error("none is no provider")
	}
	if _, err := New("cloudflare", ""); err == nil {
		t.Error("no token")
	}
}

// server answers one provider's API from a map of path → JSON and records
// the requests.
type server struct {
	mu   sync.Mutex
	seen []string
	auth []string
}

func (s *server) start(t *testing.T, answers map[string]any) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.seen = append(s.seen, r.Method+" "+r.URL.RequestURI())
		s.auth = append(s.auth, r.Header.Get("Authorization"))
		s.mu.Unlock()
		v, ok := answers[r.Method+" "+r.URL.RequestURI()]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if v == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_ = json.NewEncoder(w).Encode(v)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestCloudflare(t *testing.T) {
	var s server
	srv := s.start(t, map[string]any{
		"GET /zones?name=example.test": map[string]any{"success": true, "result": []any{map[string]any{"id": "z1", "name": "example.test"}}},
		"GET /zones/z1/dns_records?name=app.example.test&per_page=100&type=A": map[string]any{"success": true, "result": []any{
			map[string]any{"id": "r1", "name": "app.example.test", "type": "A", "content": "203.0.113.7"},
			map[string]any{"id": "r9", "name": "x.app.example.test", "type": "A", "content": "203.0.113.7"},
			map[string]any{"id": "r5", "name": "app.example.test", "type": "A", "content": "198.51.100.5"}, // added meanwhile
		}},
		"GET /zones/z1/dns_records?name=app.example.test&per_page=100&type=AAAA": map[string]any{"success": true, "result": []any{}},
		"DELETE /zones/z1/dns_records/r1":                                        map[string]any{"success": true},
	})
	p := &Cloudflare{Token: "tok", Base: srv.URL}
	v, err := p.Values(context.Background(), "example.test", "app.example.test", "A")
	if err != nil || !slices.Equal(v, []string{"203.0.113.7", "198.51.100.5"}) {
		t.Fatalf("values %v %v", v, err)
	}
	if v, err := p.Values(context.Background(), "example.test", "app.example.test", "AAAA"); err != nil || len(v) != 0 {
		t.Fatalf("no AAAA: %v %v", v, err)
	}
	// Only the checked value goes.
	if err := p.Delete(context.Background(), "example.test", "app.example.test", "A", []string{"203.0.113.7"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(s.seen, "DELETE /zones/z1/dns_records/r1") || slices.Contains(s.seen, "DELETE /zones/z1/dns_records/r9") ||
		slices.Contains(s.seen, "DELETE /zones/z1/dns_records/r5") {
		t.Errorf("requests: %v", s.seen)
	}
	if s.auth[0] != "Bearer tok" {
		t.Errorf("auth %q", s.auth[0])
	}
	if _, err := p.Values(context.Background(), "other.test", "app.other.test", "A"); err == nil {
		t.Error("a zone the token doesn't reach")
	}
}

func TestHetzner(t *testing.T) {
	var s server
	srv := s.start(t, map[string]any{
		"GET /zones/example.test/rrsets/app.vps/A":    map[string]any{"rrset": map[string]any{"name": "app.vps", "type": "A", "records": []any{map[string]any{"value": "203.0.113.7"}}}},
		"DELETE /zones/example.test/rrsets/app.vps/A": map[string]any{"action": map[string]any{"id": 1}},
	})
	p := &Hetzner{Token: "tok", Base: srv.URL}
	v, err := p.Values(context.Background(), "example.test", "app.vps.example.test", "A")
	if err != nil || !slices.Equal(v, []string{"203.0.113.7"}) {
		t.Fatalf("values %v %v", v, err)
	}
	if v, err := p.Values(context.Background(), "example.test", "app.vps.example.test", "AAAA"); err != nil || len(v) != 0 {
		t.Fatalf("404 is none: %v %v", v, err)
	}
	// The set changed since it was checked: it stays.
	if err := p.Delete(context.Background(), "example.test", "app.vps.example.test", "A", []string{"198.51.100.5"}); !errors.Is(err, ErrChanged) {
		t.Fatalf("changed set: %v", err)
	}
	if slices.Contains(s.seen, "DELETE /zones/example.test/rrsets/app.vps/A") {
		t.Fatal("a changed set was deleted")
	}
	if err := p.Delete(context.Background(), "example.test", "app.vps.example.test", "A", []string{"203.0.113.7"}); err != nil {
		t.Fatal(err)
	}
	if s.auth[0] != "Bearer tok" || !slices.Contains(s.seen, "DELETE /zones/example.test/rrsets/app.vps/A") {
		t.Errorf("%v %v", s.auth, s.seen)
	}
	if err := p.Delete(context.Background(), "example.test", "example.test", "A", nil); err == nil {
		t.Error("the apex is never a record set to delete")
	}
}

func TestDeSEC(t *testing.T) {
	var s server
	srv := s.start(t, map[string]any{
		"GET /domains/example.test/rrsets/app/AAAA/":    map[string]any{"subname": "app", "type": "AAAA", "records": []any{"2001:db8::7"}},
		"DELETE /domains/example.test/rrsets/app/AAAA/": nil,
	})
	p := &DeSEC{Token: "tok", Base: srv.URL}
	v, err := p.Values(context.Background(), "example.test", "app.example.test", "AAAA")
	if err != nil || !slices.Equal(v, []string{"2001:db8::7"}) {
		t.Fatalf("values %v %v", v, err)
	}
	if err := p.Delete(context.Background(), "example.test", "app.example.test", "AAAA", []string{"2001:db8::7"}); err != nil {
		t.Fatal(err)
	}
	if s.auth[0] != "Token tok" {
		t.Errorf("auth %q", s.auth[0])
	}
}

func TestRefusedToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	p := &DeSEC{Token: "tok", Base: srv.URL}
	if _, err := p.Values(context.Background(), "example.test", "app.example.test", "A"); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Errorf("%v", err)
	}
}

func TestAskAddress(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("203.0.113.7\n"))
	}))
	defer srv.Close()
	a, err := askAddress(context.Background(), srv.Client(), srv.URL)
	if err != nil || a != netip.MustParseAddr("203.0.113.7") {
		t.Errorf("%v %v", a, err)
	}
}
