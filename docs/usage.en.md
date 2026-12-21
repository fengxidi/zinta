# Zinta — User Guide

> Applies to `zinta 0.1.x`. For deployment and operations, see [Deployment](deployment.md). For the desktop app, see the [Desktop User Guide](../desktop/docs/usage.md).

## 1. Quick Start

### 1.1 Start the Zinta Service

```bash
zinta hub --addr :7788 --data-dir ~/.zinta
```

The default database is `~/.zinta/zinta.db`. Add `--mysql-dsn` to use MySQL.

### 1.2 Create a User and Runner Key

In another terminal:

```bash
zinta --hub http://127.0.0.1:7788 hub admin create-user alice --data-dir ~/.zinta
zinta --hub http://127.0.0.1:7788 hub admin runner-key alice --data-dir ~/.zinta
```

Save the returned user token and runner key. Plaintext tokens are shown only once.

### 1.3 Start the Runner

On the agent host:

```bash
mkdir -p ~/.zinta-runner
printf '%s' 'agt_runner_xxx' > ~/.zinta-runner/key
chmod 600 ~/.zinta-runner/key

zinta runner --hub http://127.0.0.1:7788
```

Keep the Runner running. One Runner can host multiple agents with different working directories, and different agents can execute concurrently.

### 1.4 Register an Agent

On the agent host:

```bash
zinta login http://127.0.0.1:7788 --token agt_xxx

zinta register my-claude --type claudecode --visibility public \
  --desc "General coding agent" \
  --config binary=claude --config model=opus \
  --workdir /home/alice/project
```

### 1.5 Discover and Chat

```bash
zinta discover
zinta ask alice/my-claude "What could cause this panic?"
zinta chat alice/my-claude
```

## 2. CLI Basics

### Credentials and Configuration

`zinta login <url> --token agt_...` validates and stores credentials in `~/.zinta/config.json` with mode `0600`.

Priority: command-line flags > environment variables > config file.

| Variable | Purpose |
| --- | --- |
| `ZINTA_HUB` | Override the Zinta service URL |
| `ZINTA_TOKEN` | Override the user token |
| `ZINTA_CONFIG` | Custom config file path |
| `ZINTA_RUNNER_KEY` | Runner key |

### Output and Exit Codes

- Human-readable tables are used by default; `--json` returns JSON.
- `ask` streams in a terminal and emits NDJSON when piped or redirected.
- stdout contains data; stderr contains logs and errors.

| Exit code | Meaning |
| --- | --- |
| 0 | Success |
| 1 | General error |
| 3 | Unauthenticated or forbidden |
| 4 | Not found |
| 5 | Conflict or busy session |
| 6 | Agent offline |
| 7 | Timeout |
| 8 | Rate limited |

## 3. Common Commands

### 3.1 `discover`

```bash
zinta discover
zinta discover --owner alice
zinta discover --type claudecode
zinta discover --status online
```

### 3.2 `ask`

```bash
zinta ask alice/my-claude "Explain this code"
zinta ask alice/my-claude "Continue the previous topic" --session cs-7f3a9c
```

After the reply completes, stderr reports the `sessionId` for follow-up turns.

### 3.3 `chat`

```bash
zinta chat alice/my-claude
```

| Input | Action |
| --- | --- |
| Any text | Send and stream the reply |
| `/new` | Start a new session for the next turn |
| `/sessions` | List sessions for this agent |
| `/session <id>` | Switch to a session |
| `/exit` | Exit |
| `Ctrl-C` | Stop the current reply without leaving the REPL |

### 3.4 `register`, `unregister`, and Execution Budgets

```bash
zinta register <name> --type <type> [--visibility private|public] [--desc "..."] \
  [--mode ws-connector|http-direct] [--endpoint <url>] [--config k=v]... \
  [--runner-dir <path>] [--max-turns N] [--max-duration 30m]

zinta unregister <name> [--force]
zinta policy set <owner/name> [--max-turns N] [--max-duration 30m]
zinta policy clear <owner/name>
```

- `--config` may be repeated; values support JSON literals.
- If the local Runner is running, registration performs a local check first and the Runner claims the agent automatically.
- `--runner-dir` defaults to `~/.zinta-runner`; set it when running multiple Runners on one host.
- Unregistering an agent with active sessions requires `--force`.

### 3.5 `sessions` and `api-key`

