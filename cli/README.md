# OrchestrAI CLI (`orchestrai`, alias `ork`)

One static binary that connects a repository to its OrchestrAI team space:
it writes the team's rules, skills, slash commands, subagents and MCP servers
into every AI tool's config (Claude Code, Cursor, VS Code / Copilot, Codex),
keeps them in sync, installs and publishes library items, runs automations,
asks the team agent and opens live rooms.

## Install

```bash
npm install -g @orchestrai/cli     # installs both `orchestrai` and `ork`
npx @orchestrai/cli add acme/pr-review
```

The npm package downloads the binary for your platform from the GitHub
release `ork-v<version>` and verifies its sha256 against
`orchestrai_<version>_checksums.txt` before installing it. Without npm, download
`orchestrai_<version>_<os>_<arch>` from the release, check it with
`sha256sum -c`, put it on your `PATH`, and optionally `ln -s orchestrai ork`.

Wrapper environment variables: `ORCHESTRAI_CLI_DOWNLOAD_BASE` (mirror URL),
`ORCHESTRAI_CLI_BINARY_PATH` (use an existing binary),
`ORCHESTRAI_CLI_SKIP_DOWNLOAD` (skip the postinstall download).

## Quick start

```bash
orchestrai login          # opens the browser; approve the code shown
orchestrai init           # pick the team space; writes .orchestrai/config.json
orchestrai sync           # writes AGENTS.md, CLAUDE.md, MCP configs, …
git add .orchestrai AGENTS.md CLAUDE.md .mcp.json .cursor .vscode .codex .github .claude
```

`add` and `init` take you through the missing steps on the way: on a
terminal they sign you in (browser device flow), offer to create a team space
when you have none, let you pick one when you have several, bind the
repository and then carry on. Without a terminal (CI, pipes) they never
prompt; they print the exact commands to run instead, using the name you ran
the CLI as (`npx @orchestrai/cli …` under npx). `--yes` makes them choose
without asking: the only team space, or a new one named after the repository
when you have none.

Commit `.orchestrai/config.json` (project id and API URL, no secrets) and
`.orchestrai/manifest.json` so teammates and CI share the binding.

## Commands

| Command | What it does |
|---|---|
| `login [--api-url] [--no-browser] [--device-name]` | Device-flow sign-in. The API key goes to the OS keychain, or to `~/.config/orchestrai/credentials.json` (0600) when no keychain is available. |
| `logout [--keep-key]` | Revokes the key on the server (unless `--keep-key`) and forgets it locally. |
| `whoami [--json]` | Shows the account, where the key is stored, and whether it still works. |
| `init [--project <id> \| --create-space <name>] [--yes] [--tools …] [--force]` | Binds the repo (git root) to a team space. Signs you in first when needed (on a terminal). Without `--project` it uses your only team space, lets you pick or create one on a terminal, or with `--yes` creates one named after the repository when you have none. |
| `sync [--check] [--dry-run] [--tools claude,cursor,vscode,codex,copilot] [--json]` | Applies the team context bundle. |
| `status [--json] [--offline] [--exit-code]` | Local drift (edited managed content) and whether the server has a newer bundle. |
| `diff [--tools …] [--exit-code]` | Unified diff of what `sync` would change. |
| `add <publisher/slug\|item-id>[@version] [--no-sync] [--yes] [--create-space <name>]` | Installs a library item into the team space, then syncs. On a fresh machine or repository it signs in and binds the repository first (see Quick start). |
| `remove <publisher/slug\|item-id\|install-id> [--no-sync]` | Uninstalls it, then syncs (its files are removed if unchanged). |
| `library list [--scope team\|org\|community] [--kind …]` | Lists library items (default scope: team). |
| `library search <query> [--scope …]` | Searches (default scope: community). |
| `library show <ref> [--content] [--json]` | Shows an item and its files. |
| `library publish <path> [--scope team\|org\|community] [--kind …] [--name] [--slug] [--version] [--item <id>] [--dry-run]` | Publishes a skill directory (`SKILL.md`), a command / agent / rule / prompt `.md` file, an MCP server `.json`, or a doc URL. The kind is inferred when `--kind` is omitted. |
| `workflows list` / `workflows run <name\|id> [--input k=v] [--input k:=<json>] [--input-json '{…}'] [--wait]` | Lists and runs OrchestrAI automations in the team space. |
| `runner providers` / `runner start [--once]` / `runner status` | Discover native models, process personal automation tasks, or inspect device status and routing. |
| `ask "<question>" [--conversation <id>] [--timeout 10m]` | Sends the question to the team agent and streams the reply. Use `-` to read the question from stdin. |
| `rooms list` / `rooms open <id> [--editor vscode\|cursor\|windsurf\|vscodium\|browser] [--print]` | Lists live co-coding rooms or opens one in the editor extension or the browser. |
| `config check [file] [--path <file>] [--strict] [--json]` | Validates `orchestrai.json`, the repository config the coding agent reads, offline. Exits 6 when the file is invalid and, with `--strict`, 1 when it has unknown keys. `--path` says whether the agent may change a path. |
| `version` | Prints the version. |

