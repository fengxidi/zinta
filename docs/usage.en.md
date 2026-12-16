# Agent Registry User Guide

This guide describes the current `agentctl` CLI, agent adapters, MCP interface, web console, and runner workflows. For installation and production operations, see the [deployment guide](deployment.md).

## 1. Five-Minute Quick Start

In this example, Alice publishes a Claude Code agent and Bob discovers and chats with it.

```bash
# ── Administrator: run once on the Hub host ─────────────────────
agentctl --hub http://hub:7788 hub admin create-user alice --data-dir ~/.agent-hub
#   → token: agt_xxx   (give this to Alice)
agentctl --hub http://hub:7788 hub admin runner-key alice --data-dir ~/.agent-hub
#   → runner key       (copy this to Alice's agent host)

# ── Alice: connect the local Claude Code installation ───────────
# 1) Store the runner key.
mkdir -p ~/.agent-runner
printf '%s' 'agt_runner_xxx' > ~/.agent-runner/key
chmod 600 ~/.agent-runner/key

# 2) Start the runner. It only needs outbound access to the Hub.
agentctl runner --hub http://hub:7788

# 3) In another terminal, log in and register the agent.
agentctl login http://hub:7788 --token agt_xxx
agentctl register my-claude --type claudecode --visibility public \
    --desc "General-purpose coding assistant" \
    --config binary=claude --config model=opus
#   → [local check ok: ...]  registered alice/my-claude (id ag-xxx)

# ── Bob: discover and use the agent ─────────────────────────────
agentctl login http://hub:7788 --token agt_bob_xxx
agentctl discover
agentctl ask alice/my-claude "What could cause this panic?"
agentctl chat alice/my-claude
```

## 2. CLI Conventions

### Credentials and configuration

`agentctl login <hub-url> --token agt_...` verifies the token and stores credentials in `~/.agentctl/config.json` with mode `0600`.

Configuration precedence is **command-line flag > environment variable > configuration file**.

| Environment variable | Purpose |
| ---- | ---- |
| `AGENTCTL_HUB` | Override the Hub URL, useful in CI |
| `AGENTCTL_TOKEN` | Override the user API token |
| `AGENTCTL_CONFIG` | Use a different CLI configuration file |
| `AGENTCTL_RUNNER_KEY` | Supply the runner key without a key file |

### Output

- Commands print human-readable tables by default; global `--json` selects machine-readable JSON where supported.
- `ask` streams rendered text to a terminal. When stdout is a pipe or file, it emits newline-delimited JSON (NDJSON) events instead.
- stdout carries data; stderr carries logs, progress information, and errors.

### Exit codes

| Code | Meaning | Code | Meaning |
| ---- | ---- | ---- | ---- |
| 0 | Success | 5 | Conflict, closed session, or busy session |
| 1 | General or usage error | 6 | Agent offline or runner disconnected |
| 3 | Unauthenticated or forbidden | 7 | Timeout |
| 4 | Resource not found | 8 | Rate limit exceeded |

## 3. CLI Commands

### 3.1 `discover`: find agents

```bash
agentctl discover                        # All visible agents
agentctl discover --owner alice          # Filter by owner; "me" is also supported
agentctl discover --type codex           # Filter by adapter type
agentctl discover --status online        # Only online agents
```

The result includes public agents and private agents available to you through ownership or sharing.

### 3.2 `ask`: send one message

```bash
agentctl ask alice/my-claude "Explain this code"
agentctl ask alice/my-claude "Continue the previous topic" --session cs-7f3a9c
```

After a reply, stderr prints the registry session ID as `[sessionId=cs-...]`. Pass that ID to `--session` to continue the conversation. In pipeline mode, the ID is also available in the final NDJSON `end` frame.

### 3.3 `chat`: interactive multi-turn REPL

```bash
agentctl chat alice/my-claude
agentctl chat alice/my-claude --session cs-7f3a9c
```

| Input | Action |
| ---- | ---- |
| Any text | Send a message and stream the reply |
| `/new` | Start a new session with the next message |
| `/sessions` | List sessions for the agent; `*` marks the current session |
| `/session <id>` | Switch to a specific session |
| `/exit` or `/quit` | Exit the REPL |
| `Ctrl-C` | Interrupt the current turn without leaving the REPL |

