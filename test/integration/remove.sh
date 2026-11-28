#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
# Removing a stack: an encrypted backup first, the containers gone, the
# volume kept, one commit of only the stack's directory. A rollback brings
# the stack back and restore puts the backup's data back. With
# --delete-data, the volume goes too.
# Usage: remove.sh <nepfleet-binary>   (needs sops, age and age-keygen)
set -euo pipefail
NF=$(realpath "$1"); T=$(mktemp -d); P=nepfleet-remove-it
fail() { echo "FAIL: $*"; exit 1; }
cleanup() {
  docker compose -p $P down -v >/dev/null 2>&1 || true
  docker volume rm ${P}_data >/dev/null 2>&1 || true
  # Only this test's safety copies.
  docker volume rm $(docker volume ls -q --filter label=nepfleet.restore.of=${P}_data) >/dev/null 2>&1 || true
  docker network rm nepfleet_remove_it >/dev/null 2>&1 || true
}
trap cleanup EXIT
cd "$T" && age-keygen -o key.txt 2>/dev/null && export SOPS_AGE_KEY_FILE=$T/key.txt
"$NF" init fleet >/dev/null && cd fleet
git config commit.gpgsign false; git config user.name it; git config user.email it@example.invalid
sed -i "s#    age: \[\]#    age: [\"$(age-keygen -y ../key.txt)\"]#; 0,/^spec:/s//spec:\n  ingressNetwork: nepfleet_remove_it/" fleet.yaml
mkdir -p stacks/$P
printf 'apiVersion: nepfleet/v1alpha1\nkind: Stack\nmetadata: {name: %s}\nspec: {target: local, apply: auto}\n' $P > stacks/$P/stack.yaml
# A volume, and a bind mount in the working directory (./config) whose
# files the container writes as root.
printf 'services:\n  app:\n    image: alpine:3.23\n    command: ["sh", "-c", "[ -f /data/log ] || echo v1 > /data/log; echo kept > /config/settings; sleep infinity"]\n    volumes: [data:/data, ./config:/config]\nvolumes:\n  data:\n' > stacks/$P/compose.yaml
W="$T/state/stacks/$P"
git add -A && git commit -qm "add $P"
S=(--state "$T/state")
data() { docker run --rm -v ${P}_data:/d alpine:3.23 cat /d/log; }

"$NF" apply --yes --wait 60s "${S[@]}" $P >/dev/null
[ "$(data)" = "v1" ] || fail "v1 data: '$(data)'"

out=$("$NF" remove --yes "${S[@]}" $P 2>&1) || { echo "$out"; fail "remove failed"; }
echo "$out" | tail -8
echo "$out" | grep -q "back up its volumes" || fail "the plan does not show the backup"
[ -z "$(docker ps -aq --filter label=com.docker.compose.project=$P)" ] || fail "containers left"
docker volume inspect ${P}_data >/dev/null || fail "the volume must be kept"
[ ! -e stacks/$P ] || fail "the stack directory is still there"
echo "$out" | grep -q "config/ (not in the backup)" || fail "the plan does not list the bind mount's data"
[ "$(cat "$W/config/settings")" = kept ] || fail "the bind mount's data must be kept"
[ ! -e "$W/compose.yaml" ] && [ ! -e "$W/.env" ] || fail "the rendered files must go"
[ "$(git log -1 --format=%s)" = "chore($P): remove the stack" ] || fail "commit: $(git log -1 --format=%s)"
[ "$(git show --name-only --format= HEAD | grep -cv "^stacks/$P/")" = 0 ] || fail "the commit has other files"
archive=$(ls "$T"/state/removed/$P-*.tar.gz.age) || fail "no encrypted backup"

# Back from history, the data changed, and the backup restored over it.
"$NF" rollback --yes "${S[@]}" $P >/dev/null || fail "rollback of the removed stack"
[ -n "$(docker compose -p $P ps -q app)" ] || fail "not running after the rollback"
docker run --rm -v ${P}_data:/d alpine:3.23 sh -c 'echo changed > /d/log'
"$NF" restore "${S[@]}" $P --archive "$archive" --yes >/dev/null || fail "restore from the removal's backup"
[ "$(data)" = "v1" ] || fail "restored data: '$(data)'"

# With the data: the volume goes too.
"$NF" remove "${S[@]}" $P --no-backup --delete-data --confirm $P >/dev/null || fail "remove with the data"
if docker volume inspect ${P}_data >/dev/null 2>&1; then fail "the volume must be deleted"; fi
[ ! -e "$W" ] || fail "with the data, the working directory must go: $(ls -A "$W")"
echo PASS
