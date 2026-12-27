// SPDX-License-Identifier: AGPL-3.0-or-later

package render

import (
	"encoding/json"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/Serraniel/neptide/pkg/kuma"
)

// kumaTagColor is the colour of the tag in Uptime Kuma, which needs one.
const kumaTagColor = "#2563eb"

// kumaEntities are AutoKuma types that are no monitor.
var kumaEntities = map[string]bool{"tag": true, "notification": true, "docker_host": true, "status_page": true, "maintenance": true}

// WithKumaTag gives every AutoKuma monitor (kuma.<id>.<type>.name) a
// kuma.MatchTag tag whose value is "<host>/<stack>/<id>", and defines that
// tag on the service. AutoKuma 1.0 and later tag nothing themselves, so
// without it a monitor can't be told from another host's of the same name:
// maintenance windows skipped it, and removal didn't wait for it (#457).
// Services that use extends are left alone, and so are tag_names labels
// that aren't plain JSON.
func WithKumaTag(compose []byte, host, stack string, env map[string]string) ([]byte, error) {
	if host == "" {
		return compose, nil
	}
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
		tagged := false
		for j := 0; j+1 < len(labels.Content); j += 2 {
			p := strings.Split(labels.Content[j].Value, ".")
			if len(p) != 4 || p[0] != "kuma" || p[3] != "name" || kumaEntities[p[2]] {
				continue
			}
			key := "kuma." + p[1] + "." + p[2] + ".tag_names"
			value, ok := withTag(mapGet(labels, key), host+"/"+stack+"/"+p[1])
			if !ok {
				continue
			}
			mapSet(labels, key, &yaml.Node{Kind: yaml.ScalarNode, Value: value, Style: yaml.SingleQuotedStyle})
			tagged = true
		}
		if !tagged {
			continue
		}
		tag := "kuma." + kuma.MatchTag + ".tag."
		mapSet(labels, tag+"name", &yaml.Node{Kind: yaml.ScalarNode, Value: kuma.MatchTag})
		mapSet(labels, tag+"color", &yaml.Node{Kind: yaml.ScalarNode, Value: kumaTagColor, Style: yaml.DoubleQuotedStyle})
		mapSet(svc, "labels", labels)
		changed = true
	}
	if !changed {
		return compose, nil
	}
	return encodeYAML(&doc, 2)
}

// withTag adds {"name": kuma.MatchTag, "value": value} to a tag_names
// label, or replaces the value of one already there. ok is false when the
// label isn't a JSON list, which is then kept as it is.
func withTag(old *yaml.Node, value string) (string, bool) {
	var tags []map[string]any
	if old != nil && strings.TrimSpace(old.Value) != "" {
		if old.Kind != yaml.ScalarNode || json.Unmarshal([]byte(old.Value), &tags) != nil {
			return "", false
		}
	}
	found := false
	for _, t := range tags {
		if t["name"] == kuma.MatchTag {
			t["value"] = value
			found = true
		}
	}
	if !found {
		tags = append(tags, map[string]any{"name": kuma.MatchTag, "value": value})
	}
	b, err := json.Marshal(tags)
	return string(b), err == nil
}
