#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
# A migration killed halfway: the next plan says it never finished and needs a
# confirmation, and a finished apply clears that.
# Usage: migration-interrupted.sh <nepfleet-binary>   (needs sops and age-keygen)
set -euo pipefail
NF=$(realpath "$1"); T=$(mktemp -d); P=nepfleet-migkill-it
fail() { echo "FAIL: $*"; exit 1; }
cleanup() {
  [ -n "${pid:-}" ] && kill -9 "$pid" 2>/dev/null || true
  docker compose -p $P down -v -t 1 >/dev/null 2>&1 || true
  # Only this test's snapshot volumes, never other neptide snapshots.
  docker volume rm $(docker volume ls -q --filter label=neptide.snapshot.of=${P}-app-1) >/dev/null 2>&1 || true
  docker network rm nepfleet_migkill_it >/dev/null 2>&1 || true
  rm -rf "$T"
}
trap cleanup EXIT
export XDG_CACHE_HOME=$T/cache # its own copy of the template source
g() { git -c user.name=it -c user.email=it@example.invalid -c commit.gpgsign=false "$@"; }

# A template in its own git repository: 1.0.0, then 2.0.0 with a migration.
mkdir -p "$T/tpl/apps/app" && g -C "$T/tpl" init -q -b main
template() { # $1 version, $2 migrations
  printf 'apiVersion: nepfleet/v1alpha1\nkind: Template\nmetadata: {name: app, title: App, description: x, tier: app, category: other}\nspec:\n  version: %s\n  compose: compose.yaml\n  images: [{name: alpine, track: patch}]\n%s' "$1" "$2" > "$T/tpl/apps/app/template.yaml"
  printf 'services:\n  app:\n    image: alpine:3.23\n    command: ["sh", "-c", "echo %s >> /data/log; sleep infinity"]\n    volumes: [data:/data]\nvolumes:\n  data:\n' "$1" > "$T/tpl/apps/app/compose.yaml"
  g -C "$T/tpl" add -A && g -C "$T/tpl" commit -qm "$1" --no-verify
}
migration() { # $1 the step before the deploy
  printf '  migrations:\n    - from: ">=1.0.0 <2.0.0"\n      to: 2.0.0\n      description: x\n      backup: recommended\n      rollback: restore\n      steps:\n        - {name: slow, service: app, run: [sh, -c, "%s"]}\n        - {deploy: true}\n' "$1"
}
template 1.0.0 ""

cd "$T" && age-keygen -o key.txt 2>/dev/null && export SOPS_AGE_KEY_FILE=$T/key.txt
"$NF" init fleet >/dev/null && cd fleet
git config commit.gpgsign false; git config user.name it; git config user.email it@example.invalid
sed -i "s#    age: \[\]#    age: [\"$(age-keygen -y ../key.txt)\"]#; 0,/^spec:/s//spec:\n  ingressNetwork: nepfleet_migkill_it/" fleet.yaml
sed -i "s#  templateSources:#  templateSources:\n    - name: local\n      url: file://$T/tpl\n      ref: main#" fleet.yaml
mkdir -p stacks/$P
stack() { # $1 template version
  printf 'apiVersion: nepfleet/v1alpha1\nkind: Stack\nmetadata: {name: %s}\nspec:\n  target: local\n  apply: auto\n  template: {source: local, name: app, version: %s}\n' $P "$1" > stacks/$P/stack.yaml
  g add -A && g commit -qm "$1" --no-verify
}
A() { "$NF" apply --yes --no-lock --wait 30s --state "$T/state" "$@" $P; }
MARK=$T/state/stacks/$P/.nepfleet/migration.json

stack 1.0.0; A >/dev/null

# Killed while a migration step runs.
template 2.0.0 "$(migration 'sleep 300')"
stack 2.0.0
# nepfleet itself in the background, not a subshell: the kill must reach it.
"$NF" apply --yes --no-lock --wait 30s --state "$T/state" --confirm $P $P >"$T/kill.log" 2>&1 & pid=$!
for _ in $(seq 120); do [ -f "$MARK" ] && break; sleep 1; done
[ -f "$MARK" ] || { cat "$T/kill.log"; fail "no mark while the migration ran"; }
sleep 2; kill -9 $pid; wait $pid 2>/dev/null || true; pid=
echo "killed during: $(tail -1 "$T/kill.log")"

out=$("$NF" plan --state "$T/state" $P 2>&1 || true)
echo "$out" | grep -q "never finished" || { echo "$out"; fail "the plan doesn't say the migration was interrupted"; }
out=$(A 2>&1) && fail "applied without a confirmation: $out"
[ -f "$MARK" ] || fail "the mark went without an apply"

# Confirmed, with a step that ends: it finishes and the mark goes.
template 2.0.0 "$(migration 'true')"
A --confirm $P >/dev/null || fail "confirmed apply failed"
[ ! -f "$MARK" ] || fail "mark left after a finished apply"
out=$("$NF" plan --state "$T/state" $P 2>&1 || true)
case "$out" in *"never finished"*) fail "still warns after it finished";; esac
echo PASS
