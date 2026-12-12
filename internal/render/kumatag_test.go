// SPDX-License-Identifier: AGPL-3.0-or-later

package render

import (
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/Serraniel/neptide/pkg/kuma"
)

func TestWithKumaTag(t *testing.T) {
	in := []byte(`services:
  web:
    image: nginx # pinned
    labels:
      kuma.web.http.name: Web
      kuma.web.http.url: https://web.example.test
      kuma.api.keyword.name: API
      kuma.api.keyword.tag_names: '[{"name": "team", "value": "a"}]'
      kuma.alerts.notification.name: Alerts
  list:
    image: x
    labels:
      - kuma.db.port.name=DB
  odd:
    image: y
    labels:
      kuma.o.http.name: O
      kuma.o.http.tag_names: ${TAGS}
  plain:
    image: z
    labels:
      caddy: web.example.test
`)
	out, err := WithKumaTag(in, "hosta", "shop")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Services map[string]struct {
			Labels map[string]string `yaml:"labels"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	refs := map[string]string{}
	for name, s := range doc.Services {
		for _, r := range kuma.RefsFromLabels(s.Labels, nil) {
			refs[name+":"+r.ID] = r.Key
		}
	}
	want := map[string]string{"web:web": "hosta/shop/web", "web:api": "hosta/shop/api", "list:db": "hosta/shop/db", "odd:o": ""}
	for k, v := range want {
		if refs[k] != v {
			t.Errorf("%s: key %q, want %q (all: %v)", k, refs[k], v, refs)
		}
	}
	web := doc.Services["web"].Labels
	if web["kuma.nepfleet-id.tag.name"] != "nepfleet-id" || web["kuma.nepfleet-id.tag.color"] == "" {
		t.Errorf("the tag isn't defined: %v", web)
	}
	if !strings.Contains(web["kuma.api.keyword.tag_names"], `"team"`) {
		t.Errorf("a template's own tag was lost: %s", web["kuma.api.keyword.tag_names"])
	}
	if _, ok := web["kuma.alerts.notification.tag_names"]; ok {
		t.Error("a notification got a tag")
	}
	if _, ok := doc.Services["plain"].Labels["kuma.nepfleet-id.tag.name"]; ok {
		t.Error("a service without monitors got the tag")
	}
	if !strings.Contains(string(out), "# pinned") {
		t.Error("comments lost")
	}
	again, err := WithKumaTag(out, "hosta", "shop")
	if err != nil || string(again) != string(out) {
		t.Errorf("not stable when applied twice:\n%s", again)
	}
	if same, _ := WithKumaTag(in, "", "shop"); string(same) != string(in) {
		t.Error("changed without a host")
	}
}
