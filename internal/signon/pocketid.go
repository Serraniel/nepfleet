// SPDX-License-Identifier: AGPL-3.0-or-later

package signon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// PocketID manages clients through Pocket ID's admin API (2.19 or newer:
// client IDs and secrets chosen by the caller), with its static API key.
//
// Pocket ID 3 moved the admin API: clients are under /api/admin/clients,
// a client's note is "notes" instead of "description", and errors are
// problem details. Which one answers is found out on the first call.
type PocketID struct {
	// URL is Pocket ID's APP_URL, which is also its issuer.
	URL    string
	APIKey string
	// HTTP is the client to use; nil means one with a 20 second timeout.
	HTTP *http.Client

	mu sync.Mutex
	v3 *bool // nil: not asked yet
}

// isV3 asks Pocket ID once whether it has the admin API of version 3.
func (p *PocketID) isV3(ctx context.Context) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.v3 != nil {
		return *p.v3, nil
	}
	var page json.RawMessage
	err := p.do(ctx, http.MethodGet, "/api/admin/clients?limit=1", nil, &page)
	switch {
	case err == nil:
		v := true
		p.v3 = &v
	// 2 has no such route: a 404, or its web app's page for paths it doesn't know.
	case errors.Is(err, errNotFound), errors.Is(err, errNotJSON):
		v := false
		p.v3 = &v
	default:
		return false, fmt.Errorf("pocket-id: %w", err)
	}
	return *p.v3, nil
}

// clientsPath is where the version that answers keeps its clients.
func (p *PocketID) clientsPath(ctx context.Context) (string, error) {
	v3, err := p.isV3(ctx)
	if err != nil {
		return "", err
	}
	if v3 {
		return "/api/admin/clients", nil
	}
	return "/api/oidc/clients", nil
}

// Kind implements Provider.
func (p *PocketID) Kind() string { return "pocket-id" }

// Issuer implements Provider.
func (p *PocketID) Issuer() string { return strings.TrimSuffix(p.URL, "/") }

// errNotFound is an answer 404: no such client (or, from an older Pocket
// ID, no such endpoint).
var errNotFound = errors.New("not found")

// errNotJSON: a 2xx answer that isn't the JSON asked for.
var errNotJSON = errors.New("unexpected answer")

// pidClient is the part of Pocket ID's OidcClientDto NepFleet compares.
type pidClient struct {
	CallbackURLs       []string `json:"callbackURLs"`
	LogoutCallbackURLs []string `json:"logoutCallbackURLs"`
	IsPublic           bool     `json:"isPublic"`
}

// pidSecret is an OidcClientSecretDto: its value never comes back, only
// the first characters.
type pidSecret struct {
	ID       string `json:"id"`
	Prefix   string `json:"prefix"`
	IsActive bool   `json:"isActive"`
}

// secretPrefixLen is how many characters of a secret Pocket ID shows
// (model.OidcClientSecretPrefixLength).
const secretPrefixLen = 4

// Plan implements Provider.
func (p *PocketID) Plan(ctx context.Context, c Client) (Change, error) {
	var ch Change
	raw, err := p.client(ctx, c.ID)
	if errors.Is(err, errNotFound) {
		ch.Create, ch.Secret = true, c.Secret != ""
		ch.Diff = append(ch.Diff, "+ client "+c.ID)
		for _, u := range c.Callbacks {
			ch.Diff = append(ch.Diff, "+ callback "+u)
		}
		for _, u := range c.LogoutCallbacks {
			ch.Diff = append(ch.Diff, "+ logout callback "+u)
		}
		return ch, nil
	}
	if err != nil {
		return ch, err
	}
	var have pidClient
	if err := json.Unmarshal(raw, &have); err != nil {
		return ch, fmt.Errorf("pocket-id: reading client %s: %w", c.ID, err)
	}
	ch.Diff = append(ch.Diff, urlDiff("callback", have.CallbackURLs, c.Callbacks)...)
	ch.Diff = append(ch.Diff, urlDiff("logout callback", have.LogoutCallbackURLs, c.LogoutCallbacks)...)
	ch.Update = len(ch.Diff) > 0
	if c.Secret != "" && !have.IsPublic {
		known, err := p.knowsSecret(ctx, c)
		if err != nil {
			return ch, err
		}
		if !known {
			ch.Secret = true
			ch.Diff = append(ch.Diff, "+ client secret (stored encrypted in the stack's secrets)")
		}
	}
	return ch, nil
}

// Ensure implements Provider.
func (p *PocketID) Ensure(ctx context.Context, c Client) error {
	ch, err := p.Plan(ctx, c)
	if err != nil || ch.Empty() {
		return err
	}
	v3, err := p.isV3(ctx)
	if err != nil {
		return err
	}
	path, err := p.clientPath(ctx, c.ID)
	if err != nil {
		return err
	}
	if ch.Create {
		body := map[string]any{
			"id": c.ID, "name": c.Name,
			"callbackURLs": nonNil(c.Callbacks), "logoutCallbackURLs": nonNil(c.LogoutCallbacks),
		}
		if v3 {
			body["notes"] = c.Description
		} else {
			body["description"] = c.Description
		}
		var created struct {
			CreatedSecret *pidSecret `json:"createdSecret"`
		}
		clients, err := p.clientsPath(ctx)
		if err != nil {
			return err
		}
		if err := p.do(ctx, http.MethodPost, clients, body, &created); err != nil {
			return fmt.Errorf("pocket-id: creating client %s: %w", c.ID, err)
		}
		// With "create a client secret automatically" set, Pocket ID made
		// one nobody knows: the stack uses its own.
		if s := created.CreatedSecret; s != nil && s.ID != "" {
			if err := p.do(ctx, http.MethodDelete, path+"/secrets/"+url.PathEscape(s.ID), nil, nil); err != nil {
				return fmt.Errorf("pocket-id: removing the generated secret of client %s: %w", c.ID, err)
			}
		}
	}
	if ch.Update {
		if err := p.updateCallbacks(ctx, v3, path, c); err != nil {
			return fmt.Errorf("pocket-id: updating client %s: %w", c.ID, err)
		}
	}
	if ch.Secret {
		if err := p.do(ctx, http.MethodPost, path+"/secrets", map[string]any{"secret": c.Secret}, nil); err != nil {
			return fmt.Errorf("pocket-id: adding the secret of client %s: %w", c.ID, err)
		}
	}
	return nil
}