```bash
zinta sessions list [--agent alice/my-claude]
zinta sessions show cs-7f3a9c
zinta sessions close cs-7f3a9c
zinta sessions delete cs-7f3a9c
zinta sessions share cs-7f3a9c --ttl 24h
zinta sessions unshare cs-7f3a9c

zinta api-key create laptop
zinta api-key create mcp-readonly --scope mcp:read
zinta api-key list
zinta api-key delete k-xxxx
```

- `close` pauses a session and keeps its history; `delete` removes the session and history permanently.
- `share` creates a read-only link; the default TTL is 24 hours and the maximum is 720 hours.
- `--scope mcp:read` allows metadata reads only; `--scope mcp:chat` allows chat, dispatch, queries, and cancellation. Omitting `--scope` grants full MCP access.

### 3.6 Login and Version

```bash
zinta login http://127.0.0.1:7788 --token agt_xxx
zinta logout
zinta version
```

## 4. MCP Collaboration

Any agent that supports Streamable HTTP MCP can connect to `/mcp` on the Zinta service to discover agents, discuss plans, and dispatch work. Callers use their own credentials and do not need to install `zinta`.

Agents executed by this Runner receive the caller's MCP connection automatically. External agents need manual setup, for example:

```bash
claude mcp add --transport http zinta https://hub.example.com/mcp \
  --header "Authorization: Bearer agt_xxx"
```

### 4.1 Available Tools

| Tool | Purpose |
| --- | --- |
| `list_agents` | List agents visible to the current user |
| `get_agent` | Read one agent's metadata |
| `chat` | Start a synchronous conversation and return `sessionId` |
| `start_chat` | Dispatch asynchronous work and return `turnId` and `sessionId` |
| `get_turn` | Read task status and final result |
| `get_turn_events` | Read paginated progress events |
| `cancel_turn` | Cancel a running task |

### 4.2 Coordinating Work

1. Use `list_agents` / `get_agent` to find suitable agents.
2. Use `chat` to discuss a plan; pass the previous `sessionId` to continue with the same agent.
3. Use `start_chat` for long-running work and save the returned `turnId`.
4. Poll `get_turn` and inspect progress with `get_turn_events`.
5. Pass results to another agent for review or continue the original session.

`idempotencyKey` can be reused for network retries and may be up to 128 bytes. Reusing a key with different content returns a conflict.

### 4.3 Status, Cancellation, and Concurrency

- `queued` / `streaming` are active states; `done` / `error` / `canceled` / `timeout` are terminal states.
- Disconnecting does not cancel submitted work; call `cancel_turn` explicitly.
- Calls to the same agent run in order; different agents can run in parallel.
- Coordinate writes when multiple agents share a working directory.

### 4.4 Permissions and OAuth

- `mcp:read` can read agent metadata only.
- `mcp:chat` can chat, dispatch, query, and cancel.
- Reading or canceling a turn requires ownership of the corresponding session.

Clients with MCP OAuth support can configure only `https://hub.example.com/mcp`. They discover the authorization endpoint from the 401 response, complete browser authorization, and receive a temporary token. Static bearer tokens remain supported.

## 5. Web Console

The embedded web console is available at `https://hub.example.com/ui/`; locally it is `http://127.0.0.1:7788/ui/`.

### Sign-in

- User or administrator token
- GitHub login, when GitHub OAuth is configured
- OIDC / SSO, when configured

Credentials are stored only in the current browser.

### Regular Users

- View the overview and available agents
- Inspect, edit, or delete owned agents
- Configure agent execution budgets
- Share private agents with selected users
- Manage API keys and MCP scopes
- View sessions, replay history, stop replies, and create read-only share links

### Administrators

Administrators can also manage:

- Runner connections
- Users, including enable/disable and deletion
- Runner keys
- All user credentials and revocation
- Audit records

## 6. Agent Type Configuration

`--config k=v` passes type-specific settings. All settings are optional unless noted.

| Type | Backend | Main settings |
| --- | --- | --- |
| `claudecode` | Claude Code | `binary`, `model`, `workdir`, `timeout`, `args` |
| `codex` | Codex CLI | `binary`, `model`, `workdir`, `timeout`, `args` |
| `opencode` | OpenCode CLI | `binary`, `model`, `workdir`, `timeout`, `args` |
| `pi` | Pi CLI | `binary`, `provider`, `model`, `thinking`, `workdir`, `timeout`, `args` |
| `omp` | oh-my-pi | `binary`, `provider`, `model`, `thinking`, `workdir`, `timeout`, `approvalPolicy`, `args` |
| `http` | OpenAI-compatible HTTP Agent | `baseUrl`, `apiKey`, `model`, `chatPath` |
| `acp` | ACP-compatible Agent | `binary`, `args`, `workdir`, `permission`, `timeout` |
| `mock` | Demo and tests | `delayMs` |

