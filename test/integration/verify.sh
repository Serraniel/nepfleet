#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
# nepfleet verify on the local Docker daemon: clean after an apply, and every
# change made behind NepFleet's back is found.
# Usage: verify.sh <nepfleet-binary>   (needs age-keygen)
set -euo pipefail
NF=$(realpath "$1"); T=$(mktemp -d); P=nepfleet-verify-it; NET=nepfleet_verify_it; IMG=nginx:1.29-alpine
fail() { echo "FAIL: $*"; exit 1; }
cleanup() {
  for p in $P $P-gone; do docker compose -p "$p" down -v >/dev/null 2>&1 || true; done
  docker rm -f $P-extra >/dev/null 2>&1 || true
  docker network rm $NET ${NET}_other >/dev/null 2>&1 || true
}
trap cleanup EXIT
cd "$T"
age-keygen -o key.txt 2>/dev/null; export SOPS_AGE_KEY_FILE=$T/key.txt NEPFLEET_STATE=$T/state
"$NF" init fleet >/dev/null && cd fleet
git config commit.gpgsign false; git config user.name e2e; git config user.email e2e@example.invalid
sed -i "s#    age: \[\]#    age: [\"$(age-keygen -y ../key.txt)\"]#; 0,/^spec:/s//spec:\n  ingressNetwork: $NET/" fleet.yaml
stack() { # NAME: a stack with a one-shot, a volume, a label and a $ in its environment
  mkdir -p "stacks/$1"
  printf 'apiVersion: nepfleet/v1alpha1\nkind: Stack\nmetadata: {name: %s}\nspec: {target: local}\n' "$1" > "stacks/$1/stack.yaml"
  cat > "stacks/$1/compose.yaml" <<EOF
services:
  web:
    image: $IMG
    environment: {SECRET: 'pa\$\$word'}
    labels: {example.route: web}
    volumes: [data:/data]
    networks: [default, ingress]
    healthcheck: {test: ["CMD", "test", "!", "-e", "/tmp/broken"], interval: 1s, retries: 1}
  setup:
    image: $IMG
    restart: "no"
    entrypoint: ["true"]
volumes: {data: }
networks: {default: , ingress: {name: $NET, external: true}}
EOF
}
stack $P; stack $P-gone
git add -A && git commit -qm init

clean() { "$NF" verify $P > "$T/out" || { cat "$T/out"; fail "$1: not clean"; }; echo "ok   clean: $1"; }
drift() { # WHAT PATTERN: verify must fail and say so
  if "$NF" verify $P > "$T/out" 2>&1; then cat "$T/out"; fail "$1: verify found nothing"; fi
  grep -qE "$2" "$T/out" || { cat "$T/out"; fail "$1: not what it says"; }
  echo "ok   found: $1"
}
# --no-snapshot: datasafe.sh tests those, and they need free disk space.
apply() { "$NF" apply --yes --no-snapshot --wait 60s $P > "$T/apply" 2>&1 || { cat "$T/apply"; fail "apply"; }; }
recreate() { docker compose -p $P --project-directory "$T/state/stacks/$P" -f "$T/state/stacks/$P/compose.yaml" -f "$T/override.yaml" --env-file "$T/state/stacks/$P/.env" up -d --wait web >/dev/null 2>&1; }
restore() { docker rm -f $P-web-1 >/dev/null; docker compose -p $P --project-directory "$T/state/stacks/$P" -f "$T/state/stacks/$P/compose.yaml" --env-file "$T/state/stacks/$P/.env" up -d --wait web >/dev/null 2>&1; clean "put back"; }

drift "never applied" "missing .*no containers"
"$NF" apply --yes --wait 60s > "$T/apply" 2>&1 || { cat "$T/apply"; fail "apply"; }
clean "after an apply"
"$NF" verify --json $P | grep -q '"clean": true' || fail "--json"

docker rm -f $P-web-1 >/dev/null; drift "a removed container" "missing .*web: no container"; restore
docker stop -t 1 $P-web-1 >/dev/null; drift "a stopped container" "health .*web: exited"; docker start $P-web-1 >/dev/null; sleep 2
docker exec $P-web-1 touch /tmp/broken; sleep 3; drift "an unhealthy container" "health .*web: unhealthy"; restore
docker network disconnect $NET $P-web-1; drift "a lost network" "web: not on network $NET"; docker network connect $NET $P-web-1
docker network create ${NET}_other >/dev/null; docker network connect ${NET}_other $P-web-1
drift "an added network" "web: also on network ${NET}_other"; docker network disconnect ${NET}_other $P-web-1
clean "networks put back"

override() { printf 'services:\n  web:\n    %s\n' "$1" > "$T/override.yaml"; recreate; }
override 'environment: {SECRET: other}'; drift "a changed variable" "web: environment differs: SECRET"
grep -qE 'pa\$|other' "$T/out" && fail "verify shows a variable's value"
restore
override 'labels: {example.route: old}'; drift "a changed label" "web: labels differ: example.route"; restore
override 'volumes: !override []'; drift "a missing volume" "web: nothing mounted at /data"; restore
override 'mem_limit: 64m'; drift "a setting only the hash covers" "web: made from other settings"; restore

docker run -d --name $P-extra --label com.docker.compose.project=$P --label com.docker.compose.service=old $IMG >/dev/null
drift "a service the repository doesn't have" "extra .*old:"; docker rm -f $P-extra >/dev/null

echo "# by hand" >> "$T/state/stacks/$P/compose.yaml"; drift "a file changed by hand" "file .*compose.yaml differs"; apply; clean "applied again"
sed -i 's/route: web/route: new/' "stacks/$P/compose.yaml"; git commit -qam "new route"; drift "a commit that isn't applied" "file .*compose.yaml differs"; apply; clean "the commit applied"

"$NF" verify > "$T/out" || { cat "$T/out"; fail "the whole fleet isn't clean"; }
git rm -rq "stacks/$P-gone"; git commit -qm "drop a stack by hand"
if "$NF" verify > "$T/out" 2>&1; then fail "a stray stack: verify found nothing"; fi
grep -q "$P-gone runs here, but" "$T/out" || { cat "$T/out"; fail "a stray stack: not what it says"; }
echo "ok   found: a stack that left the repository"
# Only what Git and Docker say counts: without NepFleet's record of the last apply, still no drift.
rm -f "$T/state/stacks/$P/.nepfleet/manifest.json"; clean "without NepFleet's own record"
# Nor without any of NepFleet's state (D14): rendered files, records and
# caches are made again, and an apply recreates nothing.
ids=$(docker ps -q --filter label=com.docker.compose.project=$P | sort)
mv "$T/state" "$T/state.lost"; clean "with the state directory gone"
apply; grep -qi "recreate" "$T/apply" && { cat "$T/apply"; fail "an apply without state recreated containers"; }
[ "$(docker ps -q --filter label=com.docker.compose.project=$P | sort)" = "$ids" ] || fail "an apply without state replaced containers"
clean "after an apply without state"
echo PASS
