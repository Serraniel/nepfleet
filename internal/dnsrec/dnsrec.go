// SPDX-License-Identifier: AGPL-3.0-or-later

// Package dnsrec deletes the A and AAAA records that Caddy's "Create the
// sites' DNS records" option (its dynamic DNS module) keeps for a stack's sites,
// through the same DNS provider and token: Cloudflare, Hetzner and deSEC.
// Only records whose every value is one of this host's addresses go; the
// rest are left and listed.
package dnsrec

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Provider reads and deletes a name's records of one type in a zone.
type Provider interface {
	// Values lists the values of name's records of type typ (A or AAAA)
	// in zone; no records is an empty list.
	Values(ctx context.Context, zone, name, typ string) ([]string, error)
	// Delete deletes name's records of type typ in zone that have the
	// values checked before: only those. A record set whose values
	// changed meanwhile stays (ErrChanged).
	Delete(ctx context.Context, zone, name, typ string, values []string) error
}

// Providers are the DNS providers the Caddy template offers that New knows.
var Providers = []string{"cloudflare", "hetzner", "desec"}

// New is the provider by its name in the Caddy template's
// CADDY_DNS_PROVIDER, with that template's DNS_API_TOKEN.
func New(provider, token string) (Provider, error) {
	if token == "" {
		return nil, errors.New("the DNS provider's token is not set")
	}
	switch provider {
	case "cloudflare":
		return &Cloudflare{Token: token}, nil
	case "hetzner":
		return &Hetzner{Token: token}, nil
	case "desec":
		return &DeSEC{Token: token}, nil
	}
	return nil, fmt.Errorf("NepFleet can't delete records at %q", provider)
}

// Result says what Prune did, one line per record set: "A app.example.org
// (203.0.113.7)".
type Result struct {
	Deleted []string
	// Kept are record sets left because a value isn't this host's, with why.
	Kept []string
}

// Prune deletes the A and AAAA records of names (full names under zone,
// not its apex) whose every value is one of ours. A set that also points
// elsewhere is kept whole: someone else uses it. Errors for one name don't
// stop the others.
func Prune(ctx context.Context, p Provider, zone string, names []string, ours []netip.Addr) (Result, error) {
	var res Result
	var errs []error
	for _, name := range names {
		if !strings.HasSuffix(name, "."+zone) {
			res.Kept = append(res.Kept, name+": not under the zone "+zone)
			continue
		}
		for _, typ := range []string{"A", "AAAA"} {
			values, err := p.Values(ctx, zone, name, typ)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s %s: %w", typ, name, err))
				continue
			}
			if len(values) == 0 {
				continue
			}
			line := fmt.Sprintf("%s %s (%s)", typ, name, strings.Join(values, ", "))
			if !allOurs(values, ours) {
				res.Kept = append(res.Kept, line+": points elsewhere, not only at this host")
				continue
			}
			if err := p.Delete(ctx, zone, name, typ, values); err != nil {
				errs = append(errs, fmt.Errorf("deleting %s %s: %w", typ, name, err))
				res.Kept = append(res.Kept, line+": deleting it failed")
				continue
			}
			res.Deleted = append(res.Deleted, line)
		}
	}
	return res, errors.Join(errs...)
}