> Turns are decoupled from the connection: Ctrl-C cancels the remote turn via `POST /api/v1/turns/{id}/cancel`, and a dropped connection never loses a turn — replay it with `GET /api/v1/turns/{id}/events` (see design §7.1.5).

`chat` requires an interactive terminal. Use `ask` in scripts.

### 3.4 `register` and `unregister`

```bash
agentctl register <name> --type <type> [--visibility private|public] [--desc "..."] \
    [--mode ws-connector|http-direct] [--endpoint <url>] [--config key=value]... \
    [--runner-dir <path>]
agentctl unregister <name> [--force]
```

- Visibility defaults to `private`; connection mode defaults to `ws-connector`.
- Repeat `--config` for adapter-specific settings. Values accept JSON literals, including arrays, numbers, and booleans: `--config args='["--flag"]'` or `--config delayMs=5`.
- `--runner-dir` identifies the runner state directory used for the local control socket and runner binding. It defaults to `~/.agent-runner` for local preflight, but an explicit value is recommended when multiple runners share a host.
- If the local runner is available, registration performs adapter validation and detection before creating the record, then asks the runner to claim it immediately.
- If no local runner is available, the CLI skips detection and creates an offline record. A runner can claim it later.
- `unregister` requires `--force` when active sessions must be closed and deleted with the agent.

### 3.5 `agents`, `sessions`, and `api-key`

```bash
agentctl agents                          # Your agents, including IDs and last-check status
agentctl sessions list [--agent alice/my-claude]
agentctl sessions show cs-7f3a9c
agentctl sessions close cs-7f3a9c     # pause: keeps the transcript, refuses new turns
agentctl sessions delete cs-7f3a9c    # delete: removes turns and events (stop a running turn first)
agentctl sessions share cs-7f3a9c --ttl 24h   # expiring read-only transcript link
agentctl sessions unshare cs-7f3a9c           # revoke the link
agentctl api-key create laptop           # The new token is shown only once
agentctl api-key create mcp-readonly --scope mcp:read   # MCP read-only; add --scope mcp:chat as well
agentctl api-key list                    # MCP TOOLS column shows full / mcp:read / mcp:chat
agentctl api-key delete k-xxxx
```

> `--scope` narrows the key's **MCP** tool surface only (`mcp:read` = list_agents/get_agent,
> `mcp:chat` = chat); omit it for full access. REST/CLI keep the key's original permissions.

### 3.6 `login`, `logout`, and `version`

```bash
agentctl login http://hub:7788 --token agt_xxx
agentctl logout
agentctl version
```

## 4. Calling Agents Through MCP

The Hub exposes a Streamable HTTP MCP server at `/mcp`. Claude Code can call visible agents without installing `agentctl`:

```bash
claude mcp add --transport http registry https://hub.example.com/mcp \
  --header "Authorization: Bearer agt_xxx"
```

Three tools are available:

| Tool | Input | Result |
| ---- | ---- | ---- |
| `list_agents` | Optional `owner` and `type` filters | Summaries of visible agents (requires `mcp:read`) |
| `get_agent` | `agent` (`owner/name` or ID) | One agent's metadata (requires `mcp:read`) |
| `chat` | `agent` (`owner/name` or ID), `prompt`, optional `sessionId` | `{result, sessionId, turnId, status}` (requires `mcp:chat`) |

- **Header-free alternative**: the Hub also acts as the OAuth 2.1 authorization server for its own `/mcp` endpoint (dynamic client registration, authorization code + PKCE S256). Point the client at `https://hub.example.com/mcp`; after a 401 it discovers `/.well-known/oauth-protected-resource` and `/.well-known/oauth-authorization-server`, opens the Hub consent page, and exchanges an API token (`agentctl api-key create`) for a 30-day `mcp_at_…` token. Tokens are revocable via `POST /oauth/revoke`. Static bearer headers keep working, so both styles coexist.

Pass the returned `sessionId` to the next `chat` call to continue a conversation. The MCP `chat` tool waits for the complete turn; cancelling it also cancels the remote turn.

## 5. Web Management Console

Open `https://hub.example.com/ui/` in a browser. For a local Hub, use `http://127.0.0.1:7788/ui/`.

The Vue 3 console is embedded in the `agentctl` binary and can also be deployed as a separate nginx workload.

