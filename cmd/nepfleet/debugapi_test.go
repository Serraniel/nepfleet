// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseInspect(t *testing.T) {
	raw := `[{"Name":"/app-web-1","Image":"sha256:abc","Path":"/entry.sh","Args":["serve"],"RestartCount":4,
	"State":{"Status":"exited","ExitCode":137,"OOMKilled":true,"Error":"","StartedAt":"2026-12-24T08:00:00Z","FinishedAt":"0001-01-01T00:00:00Z",
	  "Health":{"Status":"unhealthy","Log":[{"Start":"2026-12-24T08:00:05Z","ExitCode":1,"Output":"` + strings.Repeat("o", 3000) + `"}]}},
	"Config":{"Image":"app:1","User":"1000","Env":["PASSWORD=hunter2","A=b=c"]},
	"HostConfig":{"Memory":1048576,"RestartPolicy":{"Name":"always"}},
	"Mounts":[{"Type":"volume","Name":"app_data","Source":"/var/lib/docker/x","Destination":"/data","RW":true},{"Type":"bind","Source":"/srv/c","Destination":"/c","RW":false}],
	"NetworkSettings":{"Networks":{"app_default":{"IPAddress":"172.18.0.2","Aliases":null}},"Ports":{"80/tcp":[{"HostIp":"127.0.0.1","HostPort":"8080"}],"81/tcp":null}}}]`
	d, err := parseInspect(raw)
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "app-web-1" || d.ExitCode != 137 || !d.OOMKilled || d.Restarts != 4 || d.Finished != "" || d.Health != "unhealthy" ||
		len(d.HealthLog) != 1 || len(d.HealthLog[0].Output) > maxHealthOutput+10 || strings.Join(d.Command, " ") != "/entry.sh serve" {
		t.Errorf("%+v", d)
	}
	if strings.Join(d.Env, ",") != "A,PASSWORD" || strings.Join(d.Ports, ",") != "127.0.0.1:8080->80/tcp" {
		t.Errorf("env %v, ports %v", d.Env, d.Ports)
	}
	if d.Mounts[0].Source != "app_data" || d.Mounts[0].ReadOnly || !d.Mounts[1].ReadOnly {
		t.Errorf("mounts %+v", d.Mounts)
	}
	out, _ := json.Marshal(d)
	if strings.Contains(string(out), "hunter2") || strings.Contains(string(out), "null") {
		t.Errorf("a value leaked, or a list is null: %s", out)
	}
	for _, bad := range []string{"", "[]", "{"} {
		if _, err := parseInspect(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