Every project-scoped command accepts `--project <id>` and `--api-url <url>`.

### Choosing a model and reasoning effort

Run these commands in the repository you want to ask about. Local mode uses
the installed client and its signed-in account. The client sends your prompt
and any context it reads to its own provider. Provider quotas still apply.

```sh
orchestrai ask --local codex --list-models
orchestrai ask --local codex --effort medium "Review the latest diff"
orchestrai ask --local claude --list-models
orchestrai ask --local claude --model sonnet --effort high "Review the supplied design"
orchestrai ask --local agy --list-models
orchestrai ask --local agy --model gemini-4-neon-high "Review the latest diff"
```

Codex defaults to GPT-6.3 Astra Medium in a read-only sandbox. Antigravity
defaults to Gemini Neon Medium in sandboxed plan mode. Its model IDs include
the effort suffix. An explicit `--effort` selects the corresponding variant
from `agy models`. Claude Code uses your signed-in Claude subscription and defaults to Sonnet Medium. Its aliases (sonnet, opus and haiku) resolve in the installed client. Account availability and effort limits can vary. It receives the prompt and any supplied file in print mode with tools, custom commands and session persistence disabled. All three clients accept `--file` and `--json`. A local question
starts a fresh session. The CLI skips hosted chat history and never retries
a failed local question against OrchestrAI.

For hosted work, sign in and choose a project. Check the project's allowed
model IDs, credit multipliers and effort levels first.

```sh
orchestrai ask --list-models
orchestrai ask --model gpt-6.3-astra --effort medium "Plan the rollout"
```

Hosted `--effort` requires `--model`. An empty effort list means the serving
route handles reasoning automatically. Direct provider keys currently use
their provider settings. The server checks model policy and key routing
again when the message arrives. Overrides apply to one message. Omit the
flags to use your saved chat preference or the platform default.

In an MCP client, call `orchestrai_list_models` with `project_id`. Pass
`model_id` and optionally `effort` to `orchestrai_send_message` to start a
hosted run. To keep reasoning on your own subscription, use your signed-in
client with OrchestrAI's read tools and let it answer directly. A key with
only read scopes prevents the client from starting hosted work.

### Run workflow agents on a personal subscription

Sign in to the native Codex, Antigravity or Claude Code CLI on a trusted machine. Use
your own account for your own automations. The runner uses the installed
clients and leaves their login credentials on that machine.

```sh
orchestrai login
orchestrai runner providers
orchestrai runner start --project <project-id>
```

1. Leave the process running. Open the project's **Automations** page and
   select **Workflows** or **Scheduled**. Expand **Personal runner**.
2. Select the automation and match the full device ID printed in your
   terminal. Choose **Codex**, **Antigravity**, **Claude Code**, or **Automatic**. Pick from
   the models and efforts reported by your device and save routing.
3. Run the workflow from the dashboard or another terminal. Check the
   pairing with `orchestrai runner status --project <project-id>`.
   Use `orchestrai workflows run <id> --project <project-id> --wait` to run it.

Choose **Project default** to cover your workflow runs and schedules in a
project, including new automations. Individual choices take precedence.
Choose **Use project default** on an automation to remove its override.

For a one-time copy to several projects, start a runner process for each project under the
same CLI login. From **Personal runner**, check the list of project names
and device IDs, then select **Set defaults**. This copies the selected
settings to the listed projects you own in this workspace. A project
must have one unambiguous online device for that login. Projects added
later need their own setup. Other users keep their own settings.

### Set your default across one organization