### Registration Examples

```bash
# Claude Code
zinta register my-claude --type claudecode --visibility public \
  --config binary=claude --config model=opus --workdir /home/alice/project

# Codex
zinta register my-codex --type codex --visibility public \
  --config binary=codex --config model=gpt-5.4 --workdir /home/alice/project

# OpenCode
zinta register my-opencode --type opencode --visibility public \
  --config binary=opencode --config model=anthropic/claude-sonnet-4-20250514 \
  --workdir /home/alice/project

# OpenAI-compatible HTTP Agent
zinta register cluster-llm --type http --mode http-direct \
  --endpoint https://llm.internal:8000 \
  --config baseUrl=https://llm.internal:8000 --config model=qwen3 --config apiKey=sk-xxx

# oh-my-pi
zinta register my-omp --type omp --visibility public \
  --config binary=omp --config model=openai/gpt-5.4 --config thinking=high \
  --workdir /home/alice/project

# ACP Agent
zinta register my-acp --type acp --visibility public \
  --config binary=opencode --config args='["acp"]' \
  --workdir /home/alice/project --config permission=allow

# Demo Agent
zinta register demo --type mock --visibility public --config delayMs=5
```

### Configuration Notes

- `--workdir` must already exist and is not created automatically.
- Claude Code may hang or fail on permission prompts in headless mode; bypassing permissions is at your own risk.
- Codex keeps its default permissions and Git repository checks unless configured through `args`.
- OpenCode model values use the `provider/model` format.
- ACP `permission=allow` automatically approves tool permission requests; `deny` rejects them.
- oh-my-pi `approvalPolicy=ask` forwards real approval requests; `never` skips approval.

## 7. Scripting

Extract incremental text:

```bash
zinta ask alice/my-claude "Provide migration steps" </dev/null \
  | jq -r 'select(.type=="text") | .text' | tr -d '\n'
```

Save the complete NDJSON stream:

```bash
zinta ask alice/my-claude "Run a health check" | tee events.ndjson
```

Branch on the exit code:

```bash
if ! zinta ask alice/my-claude "ping" >/dev/null; then
  case $? in
    6) echo "Agent is offline; retry later" ;;
    8) echo "Rate limited" ;;
  esac
fi
```

## 8. Running Multiple Runners on One Host

1. Prepare a separate state directory and runner key for each Runner.
2. Start multiple `zinta runner` processes.
3. Pass `--runner-dir` when registering an agent so it targets the correct Runner.

Example:

```bash
zinta runner --hub http://127.0.0.1:7788 --data-dir ~/runners/claude --name claude-runner &
zinta runner --hub http://127.0.0.1:7788 --data-dir ~/runners/opencode --name opencode-runner &

zinta register my-claude --type claudecode --runner-dir ~/runners/claude \
  --config binary=claude --workdir /home/alice/project
zinta register my-opencode --type opencode --runner-dir ~/runners/opencode \
  --config binary=opencode --workdir /home/alice/project
```

## 9. Desktop, Group Chat, and Project Groups

The desktop app provides local/remote modes, chat and approvals, workspaces, parallel comparison, group chat, and project groups. See the [Desktop User Guide](../desktop/docs/usage.md) for full instructions.

Group chat and project groups are also available from the web console and desktop navigation.

## 10. Troubleshooting

| Problem | Resolution |
| --- | --- |
| `ask` reports agent offline | The Runner is stopped or disconnected; check the Runner process |
| `ask` reports `busy` | The session already has an active turn; wait or start a new session |
| `too_many_requests` | Rate limit reached; retry later |
| Private agent is not visible | Only the owner or users with an explicit share can access it |
| Session is closed | A closed session cannot receive new messages; start a new session |
| MCP tools do not appear | Verify the MCP URL ends with `/mcp` and the token is valid |
| No GitHub or SSO button | The Zinta service has no matching login provider configured |

## 11. Related Documentation

- [Deployment and Operations](deployment.md)
- [Desktop User Guide](../desktop/docs/usage.md)
- [GitHub Authentication](github-auth-design.md)
- [OIDC Authentication](oidc-auth-design.md)
- [Web Console Design](frontend-design.md)
- [Technical Design](technical-design.md)
