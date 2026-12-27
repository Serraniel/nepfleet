// SPDX-License-Identifier: AGPL-3.0-or-later

package render

import (
	"strings"
	"testing"
)

func TestCaddyInternalCA(t *testing.T) {
	for host, want := range map[string]bool{
		"ntfy.home.arpa": true, "nas.local": true, "app.localhost": true, "localhost": true,
		"192.168.1.20": true, "::1": true, "NAS.Local.": true,
		"ntfy.example.org": false, "home.arpa.example.org": false, "local": false, "ntfy.test": false,
	} {
		if got := caddyInternalCA(host); got != want {
			t.Errorf("%s: %v", host, got)
		}
	}
}

func TestWithKumaInternalCA(t *testing.T) {
	compose := `services:
  app:
    image: x
    labels:
      kuma.app.http.name: App
      kuma.app.http.url: ${NEPFLEET_URL}/health
  public:
    image: x
    labels:
      kuma.pub.http.url: https://pub.example.org
  own:
    image: x
    labels:
      kuma.own.http.url: https://own.home.arpa
      kuma.own.http.ignore_tls: "false"
  list:
    image: x
    labels:
      - kuma.l.http.url=https://l.local/
  plain:
    image: x
    labels:
      kuma.p.http.url: http://p.local
`
	out, err := WithKumaInternalCA([]byte(compose), map[string]string{"NEPFLEET_URL": "https://app.home.arpa"})
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, want := range []string{`kuma.app.http.ignore_tls: "true"`, `kuma.l.http.ignore_tls: "true"`, `kuma.own.http.ignore_tls: "false"`, "${NEPFLEET_URL}/health"} {
		if !strings.Contains(s, want) {
			t.Errorf("no %s in\n%s", want, s)
		}
	}
	for _, not := range []string{"kuma.pub.http.ignore_tls", "kuma.p.http.ignore_tls", `kuma.own.http.ignore_tls: "true"`} {
		if strings.Contains(s, not) {
			t.Errorf("%s in\n%s", not, s)
		}
	}
	// Nothing to do: the same bytes.
	if out, _ := WithKumaInternalCA([]byte("services:\n  a:\n    image: x\n"), nil); string(out) != "services:\n  a:\n    image: x\n" {
		t.Errorf("%q", out)
	}
}
