#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
# An agent's whole loop over MCP against the local Docker daemon: a stack
# doesn't start, the agent finds out why, fixes its files, applies, checks.
# Usage: mcp.sh <nepfleet-binary>   (needs age-keygen, curl, jq)
set -euo pipefail
NF=$(realpath "$1"); T=$(mktemp -d); P=nepfleet-mcp-it; IMG=alpine:3.22; PORT=${PORT:-17480}
SRV=
fail() { echo "FAIL: $*"; tail -20 "$T/serve.log" 2>/dev/null || true; exit 1; }
cleanup() {
  [ -z "$SRV" ] || kill "$SRV" 2>/dev/null || true
  docker compose -p $P down -v -t 1 >/dev/null 2>&1 || true
}
trap cleanup EXIT
cd "$T"
age-keygen -o key.txt 2>/dev/null; export SOPS_AGE_KEY_FILE=$T/key.txt NEPFLEET_STATE=$T/state
"$NF" init fleet >/dev/null && cd fleet
git config commit.gpgsign false; git config user.name e2e; git config user.email e2e@example.invalid
sed -i "s#    age: \[\]#    age: [\"$(age-keygen -y ../key.txt)\"]#" fleet.yaml
for s in $P other; do
  mkdir -p stacks/$s
  printf 'apiVersion: nepfleet/v1alpha1\nkind: Stack\nmetadata: {name: %s}\nspec: {target: local}\n' $s > stacks/$s/stack.yaml
  cat > stacks/$s/compose.yaml <<YAML
services:
  app:
    image: $IMG
    init: true
    environment: {TOKEN: hunter2}
    command: ["sh", "-c", "echo looking for /tmp/redy; sleep 600"]
    healthcheck: {test: ["CMD-SHELL", "test -e /tmp/ready || { echo not ready yet; exit 1; }"], interval: 1s, retries: 2}
YAML
done
git add -A && git commit -qm init

"$NF" serve --fleet . --listen 127.0.0.1:$PORT --reconcile 0 --updates 0 --mcp --allow-exec 2> "$T/serve.log" &
SRV=$!
for _ in $(seq 50); do curl -fs -o /dev/null http://127.0.0.1:$PORT/healthz && break; sleep 0.2; done
TOKEN=$("$NF" token create --name agent --scope edit --stack $P --expires 1h 2>/dev/null)

rpc() { # METHOD PARAMS; the Host is a public name, as behind a tunnel
  curl -sS --max-time 100 http://127.0.0.1:$PORT/api/v1/mcp -H "Authorization: Bearer $TOKEN" -H 'Host: fleet.example.org' \
    -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
    -d "$(jq -nc --arg m "$1" --argjson p "$2" '{jsonrpc: "2.0", id: 1, method: $m, params: $p}')"
}
call() { # TOOL ARGS: prints the tool's text; fails when the tool does
  rpc tools/call "$(jq -nc --arg n "$1" --argjson a "$2" '{name: $n, arguments: $a}')" > "$T/reply"
  jq -r '.result.content[0].text // .error.message' "$T/reply"
  [ "$(jq -r '.result.isError // false' "$T/reply")" = false ] && jq -e .result "$T/reply" >/dev/null
}
one="{\"stack\":\"$P\"}"
apply() { # plan, apply what was planned, wait; prints the job
  local plan job
  plan=$(call get_plan "$one" | jq -r .id)
  job=$(call apply_stack "$(jq -nc --arg p "$plan" --arg s $P '{stack: $s, plan: $p}')" | jq -r .id)
  call get_job "{\"id\":\"$job\",\"wait\":50}"
}

rpc initialize '{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"it","version":"1"}}' | jq -e '.result.serverInfo.name == "nepfleet"' >/dev/null || fail "initialize"
rpc tools/list '{}' | jq -r '.result.tools[].name' > "$T/tools"
grep -qx exec_in_container "$T/tools" || fail "exec isn't offered"
grep -qx doctor "$T/tools" && fail "an edit token sees admin tools"
[ "$(call list_stacks '{}' | jq -r '.[].name')" = $P ] || fail "the token's stacks"
call get_plan '{"stack":"other"}' >/dev/null && fail "another stack is readable"
echo "ok   connected, limited to its stack"

# Started past the health gate, so there is something to look at.
docker compose -p $P -f stacks/$P/compose.yaml up -d >/dev/null 2>&1
for _ in $(seq 20); do call list_containers "$one" | grep -q '"unhealthy"' && break; sleep 0.5; done
C=$(call list_containers "$one" | jq -r '.[0].name')
ct="{\"stack\":\"$P\",\"container\":\"$C\"}"
call container_logs "$ct" | grep -q 'looking for /tmp/redy' || fail "logs"
call inspect_container "$ct" > "$T/inspect" || fail "inspect: $(cat "$T/inspect")"
jq -e '.health == "unhealthy" and (.healthLog[-1].output | contains("not ready yet")) and (.env | index("TOKEN")) and .usage.memory' "$T/inspect" >/dev/null || fail "inspect: $(cat "$T/inspect")"
grep -q hunter2 "$T/inspect" && fail "inspect shows a variable's value"
call exec_in_container "$(jq -c '. + {command: ["sh", "-c", "ls /tmp/ready; exit 4"]}' <<< "$ct")" | jq -e '.exitCode == 4 and (.output | contains("No such file"))' >/dev/null || fail "exec"
call exec_in_container "$(jq -c '. + {command: ["sleep", "20"], timeout: 1}' <<< "$ct")" | jq -e .timedOut >/dev/null || fail "exec timeout"
call exec_in_container "{\"stack\":\"$P\",\"container\":\"other-app-1\",\"command\":[\"id\"]}" >/dev/null && fail "exec in a container that isn't the stack's"
echo "ok   found out why it's unhealthy"

files=$(call list_files "$one")
edit=$(jq -c --arg s $P '{stack: $s, message: "fix the ready file",
  files: {"compose.yaml": (.[] | select(.path == "compose.yaml") | .content | sub("echo looking for /tmp/redy"; "touch /tmp/ready"))},
  base: {"compose.yaml": (.[] | select(.path == "compose.yaml") | .revision)}}' <<< "$files")
call edit_files "$edit" | jq -e .commit >/dev/null || fail "edit_files: $(cat "$T/reply")"
call edit_files "$edit" >/dev/null && fail "an edit of an old revision was saved"
[ "$(git log -1 --format='%an %s')" = "agent fix the ready file" ] || fail "the commit: $(git log -1 --format='%an %s')"
apply > "$T/job" || fail "apply: $(cat "$T/job")"
jq -e '.state == "succeeded"' "$T/job" >/dev/null || fail "apply: $(cat "$T/job")"
call list_containers "$one" | jq -e '.[0].health == "healthy"' >/dev/null || fail "not healthy after the fix"
call list_stacks '{}' | jq -e '.[0].state == "running"' >/dev/null || fail "state after the fix"
echo "ok   fixed, applied and healthy, over MCP alone"