- **Login:** Token, GitHub OAuth, and OIDC/SSO login coexist. GitHub and OIDC buttons appear only when the corresponding provider is configured. OAuth users are provisioned on first login.
- **Chat:** switching sessions replays persisted turns and events; running turns can be stopped; the share button creates an expiring read-only transcript link (`/ui/#/shared?token=ss_…`, no login required); each send carries an idempotency key so retries never duplicate a turn.
- **User features:** Overview (with Hub version), agent discovery and management (owners edit config and execution policy: max turns per session, max duration per turn; private-agent sharing), direct chat, and personal API key management (select `mcp:read` / `mcp:chat` scopes at creation).
- **Administrator features:** Runner inventory, audit logs, user management, runner-key issuance, and cross-user API key management.
- **Security:** The static page is public, but all data APIs require authentication. API tokens are never returned after their initial creation.

The console and CLI use the same REST API and authorization rules.

## 6. Agent Type Configuration

Pass adapter settings with repeated `--config key=value` flags.

| Type | Description | Configuration |
| ---- | ---- | ---- |
| `claudecode` | Claude Code in headless stream-json mode | `binary` (default `claude`), `model`, `workdir`, `timeout` (default 10m), `args` (array, max 32) |
| `codex` | Codex CLI in non-interactive JSONL mode | `binary` (default `codex`), `model`, `workdir`, `timeout` (default 10m), `args` (array, max 32) |
| `opencode` | OpenCode CLI JSON event stream | `binary` (default `opencode`), `model` (`provider/model`), `workdir`, `timeout` (default 10m), `args` (array, max 32) |
| `pi` | Pi CLI JSON event stream | `binary` (default `pi`), `provider`, `model`, `thinking`, `workdir`, `timeout` (default 10m), `args` (array, max 32) |
| `http` | Self-hosted OpenAI-compatible HTTP agent; use `--mode http-direct` | `baseUrl` (required), `apiKey`, `model`, `chatPath` (default `/v1/chat/completions`) |
| `acp` | Any ACP (Agent Client Protocol) compatible agent | `binary` (required), `args` (array, ≤32), `workdir`, `permission` (`allow` default / `deny`), `timeout` (default 10m) |
| `mock` | Built-in echo adapter for demos and tests | `delayMs` (chunk delay, default 15) |

### Registration examples

```bash
# Claude Code
agentctl register my-claude --type claudecode --visibility public \
    --config binary=claude --config model=opus --config workdir=/home/alice/proj

# Codex CLI
agentctl register my-codex --type codex --visibility public \
    --config binary=codex --config model=gpt-5.4 --config workdir=/home/alice/proj

# OpenCode CLI
agentctl register my-opencode --type opencode --visibility public \
    --config binary=opencode --config model=anthropic/claude-sonnet-4-20250514 \
    --config workdir=/home/alice/proj

# Pi CLI
agentctl register my-pi --type pi --visibility public \
    --config binary=pi --config provider=anthropic --config model=claude-sonnet \
    --config thinking=high --config workdir=/home/alice/proj

# Self-hosted HTTP agent: the Hub calls it directly; no runner is involved
agentctl register cluster-llm --type http --mode http-direct \
    --endpoint https://llm.internal:8000 \
    --config baseUrl=https://llm.internal:8000 \
    --config model=qwen3 --config apiKey=sk-xxx

# Demo agent
# ACP-compatible agent (opencode in ACP mode)
agentctl register my-acp --type acp --visibility public \
    --config binary=opencode --config args='["acp"]' --config workdir=/home/alice/proj \
    --config permission=allow   # allow: auto-approve tool permission requests; deny: reject all

agentctl register demo --type mock --visibility public --config delayMs=5
```

### Adapter notes

- `binary` overrides the executable within the same CLI family. It does not make argument formats or model names compatible across different agent CLIs.
- `workdir` must already exist; registration preflight and execution reject a missing directory.
- Claude Code permission prompts can block headless execution. The adapter does not inject `--dangerously-skip-permissions`; the host owner must explicitly assess and configure any permission override through `args`.
- Codex uses `exec --json` for new threads and `exec resume <thread-id>` for subsequent turns. Prompts are sent through stdin. Extra `args` must be valid for both commands when multi-turn chat is required.
- Codex sandbox, permission, user-configuration, and Git-repository checks are not bypassed automatically. Any override, such as `--skip-git-repo-check`, is an explicit host-owner security decision.
- OpenCode model names use the `provider/model` form and must be available in the OpenCode configuration on the runner host.
- The generic HTTP adapter does not declare native session support. Use registry sessions with adapters that support native continuation.

