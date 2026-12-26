# AI agents (MCP)

`nepfleet serve --mcp` lets an AI agent such as Claude Code work with a fleet over the [Model Context Protocol](https://modelcontextprotocol.io): see what runs, find out why something fails, change a stack's files, review the plan, apply it and check the result.

Each tool is a request to the [HTTP API](api.md) with the agent's own API token. An agent can do what its token allows, and nothing else.

> **An `edit` token is root on the host.** It can deploy any container, and Docker access is root access. Let an agent work on its own on a machine you can lose, not next to your real data. See [security](security.md#ai-agents).

## Turning it on

As a container, add to `/srv/nepfleet/.env`, then run `docker compose up -d`:

```sh
NEPFLEET_MCP=true
NEPFLEET_ALLOW_EXEC=true   # optional: commands inside the stacks' containers
```

An older `compose.yaml` doesn't pass these on: add both to its `environment:`, as in the [current one](../compose.yaml).

Natively: `nepfleet serve --mcp --allow-exec …`.

## A token for the agent

```sh
nepfleet token create --name claude --scope edit --stack playground,playground-db --expires 30d
```

- **`--stack`** names the stacks it may see and change. They needn't exist yet: it can create them from templates under these names. Without `--stack` it covers the whole fleet.
- **`--scope`** decides which tools it gets:

| Scope | Tools |
|---|---|
| `read` | `server_info`, `list_stacks`, `get_plan`, `render_stack`, `list_containers`, `verify_stack`, `stack_history`, `stack_updates`, `stack_inputs`, `stack_egress`, `list_templates`, `list_events`, `sync_status`, `get_job` |
| `apply` | also `apply_stack`, `rollback_stack`, `service_action`, `run_updates`, `sync_now` |
| `edit` | also `container_logs`, `inspect_container`, `exec_in_container` (with `--allow-exec`), `list_files`, `edit_files`, `create_stack`, `set_inputs`, `list_secrets`, `set_secret`, `delete_secret`, `allow_egress`, `list_backups`, `restore_stack`, `removal_plan`, `remove_stack` |
| `admin` | also `doctor` |

Debugging needs `edit`, as logs often hold what reading secrets would show. An `admin` token can't be limited to stacks. Tokens, people, mirrors, mail and the age key aren't offered as tools.

## Connecting Claude Code

### Through the SSH tunnel you have

If your computer already [connects to the server](remote.md#the-control-daemon) (`nepfleet remote connect vps`), nothing has to be public:

```sh
nepfleet control http 127.0.0.1:7481
claude mcp add --transport http nepfleet http://127.0.0.1:7481/v1/remotes/vps/api/v1/mcp \
  --header "Authorization: Bearer $(nepfleet control token)"
```

The agent then has the tunnel's own token, which is `admin` on the whole fleet, and the control token reaches every machine you have connected. For a limited agent, forward the port yourself and use a token made for it:

```sh
ssh -N -L 7480:127.0.0.1:7480 me@vps &
claude mcp add --transport http nepfleet http://127.0.0.1:7480/api/v1/mcp \
  --header "Authorization: Bearer nft_…"
```

### Through Cloudflare

1. **Tunnel:** `cloudflared` on the server, with a public hostname such as `nepfleet.example.org` that goes to `http://127.0.0.1:7480`.
2. **Access:** put a Cloudflare Access application with a *Service Auth* policy in front of it, and make a service token. Then only requests with that token reach NepFleet at all. Don't leave the hostname open: [NepFleet's API isn't meant to be public yet](security.md#exposing-the-api).
3. **Claude Code** sends both the service token and NepFleet's:

```sh
claude mcp add --transport http nepfleet https://nepfleet.example.org/api/v1/mcp \
  --header "CF-Access-Client-Id: ….access" \
  --header "CF-Access-Client-Secret: …" \
  --header "Authorization: Bearer nft_…"
```

- **Lockouts:** every request then comes from `cloudflared`, so failed tokens lock out that one address. Valid tokens still get through. To count clients separately, set `--trusted-proxies` to `cloudflared`'s address only.
- **100 seconds:** Cloudflare ends requests that take longer. Tools stay below that, except `doctor` on a slow host.

Check with `claude mcp list`, or `/mcp` inside Claude Code.

## How an agent works with it

1. **Look:** `list_stacks` (state and problems), `verify_stack` (what differs from the repository), `list_containers`, `list_events`.
2. **Find the cause:** `container_logs`, `inspect_container` (exit code, OOM kill, health check output), `exec_in_container`.
3. **Fix it in the files:** `list_files`, then `edit_files`. Each edit is a commit in the token's name. The stack must still render, or nothing is saved.
4. **Review and apply:** `get_plan`, then `apply_stack` with the plan's `id`. If anything changed in between, the server refuses. An apply that doesn't become healthy rolls back.
5. **Wait and check:** `get_job` with `wait`, then `verify_stack`: it runs as the repository says only when that is clean.

- **No confirmation by a person:** NepFleet checks the plan's ID, not who read the plan. If you want to be asked, let Claude Code ask before `apply_stack`, `remove_stack`, `restore_stack` and `exec_in_container` (its permission settings).
- **`apply: auto` stacks** apply an edit right away.
- **Undoing:** `rollback_stack`, or `git revert` in the fleet repository.
- **What it did:** the fleet repository's history, and `docker logs` of NepFleet for applies, restarts and exec.
- **Swarm:** `inspect_container` and `exec_in_container` are for Compose stacks only.
- **Stopping it:** `nepfleet token revoke <id>` works at once.

## Debugging neptide

neptide has [its own MCP endpoint](https://github.com/Serraniel/neptide#ai-agents-mcp) for looking for updates and applying them now. As a stack in the fleet, its logs and state are also here (`container_logs`, `inspect_container`).