func allOurs(values []string, ours []netip.Addr) bool {
	for _, v := range values {
		a, err := netip.ParseAddr(strings.TrimSpace(v))
		if err != nil {
			return false
		}
		found := false
		for _, o := range ours {
			if o.Unmap() == a.Unmap() {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// Address services, asked the way Caddy's dynamic DNS module finds the host's public
// address: one over IPv4 and one over IPv6.
var (
	IPv4Service = "https://ipv4.icanhazip.com"
	IPv6Service = "https://ipv6.icanhazip.com"
)

// PublicAddresses are this host's public addresses, as the address
// services see it: the ones Caddy's records point at. Either family may be
// missing; none is an error.
func PublicAddresses(ctx context.Context) ([]netip.Addr, error) {
	var out []netip.Addr
	var errs []error
	for _, s := range []struct{ network, url string }{{"tcp4", IPv4Service}, {"tcp6", IPv6Service}} {
		d := &net.Dialer{Timeout: 10 * time.Second}
		tr := &http.Transport{DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			return d.DialContext(ctx, s.network, addr)
		}}
		hc := &http.Client{Timeout: 15 * time.Second, Transport: tr}
		a, err := askAddress(ctx, hc, s.url)
		tr.CloseIdleConnections()
		if err != nil {
			errs = append(errs, err)
			continue
		}
		out = append(out, a)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("this host's public address is unknown: %w", errors.Join(errs...))
	}
	return out, nil
}

func askAddress(ctx context.Context, hc *http.Client, u string) (netip.Addr, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return netip.Addr{}, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return netip.Addr{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
	if resp.StatusCode != http.StatusOK {
		return netip.Addr{}, fmt.Errorf("%s: %s", u, resp.Status)
	}
	return netip.ParseAddr(strings.TrimSpace(string(raw)))
}

// errNotFound is a 404: no such record set (or zone).
var errNotFound = errors.New("not found")

// request sends one API request with auth as its Authorization header; out,
// when given, takes the JSON answer.
func request(ctx context.Context, hc *http.Client, method, u, auth string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Accept", "application/json")
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return errNotFound
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("the token was refused (%s): it needs DNS edit on the zone", resp.Status)
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(raw[:min(len(raw), 300)])))
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("unexpected answer: %w", err)
	}
	return nil
}

// subname is name relative to zone ("app.vps" for app.vps.example.org).
func subname(zone, name string) (string, error) {
	sub, ok := strings.CutSuffix(name, "."+zone)
	if !ok || sub == "" {
		return "", fmt.Errorf("%s is not a name under %s", name, zone)
	}
	return sub, nil
}

// Cloudflare is the Cloudflare API v4.
type Cloudflare struct {
	Token string
	Base  string // default https://api.cloudflare.com/client/v4
	HTTP  *http.Client
}

type cfEnvelope[T any] struct {
	Success bool `json:"success"`
	Errors  []struct {
		Message string `json:"message"`
	} `json:"errors"`
	Result T `json:"result"`
}

func (c *Cloudflare) get(ctx context.Context, path string, out any) error {
	base := c.Base
	if base == "" {
		base = "https://api.cloudflare.com/client/v4"
	}
	return request(ctx, c.HTTP, http.MethodGet, base+path, "Bearer "+c.Token, out)
}

func (c *Cloudflare) zoneID(ctx context.Context, zone string) (string, error) {
	var env cfEnvelope[[]struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}]
	if err := c.get(ctx, "/zones?name="+url.QueryEscape(zone), &env); err != nil {
		return "", err
	}
	for _, z := range env.Result {
		if z.Name == zone {
			return z.ID, nil
		}
	}
	return "", fmt.Errorf("the token doesn't reach the zone %s", zone)
}

type cfRecord struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Content string `json:"content"`
}

func (c *Cloudflare) records(ctx context.Context, zone, name, typ string) (string, []cfRecord, error) {
	id, err := c.zoneID(ctx, zone)
	if err != nil {
		return "", nil, err
	}
	var env cfEnvelope[[]cfRecord]
	q := url.Values{"type": {typ}, "name": {name}, "per_page": {"100"}}
	if err := c.get(ctx, "/zones/"+url.PathEscape(id)+"/dns_records?"+q.Encode(), &env); err != nil {
		return "", nil, err
	}
	var out []cfRecord
	for _, r := range env.Result {
		if r.Name == name && r.Type == typ { // exact, whatever the filter matched
			out = append(out, r)
		}
	}
	return id, out, nil
}

// Values implements Provider.
func (c *Cloudflare) Values(ctx context.Context, zone, name, typ string) ([]string, error) {
	_, rs, err := c.records(ctx, zone, name, typ)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, r := range rs {
		out = append(out, r.Content)
	}
	return out, nil
}

// Delete implements Provider. Cloudflare keeps each value as a record of
// its own: only those with a checked value go.
func (c *Cloudflare) Delete(ctx context.Context, zone, name, typ string, values []string) error {
	id, rs, err := c.records(ctx, zone, name, typ)
	if err != nil {
		return err
	}
	base := c.Base
	if base == "" {
		base = "https://api.cloudflare.com/client/v4"
	}
	for _, r := range rs {
		if !slices.Contains(values, r.Content) {
			continue
		}
		err := request(ctx, c.HTTP, http.MethodDelete, base+"/zones/"+url.PathEscape(id)+"/dns_records/"+url.PathEscape(r.ID), "Bearer "+c.Token, nil)
		if err != nil && !errors.Is(err, errNotFound) {
			return err
		}
	}
	return nil
}

