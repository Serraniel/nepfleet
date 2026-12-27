# HTTP API

`nepfleet serve` answers the UI, scripts and widgets. It listens on `127.0.0.1:7480` by default, and refuses other addresses without [TLS](#tls).

```sh
nepfleet serve --fleet ~/fleet --state /var/lib/nepfleet --allowed-origins https://ui.example.org
```

Requests carry an [API token](security.md#api-tokens): `Authorization: Bearer nft_…`.

The server describes itself in [OpenAPI 3.1](../internal/api/openapi.yaml) at `GET /api/v1/openapi.yaml`. A test keeps that document's routes and fields the same as the code's.

| Endpoint | Scope | Answer |
|---|---|---|
| `GET /healthz` | none | `204` |
| `GET /api/v1/info` | none | name, version, API version |
| `GET /api/v1/openapi.yaml` | none | the OpenAPI document |
| `GET /api/v1/schemas/{fleet,stack,host,template}.schema.json` | none | the JSON Schemas this release reads those files with, for editors such as the app's |
| `GET /api/v1/stacks` | read | the stacks the token covers, each with `state` (`running`, `unhealthy`, `partial` or `stopped`) when it runs on this host in compose mode, and `problems` when something keeps it from being planned or updated (see below) |
| `GET /api/v1/stacks/{name}` | read | one stack, as the list has it |
| `GET /api/v1/templates` | read | per template source of the fleet: its commit and its catalogue (the `index.json` format); templates that don't validate are listed as `invalid` and not offered; templates that need a newer NepFleet are listed under `needsNewer`, one line each saying which release, and not offered either; `installed` names the templates that stacks on the server's host use, so a form can say what a template needs that isn't there (Caddy for a domain, Uptime Kuma for monitors) |
| `GET /api/v1/stacks/{name}/plan` | read | what `apply` would change (the `nepfleet plan --json` format) and its `id`; secrets are masked; `?updateLock=true` plans taking updates |
| `GET /api/v1/stacks/{name}/verify` | read | whether Docker runs the stack as the repository says, as `nepfleet verify`: `{stack, checkedAt, commit, dirty, clean, findings: [{service, kind, detail}], unchecked}`; the plan compares with the files of the last apply only. `503` while another operation runs |
| `GET /api/v1/stacks/{name}/updates` | read | what the registries have for the stack's images, as `nepfleet updates --json`: newer tags in and beyond each track, and tags rebuilt since `lock.yaml` pinned them; it asks the registries, so it takes a while |
| `GET /api/v1/stacks/{name}/containers` | read | the stack's containers on this host (Compose) or tasks (Swarm): `[{service, name, state, health, status, image, restarts, node, error}]`; `restarts` counts Docker's automatic restarts |
| `POST /api/v1/stacks/{name}/services/{service}/restart\|stop\|start` | apply | restarts, stops or starts one service; not while an apply or restore of the stack runs (`503`). Swarm services restart only (a forced update, task by task); stop and start answer `422` |
| `GET /api/v1/stacks/{name}/containers/{container}/logs?lines=200` | edit | the last lines (1 to 2000) of one of the stack's containers, stdout and stderr with timestamps, as text; on Swarm its service's. With `&follow=1` it then keeps sending the output as it comes, for up to 30 minutes (the app starts again after), at most 16 at once. The edit scope, as logs often hold what reading secrets would show |
| `GET /api/v1/stacks/{name}/containers/{container}/inspect` | edit | why a container is as it is: exit code, OOM kill, start error, the last health check runs with their output, command, names (never values) of its environment variables, mounts, networks, ports, and current CPU and memory. Compose stacks only (`422` on Swarm) |
| `POST /api/v1/stacks/{name}/containers/{container}/exec` | edit | runs a command in a running container: `{"command": ["sh", "-c", "…"], "timeout": 30}` (1 to 90 seconds) → `{exitCode, output, timedOut}`. Only with `serve --allow-exec` (`403` otherwise); at most 8 at once. After a timeout the command may still run in the container, as Docker can't end it. People need a recent verification. Compose stacks only |
| `POST /api/v1/mcp` | read | the [Model Context Protocol](mcp.md) for AI agents, only with `serve --mcp` (`404` otherwise). API tokens only, no sessions; each tool needs the scope of the endpoint it calls |
| `POST /api/v1/stacks/{name}/apply` | apply | starts applying the reviewed plan: `{"plan": "<id>", "confirmDestructive": false, "updateLock": false}` → `202` with a job |
| `POST /api/v1/stacks/{name}/rollback` | apply | starts rolling back to a commit from the stack's history: `{"commit": "<full ID>", "confirmDestructive": false}` → `202` with a job |
| `GET /api/v1/stacks/{name}/backups`, `POST /api/v1/stacks/{name}/restore` | edit | the volume-backup archives of the stack's host (`{folder, archives, volumes}`), and restoring from one as `nepfleet restore` does, as a job: `{"archive", "volumes", "confirm": "<stack name>"}` → `202`. The archive is read through a helper container, so the server needn't mount the folder. Safety copies are kept. People need a recent verification |
| `GET /api/v1/stacks/{name}/removal`, `DELETE /api/v1/stacks/{name}` | edit | what removing the stack does (its `id`, steps, volumes, DNS records, monitors, tokens, and what refuses it), and the removal as a job: `{"plan": "<id>", "skipBackup": false, "deleteData": false, "confirm": "<stack name>", "force": false}` → `202`; see [Removing](#removing). People need a recent verification; deleting the data needs an admin token |
| `POST /api/v1/updates/run` | apply | runs `nepfleet updates apply` now, as a job: `{"now": false}` (true ignores `spec.updates.window`) → `202` with a job of kind `updates` and no stack. Needs a token not limited to stacks; such jobs are only readable by those, too |
| `GET /api/v1/events?after=0&limit=100` | read | notification events newer than an ID, oldest first (at most 500); a token limited to stacks sees only those, and no host-wide events |
| `GET /metrics` | metrics | Prometheus metrics: the server, its number of stacks, and when each stack last had each event, such as `apply.rolled_back`. Give Prometheus a token of scope `metrics`, which reads nothing else (`nepfleet token create --name prometheus --scope metrics`), with `authorization.credentials_file`. A read token works too, and sees only its stacks |
| `GET /api/v1/events/stream?after=0` | read | the same events live, as server-sent events; reconnect with the last ID (`Last-Event-ID`), as a stream ends after 10 minutes so the token is checked again |
| `POST /api/v1/alerts` | notify | an alert from another tool, such as Dozzle, to the fleet's notification channels: `{"source", "rule", "container", "host", "detail"}`, or shoutrrr's generic webhook `{"title", "message"}` → `202`; see [notifications](notifications.md#alerts-from-other-tools) |
| `GET /api/v1/stacks/{name}/files` | edit | the stack's editable files (`stack.yaml`, a plain stack's `compose.yaml`, `files/**`) with each one's git blob hash as `revision`; never encrypted values or `lock.yaml` |
| `POST /api/v1/stacks` | edit | creates a stack from a template, as `nepfleet new`: `{"template", "name", "source", "target", "access", "port", "values", "signOn"}`. `signOn` is `{"mode": "integrated\|custom\|none", "issuer", "clientID", "clientSecret"}` for [sign-on](sign-on.md); leave it out for the default. Custom needs the client secret, stored encrypted as `NEPFLEET_OIDC_CLIENT_SECRET`. The values are checked against the template's inputs (secret ones are stored encrypted), the stack must render (`422` otherwise, nothing written), and it is committed as the person or token, not applied. A token limited to stacks creates only those; people need a sign-in or passkey verification within 5 minutes |
| `GET /api/v1/import/compose`, `POST /api/v1/import/compose` | edit | the Compose projects of the server's Docker, and importing one as `nepfleet import compose <project>`: `{"project", "encryptAll"}` → `201 {stack, commit, log}`, adopted (its first plan is empty) and committed. Needs a token not limited to stacks; people need a recent verification |
| `GET /api/v1/features` | read | the opt-in system stacks, as `nepfleet enable` lists them: `[{name, template, what, stacks}]`, with the stacks (`name@target`) already providing each. Enabling one is `POST /api/v1/stacks` with its template |
| `GET /api/v1/stacks/{name}/inputs` | read | the inputs of the stack's template: `{"inputs": [{name, type, title, description, required, default, options, pattern, secret, set, value, missing}]}`. `value` only for inputs that aren't secret; `missing` when a required input without a default has no value, as after a newer template version asks for one (the plan then says it's required) |
| `PUT /api/v1/stacks/{name}/inputs` | edit | sets several inputs in one commit, as the person or token: `{"values": {"NAME": "value"}}`. Each is checked against its input (`422` naming the inputs, never the values); secret ones are stored encrypted in values.secret.yaml, the others in stack.yaml; an empty value leaves an input as it is. It waits up to 2 minutes for a running apply, then `409`. An `apply: auto` stack applies right after. People need a recent verification, as for editing |
| `GET /api/v1/stacks/{name}/secrets` | edit | the keys of the stack's encrypted values (`values.secret.yaml`), never the values: `{"keys": [...]}` |
| `PUT /api/v1/stacks/{name}/secrets/{key}` | edit | stores one secret, as `nepfleet secret set`: `{"value": "…"}` (at most 64 KiB) → `{"commit"}`. Write-only: the value is encrypted with SOPS, committed as the person or token, and never returned or logged. It waits up to 2 minutes for a running apply; an `apply: auto` stack applies right after. People need a recent verification, as for editing |
| `DELETE /api/v1/stacks/{name}/secrets/{key}` | edit | removes one, in a commit; `404` if there is no such key |
| `GET`, `PUT`, `DELETE /api/v1/secrets[/{key}]` | admin | the same for the fleet-wide `fleet.secret.yaml` (`secret set --global`), which every stack may reference. `MIRROR_*` keys are refused (`403`): they change only through the mirror endpoints |
| `GET /api/v1/notifications/channels` | read | the notification channels of `fleet.yaml`, by name only, with each one's last send attempt: `{"channels": [...], "deliveries": {name: {at, ok, error, delivered}}}`. `delivered` is the last attempt that went out; `error` has no URLs. A channel not sent to yet has no entry |
| `POST /api/v1/notifications/channels/{name}/test` | admin | sends the channel a test message, as `nepfleet notify test`: `204`, or `502` with the reason (URLs removed, as they hold tokens) |
| `PUT /api/v1/notifications/channels/{name}` | admin | adds or replaces a channel: `{"url": "<shoutrrr URL>", "minSeverity": "warning"}`. The URL is stored encrypted (fleet secret `NOTIFY_<NAME>`); a route of events at `minSeverity` and above is added if none sends to the channel; both are committed → `{"commit"}` |
| `DELETE /api/v1/notifications/channels/{name}` | admin | removes the channel, its mentions in routes (routes left empty go) and the secret the app stored for it, committed → `{"commit"}` |
| `GET /api/v1/mail` | admin | the fleet's [mail settings](mail.md), never the password: `{"configured", "host", "port", "user", "from", "tls", "passwordSet"}` |
| `PUT /api/v1/mail` | admin | sets them: `{"host", "port", "user", "from", "tls": "starttls\|tls\|none", "password"}`. A missing `password` keeps the stored one, `""` removes it; without a `user` the stored one goes too. The password is stored encrypted (fleet secret `MAIL_PASSWORD`); both files are committed → `{"commit"}`. A session needs a recent passkey check (`403 {"verify": true}`) |
| `DELETE /api/v1/mail` | admin | removes the settings and the password the app stored, committed → `{"commit"}` |
| `GET /api/v1/signon` | read | the fleet's [sign-on](sign-on.md) provider and how stacks sign in: `{"provider", "kinds", "candidates", "stacks": [{name, mode, explicit}]}`. `kinds` are the templates NepFleet can register clients in (`pocket-id`), `candidates` the stacks running one, `stacks` those whose template supports sign-on or that set a mode (`explicit`) |
| `PUT /api/v1/signon` | admin | names the provider: `{"provider": "<stack>"}`, a stack running one of `kinds` (`422` otherwise) → `{"commit"}`. A session needs a recent passkey check |
| `DELETE /api/v1/signon` | admin | removes the provider, committed → `{"commit"}`; `404` without one. Stacks that default to integrated fall back to none |
| `GET /api/v1/stacks/{name}/signon` | read | how the stack signs in: `{"supported", "mode", "set", "issuer", "clientID", "provider", "secretSet"}`. `mode` is the one in effect, `set` the one stack.yaml sets (`""` for the default); `secretSet` (whether `NEPFLEET_OIDC_CLIENT_SECRET` is stored) only for edit scope |
| `PUT /api/v1/stacks/{name}/signon` | edit | sets stack.yaml's `spec.signOn`: `{"mode": "integrated\|custom\|none\|", "issuer", "clientID"}`; `""` removes it, so the default applies. `422` when the template doesn't support sign-on, integrated has no provider, or custom lacks issuer or client ID. For custom, store the secret first with `PUT /api/v1/stacks/{name}/secrets/NEPFLEET_OIDC_CLIENT_SECRET`. Committed, not applied → `{"commit"}`; people need a recent verification |
| `POST /api/v1/mail/test` | admin | sends a test mail with the saved settings: `{"to": "<address>"}` → `204`, `400` when the settings can't send (no sender address), `404` without settings, or `502` with the server's reason (never the password). At most 5 in 10 minutes (`429`); a `400` or `404` doesn't count |
| `GET /api/v1/tokens`, `POST /api/v1/tokens`, `DELETE /api/v1/tokens/{id}` | admin | API tokens, as `nepfleet token list|create|revoke`. The list never holds secrets or hashes. Create takes `{"name", "scope", "stacks", "days"}` (1 to 3650) and answers `201 {token, secret}`: the secret is shown only then. People need a recent verification to create or revoke |
| `GET /api/v1/stacks/{name}/sbom`, `GET /api/v1/sbom` | read | the software bill of materials of a stack, or of the fleet's stacks the token sees, as `nepfleet sbom`: CycloneDX JSON, as a download. `?contents=true` also lists what's inside the images (slower) |
| `GET /api/v1/doctor` | admin | how the server's host stands, as `nepfleet doctor` and `doctor --security`: `{host, stacks, checks: [{name, status: ok|warn|fail, detail, fix, action}], security: [{check, level, message}], securityError}` |
| `GET /api/v1/users`, `DELETE /api/v1/users/{user}`, `DELETE /api/v1/users/{user}/passkeys/{id}` | admin | people and their passkeys, as `nepfleet user list|remove|passkeys|remove-passkey`: `[{name, created, external, codes, role, stacks, passkeys: [{id, name, synced, uses, locked}]}]`. Removing a person ends their sessions; you can't remove yourself here, nor the last admin, nor someone's last way to sign in. People need a recent verification |
| `PUT /api/v1/users/{user}/role` | admin | what a person may do, as `nepfleet user role`: `{"role": "read|apply|edit|admin", "stacks": [...]}` (no stacks for admin) → `204`; `409` for the last admin. People need a recent verification |
| `POST /api/v1/key/backup` | admin, a person | the fleet's age key encrypted with age to your public keys, as `nepfleet key backup --recipient`: `{"recipients": ["age1…" or "ssh-ed25519 …"]}` → the armored file. No passphrase travels. Only a signed-in person who confirmed with a passkey within 5 minutes, never an API token; the notification channels hear of each backup |
| `GET /api/v1/mirror`, `POST /api/v1/mirror` | admin | each of `spec.mirrors` with its last push (`[{id, url, ok, error, auth, publicKey}]`); POST pushes first, as `nepfleet mirror`. `auth` is `deploy-key`, `token` or `host` (the host's own SSH keys or credential helper); `publicKey` is the deploy key to add to the forge. Passwords and tokens in URLs and errors are removed |
| `POST /api/v1/mirror/remotes` | admin | adds a mirror: `{"url", "token", "user"}` → `201 {mirror, commit}`. The URL is `ssh://…`, `user@host:path`, `https://…` or a local path, never with a password or token in it (`422`). For SSH the server makes an ed25519 deploy key, stores the private half encrypted (fleet secret `MIRROR_<ID>_SSH_KEY`) and returns only the public half. For https, a `token` (with `user`, default `git`) is stored the same way (`MIRROR_<ID>_HTTP_AUTH`) and sent as HTTP basic auth through git's environment, not the URL; without one, the host's credential helper signs in. fleet.yaml and fleet.secret.yaml are committed together. It doesn't push: add the key to the forge, then `POST /api/v1/mirror`. People need a recent verification |
| `DELETE /api/v1/mirror/remotes/{id}` | admin | removes the mirror and the key or token the app stored for it, in one commit → `{"commit"}`. The mirror's repository and the key on the forge stay: revoke the deploy key there too, since older commits of the fleet repository still hold it, encrypted. People need a recent verification |
| `PUT /api/v1/stacks/{name}/files` | edit | changes files in one commit: `{"files": {path: content}, "base": {path: revision}, "message"}`. A changed file needs the revision it was read at (`409` otherwise). The stack must still load and render (`422` otherwise, nothing saved). It doesn't apply. At most 100 files per edit. A token limited to stacks can't add references (`from:`) to other stacks. People also need a sign-in or passkey verification within 5 minutes (`403 {"verify": true}`) |
| `GET /api/v1/stacks/{name}/egress` | read | what the stack's egress sidecars on this host recorded (mode `log`) or refused (mode `enforce`), less what's allowed, as `nepfleet egress suggest`: `{mode, sidecars, hosts, addresses, lookedUp}` |
| `POST /api/v1/stacks/{name}/egress/allow` | edit | adds host names, addresses or CIDR ranges to the stack's `spec.egress.allow`, as pasting `nepfleet egress suggest`: `{"add": [...]}` → `{commit, added}`. Keeps stack.yaml's comments, checks the stack still loads (`422`), commits as the person or token, doesn't apply. People need a recent verification |
| `GET /api/v1/stacks/{name}/render` | read | the files the stack renders to, secrets masked, as `nepfleet render`: `[{path, content}]`; `422` with the reason when it doesn't render |
| `GET /api/v1/stacks/{name}/match?source=official` | read | which templates run a plain stack's images, as `nepfleet template match`: `{template, matches: [{source, name, title, version, same: [{image, stack, template}], onlyStack, onlyTemplate}]}`, best first |
| `GET /api/v1/sync` | read | where the fleet repository stands against its origin: last sync, commit, error, and the stacks the last pull applied, failed or left pending. `remote` says whether the repository has a git remote at all, with sync on or off (`false`: it lives on this server only); `remoteUrl` is that remote without user name, password or token |
| `POST /api/v1/sync` | apply, or a signed webhook | pulls now, in the background (`202`); see [Git sync](#git-sync) |
| `GET /api/v1/maintenance` | read | the maintenance windows of each Uptime Kuma in `fleet.yaml` (title, status, next slot), or the error reading them; fleet-wide, so a token limited to stacks gets `403` |
| `GET /api/v1/jobs/{id}` | read | a job's state (`running`, `succeeded`, `failed`), error and log; while an apply runs, `progress`: `{step, steps, text}` (the phase it is in) |
| `GET /api/v1/stacks/{name}/history?n=20` | read | the last `n` commits (at most 200) that touched the stack, newest first; `applied` marks the revision running now |

- **Stacks a token doesn't cover:** a token limited to stacks gets `404` for the others, the same as for a stack that doesn't exist.
- **Fresh reads:** every request reads the fleet repository again, so edits and pulls show up without a restart.
- **One operation at a time:** plans fetch template sources and render, so they run one after another.
- **Errors:** a stack that can't be read gets `500` with a generic message. The details (paths, git output) only go to the server's log. A stack its owner has to fix (a required input without a value, a template it can't use) gets `422` with the reason; see [stack problems](#stack-problems). So does a fleet repository that doesn't validate, such as a stack.yaml with a mistake, when listing stacks.

## Stack problems

A stack's `problems` say what a person has to fix: `[{kind, message, inputs}]`.

- **`missing-input`:** required inputs of its template have no value, often after a newer template version asks for one. `inputs` names them: `[{name, title}]`. Set them with `PUT /api/v1/stacks/{name}/inputs`.
- **`template`:** the template can't be used, for example it doesn't validate or it needs a newer NepFleet.
- **`plan`:** any other reason the stack can't be planned. Values that don't fit their inputs are named; for internal errors (reading files, decrypting) the message says to look at the server's log.
- **`update-blocked`:** a template update or a plan waits for a decision, such as a new major version with a migration, or destructive changes on an `apply: auto` stack.

When a plan, an apply, the rendered files, the updates or a stack's SBOM fail for such a reason, the answer is `422` with `{"error": "sure: ADMIN_EMAIL is required", "problems": [...]}`, not the generic `500`. Messages never hold secret values or paths outside the fleet repository.

Listing stacks plans nothing. The problems come from the plans the server makes anyway: the reconcile round (`apply: auto` stacks are planned; for the others, the template and its inputs are checked) and plans through the API. Once a stack's files change, its problems are dropped until the next plan looks again. A restart forgets them until the first round, a minute after start.

## Signing in

People sign in with passkeys. Turn them on with `serve --passkey-domain fleet.example.org`; `--passkey-origins` lists the web UI's exact origins, by default `https://<domain>`. To try it locally, use `--passkey-domain localhost --passkey-origins http://localhost:PORT`, with the UI's port. Over plain `http://localhost`, the session cookie is `Secure`, which Chrome and Firefox accept there; Safari is untested and may drop it, so try locally in another browser. Over HTTPS, as in any real setup, all browsers behave the same.

1. **First user:** with no users yet, the server prints a one-time setup token to its log. `POST /api/v1/auth/setup/begin` takes it with a name, and `…/setup/finish?ceremony=ID` registers the passkey and signs in.
2. **Signing in:** `POST /api/v1/auth/login/begin`, then `…/login/finish?ceremony=ID`. It asks for no name, so it doesn't reveal who has an account.
3. **More devices:** `POST /api/v1/auth/passkeys/begin` and `…/finish`, signed in. Register a second one: a lost passkey is otherwise only recovered on the server.
   - **Proving it's still you:** adding a passkey needs a sign-in or a verification within the last 5 minutes, so a stolen session alone can't become lasting access. Otherwise `…/passkeys/begin` answers `403` with `{"verify": true}`: verify with `POST /api/v1/auth/verify/begin` and `…/verify/finish`, using a passkey you already have, then ask again.
4. **`GET /api/v1/auth/status`** says whether setup is needed and who is signed in. **`POST /api/v1/auth/logout`** signs out.
5. **Codes as a fallback,** for when no passkey is at hand (TOTP, optional per user):
   - **Turning on:** signed in, `POST /api/v1/auth/totp/begin` returns a secret and an `otpauth://` URL for an authenticator app. `…/totp/finish?ceremony=ID` with `{"code"}` proves it works and turns it on.
   - **Signing in:** `POST /api/v1/auth/totp/login` with `{"name", "code"}`.
   - **Turning off:** `POST /api/v1/auth/totp/remove`, signed in.

- **Sessions:** a cookie that's `HttpOnly`, `Secure` and `SameSite=Strict`, lasting 12 hours. They're kept in memory as hashes, so a restart signs everyone out.
- **Same site:** the UI and the API must be on the same site (`ui.example.org` and `api.example.org` are), or the browser won't send the cookie. Changes also need an allowed `Origin`.
- **Roles:** a person has a role, named like token scopes: `read` (looks), `apply` (also applies and rolls back), `edit` (also changes stacks) or `admin` (also people, tokens and settings). Read, apply and edit can be limited to stacks, which then are all that person sees. The first person is admin. Someone new through an identity provider starts as read. People from before roles existed stay admin. Change a role in the app (Access, as an admin) or on the server: `nepfleet user role NAME edit --stack web,db`. It counts from that person's next request. The last admin can't be given less or removed.
- **A person is named as the author of commits.** Tokens stay for programs. A request with a bearer token ignores any cookie.
- **Removing a user** ends their sessions at once.
- **Lost a passkey:** on the server, `nepfleet user passkeys NAME` lists a person's passkeys by the start of their ID, and `nepfleet user remove-passkey NAME ID` removes one. The last way someone signs in can't be removed; `nepfleet user remove NAME` removes the person, and with no users left, a restart prints a new setup token.
- **A copied passkey:** if a passkey's signature count ever goes backwards, a copy of it may be in use. It's locked for good: sign-ins with it are refused, even once a count is ahead again, and an alert goes to the fleet's notification channels. Remove it with `remove-passkey`, then add a new one. Synced passkeys (iCloud, Google, password managers) always count zero, so this only applies to security keys.
- **Lockout:** failed sign-ins count towards the same lockout as tokens. As with tokens, a real passkey gets through from a locked-out address; guessing the setup token doesn't.
- **PIN or biometric:** passkeys must verify the user, as they are the only factor. A security key without a PIN is refused.
- **Codes are weaker than passkeys:** they can be phished, a code alone signs in as that person, and the secret is stored in `users.json` (owner-only). Passkeys alone are safer, so only turn codes on if you need them.
- **Guessing codes:** each works once. Failures count towards the address's lockout, and 5 for one user block that user's codes for 15 minutes from anywhere. Anyone can trigger that block, but it never affects passkeys.

## Signing in through an identity provider

Pocket ID, Authelia, Authentik and other OpenID Connect providers can sign people in, with or without passkeys:

```sh
NEPFLEET_OIDC_CLIENT_SECRET=… nepfleet serve \
  --oidc-issuer https://id.example.org \
  --oidc-client-id nepfleet \
  --oidc-redirect-url https://api.example.org/api/v1/auth/oidc/callback \
  --oidc-allow ada@example.org,group:fleet-admins \
  --allowed-origins https://ui.example.org
```

- **At the provider:** register a confidential client with that redirect URL.
- **`--oidc-allow` is required,** as a provider often has more accounts than should run your fleet. It takes email addresses the provider has verified, `sub:<subject>`, and `group:<name>` from the `groups` claim. Prefer `sub:` or a group when the provider lets people change their email. Anyone on the list may sign in; what they may do then is their role (read at first, see Roles above).
- **Signing in:** send the browser to `GET /api/v1/auth/oidc/login?return=<URL>`, with a URL in an allowed origin. It uses the authorization code flow with PKCE, and comes back with the same session cookie as passkeys.
- **Roles from the provider:** `--oidc-roles group:ops=apply,group:admins=admin` gives people a role at every sign-in, with the same forms as `--oidc-allow` (`group:`, `sub:`, a verified email). The highest role that fits wins, on every stack; leaving a group at the provider counts from that person's next sign-in. People no mapping fits keep the role they have (read at first, or what `nepfleet user role` set). The last admin stays admin even if a mapping says less.
- **Who someone is:** the provider's subject, never a name or email. A name that's taken gets a number.
- **Their only way in:** people who sign in this way can't add a passkey or codes, so the provider and the list keep deciding.
- **Removing someone:** take them off the list, then `nepfleet user remove NAME`, which ends their sessions. Off the list alone stops new sign-ins, but a session lasts up to 12 hours.
- **A first user through OIDC closes passkey setup,** as the setup token is only for an empty server.
- **Claims:** email and groups are read from the ID token, or from the provider's UserInfo endpoint if it leaves them out.
- **Same site:** like passkeys, this needs the UI and the API on the same site, or the browser won't send the session cookie.
- **A restart** ends sign-ins underway, which then have to start again.

## TLS

Tokens must not cross a network in the clear, so a plain-HTTP address beyond loopback is refused. Choose one:

| Flags | For |
|---|---|
| `--tls-cert FILE --tls-key FILE` | Your own certificate, e.g. from your ACME client. Renewed files are picked up within a minute, without a restart. If a renewed pair can't be read, the last good one stays. |
| `--tls-domain api.example.org` | A certificate from Let's Encrypt, kept in `<state>/api/acme`. It uses the TLS-ALPN challenge, so the domain must reach this server on port 443 (`--listen :443`). Using it accepts Let's Encrypt's terms. |
| `--behind-proxy` | A reverse proxy in front terminates TLS, such as the bundled Caddy. The Docker image uses this by default. Add `--trusted-proxies` so the lockout counts clients, not the proxy. |

With TLS on, the server allows TLS 1.2 and newer and sends HSTS.

## Applying

1. **Get the plan** and show it to the person: `GET …/plan`.
2. **Send back its `id`:** `POST …/apply` with `{"plan": "<id>"}`.
   - The server plans again and applies only if nothing changed. Otherwise it answers `409`, and you show the new plan.
   - A plan with destructive changes also needs `"confirmDestructive": true`.
   - **Taking updates:** `GET …/plan?updateLock=true` plans as `apply --update-lock` would, with newer image digests and the template source's current commit. Apply it with `"updateLock": true`. The check is the same, so if a registry moved again in between, you get `409` and a new plan.
3. **Poll the job:** `GET /api/v1/jobs/{id}` (the `Location` header) until it is no longer `running`. The log is what `nepfleet apply` prints.

- **One operation at a time:** a second apply while one runs gets `409`, and a plan gets `503` with `Retry-After`.
- **Plan IDs:** they change when the server restarts, so plan again after a restart.
- **Reviewed means applied:** the job checks the ID again on the plan it applies. If the repository changed after the `202`, the job fails with "the plan changed" and nothing is applied.
- **One apply per stack on a host:** the CLI and the API share a lock in `<state>/locks`, so a second apply of a stack is refused.
- **Stopping the server:** it waits for a running apply, and a second signal aborts it. Give it enough time, or the service manager kills it first and the stack stays half updated: `stop_grace_period: 10m` with Compose (the shipped `compose.yaml` sets it), `TimeoutStopSec=10min` with systemd.
- **Jobs:** the last 50 are kept in memory.
- **Server log:** every apply records the token's name and ID there.

## Rolling back

`POST …/rollback` takes a full commit ID from `GET …/history`; other commits get `409`. The job restores the stack's directory, plans it, commits, and applies.

- **Nothing half done:** if the plan has destructive changes you didn't confirm, or anything else fails before the commit, the directory goes back as it was. The stack's directory must have no uncommitted changes.
- **After the commit:** if the apply itself fails, the commit stays, and the job says so. Roll back again, or fix it forward.

## Removing

1. **Get the plan:** `GET …/removal`. Show its `steps`, the `volumes`, `workData` (what bind mounts hold in `workDir`), `dns` and `dnsManual`, its `warnings`, and its `refused` and `blocked` reasons.
2. **Send back its `id`:** `DELETE /api/v1/stacks/{name}` with `{"plan": "<id>"}`.
   - The backup is on unless `"skipBackup": true`. It holds the volumes, not `workData`.
   - `"deleteData": true` deletes the volumes and `workData`. It needs `"confirm"` set to the stack's name (otherwise `409`), and, for a token, the admin scope (otherwise `403`).
   - `"force": true` removes a system stack that `blocked` says others need. `refused` reasons have no override.
   - A plan that changed, a refused removal, or another operation running gets `409`, with the reason as the body.
3. **Poll the job** as for an apply. Its `result` is the report: `commit`, `backup` (the archive's path), and `removed`, `kept` and `warnings`, one line each. The report is there also when the job fails partway.

What the removal does is in [Removing a stack](removing.md).

## Commits

Changes over the API are commits in the fleet repository, authored by the token's name (`ci <ci@tokens.nepfleet.invalid>`). This covers rollbacks, and what an apply writes: `lock.yaml` and generated secrets. git's own identity stays the committer, and signing follows git's config, so a server set up to sign needs its key available, or the commit fails. A failed commit after an apply only warns in the job's log; the files are there to commit by hand.

## Applying by itself

Stacks are `apply: auto` unless they opt into `apply: manual`. Besides what git sync pulls, `nepfleet serve` applies them whenever their plan has changes: a minute after it starts (a NepFleet update restarts it), right after an edit over the API, and every 15 minutes (`--reconcile 15m`; `0` turns it off). That brings in what no commit carries, such as built-in values a newer NepFleet adds, without anyone applying stacks by hand.

- **After a NepFleet update:** a stack that the new version renders differently shows changes in its plan without a commit. Auto stacks apply them in the first round after the server starts; manual stacks wait for you. A new built-in changes only the stacks whose files use it.
- **Health-gated as any apply:** a stack that doesn't become healthy is rolled back, and `apply.failed` or `apply.rolled_back` says so.
- **What waits for a person:** destructive changes, data migrations, and plans that can't be made. An `apply.pending` notification says why, once per plan.
- **No retry loop:** a plan that failed or waits isn't tried again until it changes.
- **Repairs what Docker lost:** each round also compares what runs with the repository. Containers that are gone, and running ones whose environment, labels, networks, volumes or ports differ, are made again once the difference has lasted a minute. `nepfleet apply` does the same at once. What can be meant is only reported by `nepfleet verify`: stopped containers, images neptide updated, containers the repository doesn't know, and on Swarm everything but a missing service.
- **Never the first apply:** a stack that was never applied waits for someone to apply it. One that already runs as the repository says, but whose record in the state directory is lost, is recorded again without a restart; if it differs, it waits for you.
- **Stacks created before auto was the default:** NepFleet used to write `apply: manual` into every stack it created. When the server starts, a stack whose `apply` line no commit has changed since the one that created it takes the default, in a commit by `nepfleet` (`chore(<stack>): apply changes by itself, as new stacks do`). A `manual` someone set stays, and a fleet that syncs from origin is left alone.
- **Image updates:** stacks take rebuilt images by themselves too (`updates: auto`, the default), every 6 hours; see [automatic updates](spec/fleet-repo.md#automatic-updates).
- **Newer templates:** when a stack's template source has a newer version of its template in the same major version, an `auto` stack moves to it by itself. The new `spec.template.version` is committed as `nepfleet` (`chore(<stack>): template <name> 0.2.0 → 0.3.1`), and it's applied with the template's image updates, as a new template version may need an image rebuilt under the same tag. A new major version, a `manual` stack, or a fleet that syncs from origin (the change belongs there, or sync would stop as diverged) gets an `update.available` notification once instead.
- **Changed templates of the same version:** a template's files can change without a new version, as when Dependabot updates an image within its track. An `auto` stack from a git source takes such a change by itself too, through the same plan as `apply --update-lock`, which moves the template pin in `lock.yaml` to the source's current commit. Commits that leave the template's own directory unchanged don't count. A `manual` stack or a fleet that syncs from origin isn't told separately; `nepfleet updates` lists the images it would get. A plan with destructive changes or a migration still waits for a person.
- **Templates that need a newer NepFleet:** a template version that asks for a newer release (`spec.requires.nepfleet`) is skipped: stacks stay on the version they have, and their image updates continue (for git sources, which pin a commit). Only the newest template is checked; NepFleet doesn't look for an older one it could run. One `update.available` notification per template version says so, whichever stacks use it, and the stacks' problems show the same line. It isn't an error of each stack, nor repeated by each check. See [NepFleet version](spec/template.md#nepfleet-version).

## Git sync

`nepfleet serve --sync 5m` keeps the server's fleet repository at its origin: it fetches every 5 minutes and fast-forwards, never merging or forcing. Then:

- **Stacks the new commits changed** with `apply: auto` are applied, health-gated and rolled back on failure, as `nepfleet apply` does. A change to `fleet.yaml` counts for every stack.
- **Destructive plans and `apply: manual` stacks** wait for a person: they are listed as pending (`GET /api/v1/sync`), and a `sync.pending` notification says so.
- **It stops** when the server's repository has uncommitted changes or commits origin doesn't have, with a `sync.failed` notification, until someone resolves it.
- **The remote** is the branch's upstream remote, else `origin`. A fleet repository without a remote (one created on the server) has nothing to sync from: changes made there apply directly. `GET /api/v1/sync` says which case a server is in (`remote`).

**Signed commits only:** with this in `fleet.yaml`, sync brings in only commits signed by one of the listed keys: SSH keys as git's allowed-signers lines, OpenPGP (GPG) keys as `gpg --armor --export <key>` prints them:

```yaml
spec:
  sync:
    requireSigned: true
    allowedSigners:
      - "me@example.org ssh-ed25519 AAAAC3Nza…"
    allowedGPGKeys:
      - |
        -----BEGIN PGP PUBLIC KEY BLOCK-----

        mDMEZ…
        -----END PGP PUBLIC KEY BLOCK-----
```

- **Which list counts:** the one the server has before the pull. A pushed commit can't turn the check off or add its own key unless an allowed key signed it.
- **A commit that fails the check** (unsigned, signed by another key, or with an X.509 signature) stops sync with `sync.failed`, and nothing is fast-forwarded.
- **Only these keys:** an SSH signature is checked against `allowedSigners`, an OpenPGP one against a keyring made for the check that holds only `allowedGPGKeys`, never the machine's own keys. Every key in a pasted block counts, so export only the keys you mean. Expiry and revocation follow the key as pasted: paste it again after extending or revoking it. A commit with more than one signature counts as unsigned.
- **Signing with SSH:** `git config gpg.format ssh` and `git config user.signingkey ~/.ssh/id_ed25519.pub`, then `git commit -S` (or `commit.gpgsign true`). With GPG, `git commit -S` signs with your GPG key as usual.

**Webhooks** make it immediate: set `NEPFLEET_SYNC_SECRET` for `serve`, and add a push webhook in Forgejo, Gitea or GitHub to `https://<server>/api/v1/sync`, with that secret and the JSON content type. NepFleet checks the HMAC-SHA256 signature of each delivery (`X-Forgejo-Signature`, `X-Gitea-Signature` or `X-Hub-Signature-256`); failed checks count towards the lockout. With the secret and no `--sync`, only webhooks trigger a sync.