Open **Settings → AI providers**. Copy the command shown there and run it
on a trusted computer with the same OrchestrAI account.

```sh
orchestrai runner start --organization <organization-id>
```

Match the printed device ID, select clients, models, effort and fallback,
and save your organization default in the dashboard. The process checks
for new projects every minute. It needs access to list projects and run
agent steps. Organization rules still apply. Your default belongs to your
membership alone. Leaving the organization removes it.

An explicit workflow or schedule setting wins over a project setting,
which wins over your organization default. **OrchestrAI hosted** on a project
opts it out. Use **Use organization default** to restore inheritance.
Existing project overrides stay in place. To remove your organization
default, select hosted in AI providers and save. Check the routes in
`orchestrai runner status --project <project-id>`. Keep any separate project
runner online while an override still uses its device.

Workflows send agent prompts and upstream context to the runner. Schedules send their prompt. The
runner invokes one native client per task in a temporary directory and
returns the answer to OrchestrAI. It does not edit your checkout. Provide
code as workflow input when requesting a review or a proposed patch.
Use trusted workflows and inputs only. Your provider receives the prompt
and its usage limits apply. Hosted tool steps, approvals, conditions and
webhooks continue through the normal workflow engine. Hosted work can
still consume credits. Project restrictions can prevent personal routing.

Automatic mode prefers Antigravity for review and research agents and
Codex for other agents. On quota exhaustion it tries the remaining selected clients in order. Choose Claude Code directly to use it first. For a single preferred client, select **Switch local client on
quota** to enable that behavior. Otherwise quota errors wait five minutes
between attempts until the deadline. **Use hosted if offline at dispatch**
opts into billed execution when the device has missed 45 seconds of
heartbeats. A claimed step never switches to hosted mid-task.

Stop the runner with Ctrl+C. Restart it to refresh model availability.
Use `--once` to check for one task and exit. A lost lease can lead to a
repeat attempt. Only the current lease can deliver an answer. Select
**OrchestrAI hosted** and save to disconnect an automation. After rotating
the CLI key, pair the new device ID.

### Publishing safety

`library publish` scans every file before anything is uploaded and refuses if
it finds a secret: private keys, cloud/provider tokens (AWS, GitHub, GitLab,
Slack, OpenAI, Anthropic, OpenRouter, Google, Stripe, npm, Hugging Face,
OrchestrAI), JWTs, credentials in URLs, hard-coded `api_key = "…"` style
assignments, and literal values in an MCP server's `env`/`headers`. Use
`${env:VAR}` placeholders instead. A false positive can be allowed by adding
`orchestrai:allow-secret` on that line. Files are limited to 1 MiB each, 5 MiB
and 200 files per item; symlinks are refused.

## What `sync` writes

The server compiles the bundle (`GET /api/v1/projects/:id/context/bundle`);
the CLI only applies its `files[]`. Typical targets:

| Tool | Files |
|---|---|
| All tools | `AGENTS.md` (managed block) |
| Claude Code | `CLAUDE.md` (managed block containing `@AGENTS.md`), `.mcp.json`, `.claude/skills/<name>/SKILL.md`, `.claude/commands/*.md`, `.claude/agents/*.md` |
| Cursor | `.cursor/mcp.json`, `.cursor/rules/*.mdc`, `.cursor/commands/*.md` |
| VS Code | `.vscode/mcp.json` (`servers` shape) |
| GitHub Copilot | `.github/instructions/*.instructions.md`, `.github/prompts/*.prompt.md` |
| Codex | `.codex/config.toml` (managed block) |

`--tools` (or `"tools"` in `.orchestrai/config.json`) limits the targets;
tool-agnostic files such as `AGENTS.md` are always written.

### Apply strategies

| Strategy | Behaviour |
|---|---|
| `file` | The CLI owns the whole file. |
| `managed_block` | Only the text between `<!-- orchestrai:begin -->` and `<!-- orchestrai:end -->` (`# orchestrai:begin` / `# orchestrai:end` in `.toml`) is replaced; the block is appended when absent and nothing outside it is touched. CRLF files stay CRLF. A missing or duplicated marker stops the sync with an error instead of guessing. |
| `json_merge` | Only entries under `servers` / `mcpServers` that carry `"x-orchestrai": true` are added, replaced or removed. Your own servers and other keys stay, as do key order and indentation. If you define a server with the same name yourself, yours wins (with a warning). Invalid JSON, comments (JSONC) or a non-object container stop the sync with an error. |

