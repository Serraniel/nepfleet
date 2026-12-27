#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
# nepfleet verify asks the real Caddy, Homepage and Uptime Kuma templates
# whether they acted on a stack's labels. They read the labels of every
# container here: for CI, not for a machine in use.
# Usage: verify-integrations.sh <nepfleet-binary> <templates-checkout>   (needs sops and age-keygen)
set -euo pipefail
NF=$(realpath "$1"); T=$(mktemp -d); NET=nepfleet_verify_int
# A copy of the templates, with Caddy's ports on loopback only: everything
# here reaches Caddy from other containers, and some CI runners have a proxy
# of their own on 127.0.0.2:443, which a bind to 0.0.0.0:443 collides with.
cp -r "$(realpath "$2")" "$T/tpl"; TPL=$T/tpl
sed -i 's#- "80:80"#- "127.0.0.1:18080:80"#; s#- "443:443/udp"#- "127.0.0.1:18443:443/udp"#; s#- "443:443"#- "127.0.0.1:18443:443"#' "$TPL/system/caddy/compose.yaml"
grep -q '127.0.0.1:18443:443"' "$TPL/system/caddy/compose.yaml" || { echo "FAIL: Caddy's ports weren't moved"; exit 1; }
fail() { echo "FAIL: $*"; exit 1; }
cleanup() {
  for p in vi-tls vi-probe vi-kuma vi-homepage vi-caddy; do docker compose -p $p down -v >/dev/null 2>&1 || true; done
  docker network rm $NET >/dev/null 2>&1 || true
}
trap cleanup EXIT
cd "$T"
age-keygen -o key.txt 2>/dev/null; export SOPS_AGE_KEY_FILE=$T/key.txt NEPFLEET_STATE=$T/state
"$NF" init fleet >/dev/null && cd fleet
git config commit.gpgsign false; git config user.name e2e; git config user.email e2e@example.invalid
sed -i "s#      url: https://github.com/Serraniel/nepfleet-templates#      path: $TPL#; /      ref: main/d; s#    age: \[\]#    age: [\"$(age-keygen -y ../key.txt)\"]#; 0,/^spec:/s//spec:\n  ingressNetwork: $NET/" fleet.yaml
stack() { # NAME SPEC
  mkdir -p "stacks/$1"
  printf 'apiVersion: nepfleet/v1alpha1\nkind: Stack\nmetadata: {name: %s}\nspec:\n  target: local\n%s\n' "$1" "$2" > "stacks/$1/stack.yaml"
}
stack vi-caddy '  template: {source: official, name: caddy}
  values: {ACME_EMAIL: admin@example.org}'
stack vi-homepage '  template: {source: official, name: homepage}
  values: {DOMAIN: home.example.test}'
stack vi-kuma '  template: {source: official, name: uptime-kuma}
  values: {DOMAIN: status.example.test}'
head -c 18 /dev/urandom | base64 | tr -d '\n' | "$NF" secret set vi-kuma KUMA_PASSWORD >/dev/null
git add -A && git commit -qm init

apply() { "$NF" apply --yes --wait 240s "$@" > "$T/apply" 2>&1 || { tail -40 "$T/apply"; ports; fail "apply $*"; }; }
# Caddy's ports are sometimes taken on CI runners ("0.0.0.0:443: address
# already in use") with nothing of the earlier steps on them: say who has them.
ports() {
  echo "--- listening on 80 and 443:"
  { sudo -n ss -Hltnup 2>/dev/null || ss -Hltnu; } | grep -E ':(80|443)\s' || echo "(nothing)"
  echo "--- containers:"
  docker ps -a --format '{{.Names}}  {{.Status}}  {{.Ports}}'
}
clean() { # WHAT: within three minutes
  for _ in $(seq 36); do
    if "$NF" verify > "$T/out" 2>&1; then echo "ok   clean: $1"; return; fi
    sleep 5
  done
  cat "$T/out"; fail "$1: not clean"
}
apply; clean "Caddy, Homepage and Uptime Kuma know each other's labels"