// Hetzner is the DNS part of the Hetzner Cloud API, which tokens from the
// Hetzner Console's projects use.
type Hetzner struct {
	Token string
	Base  string // default https://api.hetzner.cloud/v1
	HTTP  *http.Client
}

func (h *Hetzner) path(zone, name, typ string) (string, error) {
	sub, err := subname(zone, name)
	if err != nil {
		return "", err
	}
	base := h.Base
	if base == "" {
		base = "https://api.hetzner.cloud/v1"
	}
	return base + "/zones/" + url.PathEscape(zone) + "/rrsets/" + url.PathEscape(sub) + "/" + typ, nil
}

// Values implements Provider.
func (h *Hetzner) Values(ctx context.Context, zone, name, typ string) ([]string, error) {
	u, err := h.path(zone, name, typ)
	if err != nil {
		return nil, err
	}
	var body struct {
		RRSet struct {
			Records []struct {
				Value string `json:"value"`
			} `json:"records"`
		} `json:"rrset"`
	}
	out := []string{}
	if err := request(ctx, h.HTTP, http.MethodGet, u, "Bearer "+h.Token, &body); errors.Is(err, errNotFound) {
		return out, nil
	} else if err != nil {
		return nil, err
	}
	for _, r := range body.RRSet.Records {
		out = append(out, r.Value)
	}
	return out, nil
}

// Delete implements Provider. The set goes whole, so only while it holds
// just the checked values.
func (h *Hetzner) Delete(ctx context.Context, zone, name, typ string, values []string) error {
	u, err := h.path(zone, name, typ)
	if err != nil {
		return err
	}
	if err := sameSet(ctx, h, zone, name, typ, values); err != nil {
		return err
	}
	if err := request(ctx, h.HTTP, http.MethodDelete, u, "Bearer "+h.Token, nil); err != nil && !errors.Is(err, errNotFound) {
		return err
	}
	return nil
}

// DeSEC is the deSEC API.
type DeSEC struct {
	Token string
	Base  string // default https://desec.io/api/v1
	HTTP  *http.Client
}

func (d *DeSEC) path(zone, name, typ string) (string, error) {
	sub, err := subname(zone, name)
	if err != nil {
		return "", err
	}
	base := d.Base
	if base == "" {
		base = "https://desec.io/api/v1"
	}
	return base + "/domains/" + url.PathEscape(zone) + "/rrsets/" + url.PathEscape(sub) + "/" + typ + "/", nil
}

// Values implements Provider.
func (d *DeSEC) Values(ctx context.Context, zone, name, typ string) ([]string, error) {
	u, err := d.path(zone, name, typ)
	if err != nil {
		return nil, err
	}
	var body struct {
		Records []string `json:"records"`
	}
	if err := request(ctx, d.HTTP, http.MethodGet, u, "Token "+d.Token, &body); errors.Is(err, errNotFound) {
		return []string{}, nil
	} else if err != nil {
		return nil, err
	}
	return append([]string{}, body.Records...), nil
}

// Delete implements Provider. The set goes whole, so only while it holds
// just the checked values.
func (d *DeSEC) Delete(ctx context.Context, zone, name, typ string, values []string) error {
	u, err := d.path(zone, name, typ)
	if err != nil {
		return err
	}
	if err := sameSet(ctx, d, zone, name, typ, values); err != nil {
		return err
	}
	if err := request(ctx, d.HTTP, http.MethodDelete, u, "Token "+d.Token, nil); err != nil && !errors.Is(err, errNotFound) {
		return err
	}
	return nil
}

// ErrChanged is a record set whose values changed since they were checked.
var ErrChanged = errors.New("the record set changed since it was checked, so it stays")

// sameSet reads the set again and refuses one that isn't values any more.
func sameSet(ctx context.Context, p Provider, zone, name, typ string, values []string) error {
	now, err := p.Values(ctx, zone, name, typ)
	if err != nil {
		return err
	}
	a, b := slices.Clone(now), slices.Clone(values)
	slices.Sort(a)
	slices.Sort(b)
	if !slices.Equal(a, b) {
		return ErrChanged
	}
	return nil
}