Path safety: bundle paths must be relative, use forward slashes, contain no
`.`/`..` segments, stay out of `.git/` and `.orchestrai/`, and may only follow
symlinks that stay inside the repository. Two bundle paths that resolve to the
same file are refused. Nothing is written if any file fails these checks.

### Manifest and drift

`.orchestrai/manifest.json` records `bundle_version`, `bundle_hash`, and for
each managed path the sha256 of the content the CLI owns:

- `file`: the whole file, CRLF normalized to LF;
- `managed_block`: the text between the marker lines, LF-normalized;
- `json_merge`: `{"<container>": {"<name>": entry}}` over the flagged entries,
  serialized with sorted keys, no whitespace and no HTML escaping.

It also keeps `entries` (`{path: {strategy, tool}}`), the `tools` selection and
the server `etag`. When the bundle stops listing a path, the CLI removes its
content only if it is unchanged since the last sync; edited files are left in
place with a warning (and reported as drift). Empty directories left behind
are removed. When the working tree still matches the manifest, `sync` sends
`If-None-Match` and a `304` means nothing to do.

After a real sync the CLI posts
`POST /api/v1/projects/:id/context/sync-reports`
`{client: "ork", tool_targets, manifest_hash, drift: [{path, tool, state}]}`
(best effort; `state` is `overwritten` or `kept_modified`).

## CI

```yaml
- name: Team AI context is in sync
  run: npx @orchestrai/cli sync --check
  env:
    ORCHESTRAI_API_KEY: ${{ secrets.ORCHESTRAI_API_KEY }}
```

`sync --check` writes nothing and exits `1` when the repository differs from
the team bundle (`--json` prints the planned changes). Create the key under
Settings → API keys with `view_project` and `manage_context`.

## Environment

| Variable | Purpose |
|---|---|
| `ORCHESTRAI_API_KEY` | API key; overrides stored credentials (CI). |
| `ORCHESTRAI_API_URL` | API base URL (default `https://api.orchestrai.io`). |
| `ORCHESTRAI_PROJECT_ID` | Team space id; overrides `.orchestrai/config.json`. |
| `ORCHESTRAI_APP_URL` | Web app URL used in links (default `https://app.orchestrai.io`). |
| `ORCHESTRAI_WS_URL` | WebSocket endpoint for `ask` (default: the API URL with `ws(s)://…/ws`). |
| `ORCHESTRAI_NO_KEYRING` | Store the key in `credentials.json` instead of the OS keychain. |
| `ORCHESTRAI_CONFIG_DIR` | Directory for `credentials.json` (default `~/.config/orchestrai`, `%AppData%\orchestrai` on Windows). |

## Exit codes

| Code | Meaning |
|---|---|
| 0 | Success |
| 1 | Out of sync / drift (`sync --check`, `status --exit-code`, `diff --exit-code`) |
| 2 | Usage error |
| 3 | Not signed in, key invalid or revoked, or access denied |
| 4 | Plan limit or purchase required (HTTP 402); the message includes the buy-credits or upgrade link |
| 5 | Network failure or unexpected API response |
| 6 | Refused: unsafe bundle path, malformed local file, or secrets in a publish |
| 7 | Repository not bound (`orchestrai init`) |
| 8 | Other local error |
| 9 | A workflow run or agent request finished in a failed state |
| 130 | Interrupted |

## Development

Run these from the CLI directory (`cli/` in [OrchestrAIio/orchestrai](https://github.com/OrchestrAIio/orchestrai)):

```bash
go test -race ./...          # unit, path-safety, device-flow, golden end-to-end tests
go test ./internal/cli -run TestGoldenEndToEnd -update   # refresh golden files
node --test npm/test/
CGO_ENABLED=0 go build -trimpath -ldflags "-X github.com/OrchestrAIio/orchestrai/cli/internal/cli.Version=dev" -o orchestrai .
```

Releases (maintainers): a tag `ork-v<semver>` on the OrchestrAI monorepo
tests, cross-compiles linux/darwin/windows × amd64/arm64, publishes the GitHub
release with checksums, and publishes `@orchestrai/cli` to npm (`NPM_TOKEN`).

## Licence

MIT. See [LICENSE](LICENSE).
