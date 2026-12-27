// SPDX-License-Identifier: AGPL-3.0-or-later

package render

import (
	"net"
	"net/url"
	"strings"

	"go.yaml.in/yaml/v3"
)

// caddyInternalCA reports a host Caddy gives a certificate from its own CA,
// never a public one: IP addresses, localhost, and names under .localhost,
// .local and .home.arpa (https://caddyserver.com/docs/automatic-https).
func caddyInternalCA(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if net.ParseIP(host) != nil || host == "localhost" {
		return true
	}
	for _, s := range []string{".localhost", ".local", ".home.arpa"} {
		if strings.HasSuffix(host, s) {
			return true
		}
	}
	return false
}

// WithKumaInternalCA lets an AutoKuma HTTP monitor
// (kuma.<id>.http.url) of an https URL on a name Caddy certifies from its
// own CA skip the certificate check (ignore_tls): Kuma doesn't trust that
// CA, so the monitor would be down forever while the app works. It still
// checks that the app answers. A monitor that sets ignore_tls itself is
// left as it is.
func WithKumaInternalCA(compose []byte, env map[string]string) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(compose, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 {
		return compose, nil
	}
	services := mapGet(doc.Content[0], "services")
	if services == nil || services.Kind != yaml.MappingNode {
		return compose, nil
	}
	changed := false
	for i := 1; i < len(services.Content); i += 2 {
		svc := services.Content[i]
		if svc.Kind != yaml.MappingNode || mapGet(svc, "extends") != nil {
			continue
		}
		labels := mapGet(svc, "labels")
		if labels == nil {
			continue
		}
		if labels.Kind == yaml.SequenceNode {
			labels = labelsToMap(labels, env)
		}
		if labels.Kind != yaml.MappingNode {
			continue
		}
		set := false
		for j := 0; j+1 < len(labels.Content); j += 2 {
			p := strings.Split(labels.Content[j].Value, ".")
			if len(p) != 4 || p[0] != "kuma" || p[2] != "http" || p[3] != "url" {
				continue
			}
			key := "kuma." + p[1] + ".http.ignore_tls"
			if mapGet(labels, key) != nil {
				continue
			}
			u, err := url.Parse(string(substitute([]byte(labels.Content[j+1].Value), env)))
			if err != nil || u.Scheme != "https" || !caddyInternalCA(u.Hostname()) {
				continue
			}
			mapSet(labels, key, &yaml.Node{Kind: yaml.ScalarNode, Value: "true", Style: yaml.DoubleQuotedStyle})
			set = true
		}
		if set {
			mapSet(svc, "labels", labels)
			changed = true
		}
	}
	if !changed {
		return compose, nil
	}
	return encodeYAML(&doc, 2)
}