// Remove implements Provider.
func (p *PocketID) Remove(ctx context.Context, c Client) (bool, error) {
	raw, err := p.client(ctx, c.ID)
	if errors.Is(err, errNotFound) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	var have struct {
		Description string `json:"description"`
		Notes       string `json:"notes"` // Pocket ID 3
	}
	if err := json.Unmarshal(raw, &have); err != nil {
		return false, fmt.Errorf("pocket-id: reading client %s: %w", c.ID, err)
	}
	if have.Description != c.Description && have.Notes != c.Description {
		return false, nil // not the client NepFleet made, or changed by hand since
	}
	path, err := p.clientPath(ctx, c.ID)
	if err != nil {
		return false, err
	}
	if err := p.do(ctx, http.MethodDelete, path, nil, nil); err != nil && !errors.Is(err, errNotFound) {
		return false, fmt.Errorf("pocket-id: deleting client %s: %w", c.ID, err)
	}
	return true, nil
}

// knowsSecret: an active secret of the client starts like the stored one.
// Pocket ID keeps only a hash and the first characters, so this is as
// close as the API lets anyone check.
func (p *PocketID) knowsSecret(ctx context.Context, c Client) (bool, error) {
	path, err := p.clientPath(ctx, c.ID)
	if err != nil {
		return false, err
	}
	var secrets []pidSecret
	if err := p.do(ctx, http.MethodGet, path+"/secrets", nil, &secrets); err != nil {
		return false, fmt.Errorf("pocket-id: reading the secrets of client %s: %w", c.ID, err)
	}
	if len(c.Secret) <= secretPrefixLen {
		return false, nil
	}
	for _, s := range secrets {
		if s.IsActive && s.Prefix == c.Secret[:secretPrefixLen] {
			return true, nil
		}
	}
	return false, nil
}

func (p *PocketID) clientPath(ctx context.Context, id string) (string, error) {
	clients, err := p.clientsPath(ctx)
	if err != nil {
		return "", err
	}
	return clients + "/" + url.PathEscape(id), nil
}

// updateCallbacks changes only the client's callbacks: what an admin set
// there (groups, consent, token lifetimes) stays.
func (p *PocketID) updateCallbacks(ctx context.Context, v3 bool, path string, c Client) error {
	if v3 {
		return p.do(ctx, http.MethodPatch, path, map[string]any{
			"callbackURLs": nonNil(c.Callbacks), "logoutCallbackURLs": nonNil(c.LogoutCallbacks)}, nil)
	}
	// Pocket ID 2 has no PATCH: the client as it has it, callbacks changed.
	var raw json.RawMessage
	if err := p.do(ctx, http.MethodGet, path, nil, &raw); err != nil {
		return err
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		return err
	}
	body["callbackURLs"] = nonNil(c.Callbacks)
	body["logoutCallbackURLs"] = nonNil(c.LogoutCallbacks)
	return p.do(ctx, http.MethodPut, path, body, nil)
}

// client is the client's JSON, or errNotFound.
func (p *PocketID) client(ctx context.Context, id string) (json.RawMessage, error) {
	path, err := p.clientPath(ctx, id)
	if err != nil {
		return nil, err
	}
	var raw json.RawMessage
	err = p.do(ctx, http.MethodGet, path, nil, &raw)
	if err != nil && !errors.Is(err, errNotFound) {
		return nil, fmt.Errorf("pocket-id: reading client %s: %w", id, err)
	}
	return raw, err
}

// do sends one API request; out, when given, takes the JSON answer.
func (p *PocketID) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, p.Issuer()+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("X-API-Key", p.APIKey)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	hc := p.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("%s is unreachable: %w", p.Issuer(), err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return errNotFound
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("the API key was refused (%s): is STATIC_API_KEY set in the provider stack?", resp.Status)
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return fmt.Errorf("%s: %s", resp.Status, apiError(raw))
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%w: %w", errNotJSON, err)
	}
	return nil
}

// apiError is the error message of Pocket ID's ErrorDto (2) or problem
// details (3), or a short body.
func apiError(raw []byte) string {
	var e struct {
		Error  string `json:"error"`
		Detail string `json:"detail"`
	}
	if json.Unmarshal(raw, &e) == nil {
		if e.Detail != "" {
			return e.Detail
		}
		if e.Error != "" {
			return e.Error
		}
	}
	s := strings.TrimSpace(string(raw))
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

// urlDiff lists the URLs to remove and to add, or nothing when they match.
func urlDiff(what string, have, want []string) []string {
	if sameURLs(have, want) {
		return nil
	}
	var out []string
	for _, u := range have {
		out = append(out, "- "+what+" "+u)
	}
	for _, u := range want {
		out = append(out, "+ "+what+" "+u)
	}
	return out
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