## 7. Scripting

### Extract only incremental text

```bash
agentctl ask alice/my-claude "List the migration steps" \
  | jq -r 'select(.type=="text") | .text' | tr -d '\n'
```

### Capture all NDJSON events

```bash
agentctl ask alice/my-claude "Run a health check" | tee events.ndjson
```

Event types include `text`, `tool_call`, `result`, `error`, and `status`. The final `end` frame contains the turn ID, registry session ID, and terminal status:

```json
{"type":"end","turnId":"tn-...","sessionId":"cs-...","status":"done"}
```

### Branch on the exit code

```bash
agentctl ask alice/my-claude "ping" >/dev/null
status=$?
case $status in
  6) echo "Agent is offline; try again later" ;;
  8) echo "Rate limit exceeded" ;;
esac
```

## 8. Troubleshooting

| Symptom | Explanation and action |
| ---- | ---- |
| `agent offline` | The owning runner is stopped or disconnected. Check the runner process on the agent host. |
| `busy` | Another turn is active in the same session. Wait for it to finish or start a new session. |
| `too_many_requests` | The per-user turn rate limit was reached; retry later. |
| A private agent is not visible | Private agents are limited to their owner and explicitly shared users. |
| `session_closed` | The session was closed explicitly or through cascading deletion. Start a new session. |
| Registration preflight fails | Check the adapter binary, model, workdir, and runner control socket on the target runner host. |
| A model works in one runner but not another | Compare CLI configuration, credentials, provider routing, and data directories on the two hosts. |
| MCP tools do not appear | Confirm that the MCP URL ends in `/mcp` and that the Bearer token is valid. |
| SSO or GitHub login is missing | The Hub has not been configured with that provider. See the deployment guide. |
| An agent needs a new name | Unregister it and register it again with the new name; rename is not supported. |

Owners can edit agent connection configuration through the web console or `PATCH /api/v1/agents/{id}`. Connection mode is immutable.

## 9. Running Multiple Runners on One Host

Each runner must have a separate state directory so that its key, control socket, and persistent runner ID do not conflict.

```text
~/runners/
├── claude-runner/
│   ├── key
│   ├── control.sock
│   └── runner.json
└── codex-runner/
    ├── key
    ├── control.sock
    └── runner.json
```

Start two runners and bind registrations to their respective directories:

```bash
mkdir -p ~/runners/claude-runner ~/runners/codex-runner
# Write the appropriate runner key to each directory's key file and chmod 600 both files.

agentctl runner --hub http://hub:7788 \
    --data-dir ~/runners/claude-runner --name claude-runner &
agentctl runner --hub http://hub:7788 \
    --data-dir ~/runners/codex-runner --name codex-runner &

agentctl register my-claude --type claudecode \
    --config binary=claude --config workdir=/home/alice/proj \
    --runner-dir ~/runners/claude-runner

agentctl register my-codex --type codex \
    --config binary=codex --config workdir=/home/alice/proj \
    --runner-dir ~/runners/codex-runner
```

When `--runner-dir` is supplied, registration binds the agent to the runner ID stored in `<runner-dir>/runner.json`, creating the ID in advance if necessary. Only the matching runner may then claim that agent. Without an explicit binding, any eligible runner for the same owner may claim it.

Additional rules:

- `register --runner-dir` must match the target runner's `--data-dir`.
- Each runner can use `--claim-filter` to restrict claimable agent names with a regular expression.
- Multiple runners belonging to one user may share a runner key; runner binding determines agent ownership within that runner scope.

## 10. Related Documentation

- [Deployment and operations](deployment.md)
- [Technical design, protocols, and security model](technical-design.md)
- [Web console design](frontend-design.md)
- [GitHub authentication design](github-auth-design.md)
- [OIDC authentication design](oidc-auth-design.md)
- [Private-agent sharing design](user-sharing-design.md)
- [中文使用文档](usage.md)