feeds="vi-caddy-socket-proxy-1 vi-homepage-socket-proxy-1 vi-kuma-autokuma-1"
page=vi-kuma-status-page-1
docker stop -t 2 $feeds $page >/dev/null
stack vi-probe '  apply: auto'
cat > stacks/vi-probe/compose.yaml <<EOF
services:
  web:
    image: nginx:1.29-alpine
    networks: [ingress]
    labels:
      caddy: probe.example.test
      caddy.reverse_proxy: "{{upstreams 80}}"
      homepage.group: Apps
      homepage.name: Probe
      homepage.href: https://probe.example.test
      kuma.vi-probe.http.name: Probe
      kuma.vi-probe.http.url: http://vi-probe-web-1
networks: {ingress: {name: $NET, external: true}}
EOF
git add -A && git commit -qm "add probe"
apply vi-probe
"$NF" verify > "$T/out" 2>&1 && fail "verify found nothing while nothing reads labels"
for want in "web: Caddy has no route for probe.example.test" "web: Homepage has no tile Probe" "web: Uptime Kuma has no monitor Probe"; do
  grep -qF "$want" "$T/out" || { cat "$T/out"; fail "verify doesn't say: $want"; }
  echo "ok   found: $want"
done
docker start $feeds >/dev/null
want="web: Uptime Kuma's status page doesn't list Probe"
for _ in $(seq 24); do
  "$NF" verify > "$T/out" 2>&1 || true
  if grep -qF "$want" "$T/out"; then break; fi
  sleep 5
done
grep -qF "$want" "$T/out" || { cat "$T/out"; fail "verify doesn't say: $want"; }
echo "ok   found: $want"
docker start $page >/dev/null
clean "once they read labels again"

# A name Caddy certifies from its own CA (.home.arpa): Kuma doesn't trust
# it, so NepFleet has the monitor skip the certificate check, and it is up.
# Kuma reaches the name through an alias of Caddy's on the ingress network.
stack vi-tls '  apply: auto'
cat > stacks/vi-tls/compose.yaml <<EOF
services:
  web:
    image: nginx:1.29-alpine
    networks: [ingress]
    labels:
      caddy: tls.vi.home.arpa
      caddy.reverse_proxy: "{{upstreams 80}}"
      kuma.vi-tls.http.name: TLS probe
      kuma.vi-tls.http.url: https://tls.vi.home.arpa
networks: {ingress: {name: $NET, external: true}}
EOF
git add -A && git commit -qm "add tls probe"
# The name resolves before the monitor exists: a first check that can't
# resolve it may leave the monitor down for minutes (Kuma caches lookups).
docker network disconnect $NET vi-caddy-caddy-1
docker network connect --alias tls.vi.home.arpa $NET vi-caddy-caddy-1
apply vi-tls
[ "$(docker inspect vi-tls-web-1 --format '{{index .Config.Labels "kuma.vi-tls.http.ignore_tls"}}')" = true ] ||
  fail "no ignore_tls on the .home.arpa monitor"
up=""
for _ in $(seq 48); do
  hb=$(docker run --rm --network $NET curlimages/curl:8.17.0 -fsS http://vi-kuma-uptime-kuma-1:3001/api/status-page/heartbeat/status 2>/dev/null || true)
  ids=$(docker run --rm --network $NET curlimages/curl:8.17.0 -fsS http://vi-kuma-uptime-kuma-1:3001/api/status-page/status 2>/dev/null || true)
  id=$(printf '%s' "$ids" | jq -r '.publicGroupList[].monitorList[] | select(.name=="TLS probe") | .id' 2>/dev/null | head -1)
  if [ -n "$id" ] && [ "$(printf '%s' "$hb" | jq -r --arg id "$id" '.heartbeatList[$id][-1].status // empty' 2>/dev/null)" = 1 ]; then up=1; break; fi
  sleep 5
done
if [ -z "$up" ]; then
  echo "TLS probe: monitor id ${id:-none}; its last heartbeats:"
  printf '%s' "$hb" | jq -c --arg id "${id:-}" '.heartbeatList[$id][-5:] // "none"' 2>/dev/null || printf '%s\n' "$hb" | head -c 2000
  docker exec vi-kuma-uptime-kuma-1 getent hosts tls.vi.home.arpa || echo "tls.vi.home.arpa doesn't resolve in Kuma"
  fail "the .home.arpa monitor isn't up"
fi
echo "ok   up: a monitor of a name on Caddy's own CA"
echo PASS
