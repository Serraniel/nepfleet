#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
# nepfleet verify asks the real Caddy, Homepage and Uptime Kuma templates
# whether they acted on a stack's labels. Takes ports 80 and 443, and they read
# the labels of every container here: for CI, not for a machine in use.
# Usage: verify-integrations.sh <nepfleet-binary> <templates-checkout>   (needs sops and age-keygen)
set -euo pipefail
NF=$(realpath "$1"); TPL=$(realpath "$2"); T=$(mktemp -d); NET=nepfleet_verify_int
fail() { echo "FAIL: $*"; exit 1; }
cleanup() {
  for p in vi-probe vi-kuma vi-homepage vi-caddy; do docker compose -p $p down -v >/dev/null 2>&1 || true; done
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
echo PASS
