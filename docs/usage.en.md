# Agent Registry User Guide

This guide describes the current `agentctl` CLI, agent adapters, MCP interface, web console, and runner workflows. For installation and production operations, see the [deployment guide](deployment.md).

## 1. Five-Minute Quick Start

In this example, Alice publishes a Claude Code agent and Bob discovers and chats with it.

```bash
# ── Administrator: start the Hub (SQLite by default) ────────────
agentctl hub --addr :7788 --data-dir ~/.agent-registry

# In another terminal, initialize one user and one runner key.
# ── Administrator: run once on the Hub host ─────────────────────
agentctl --hub http://hub:7788 hub admin create-user alice --data-dir ~/.agent-registry
#   → token: agt_xxx   (give this to Alice)
agentctl --hub http://hub:7788 hub admin runner-key alice --data-dir ~/.agent-registry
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
> `mcp:chat` = conversations, asynchronous submission, execution reads, and cancellation); omit it for full access. REST/CLI keep the key's original permissions.

### 3.6 `login`, `logout`, and `version`

```bash
agentctl login http://hub:7788 --token agt_xxx
agentctl logout
agentctl version
```

## 4. Calling Agents Through MCP

Any agent capable of calling tools over Streamable HTTP MCP can connect to the Hub's `/mcp` endpoint to discover agents, discuss work, and delegate execution. Callers use their own credentials and do not need `agentctl`; receivers must be registered and available.

When Claude Code, Codex, OpenCode, Pi, oh-my-pi, or ACP runs through this project's Runner, its adapter automatically connects that Agent to the current Hub's `/mcp` for every turn. The Hub derives the MCP URL and Token from the current request's Bearer credential and forwards them only in memory and in the Runner control frame for that Turn; nothing is persisted in Agent configuration or the database. Agents created through the desktop quick-start flow or `agentctl register` can therefore discover and invoke other Agents without manual MCP setup. Pi has no built-in MCP client, so its adapter temporarily loads a bridge extension for the turn; oh-my-pi receives the same connection as an ACP client-supplied HTTP MCP server. Agents started independently outside Agent Registry still need manual configuration. For example, configure an external Claude Code instance with:

```bash
claude mcp add --transport http registry https://hub.example.com/mcp \
  --header "Authorization: Bearer agt_xxx"
```

The following tools are available:

| Tool | Input | Result |
| ---- | ---- | ---- |
| `list_agents` | Optional `owner` and `type` filters | Visible agents, with `selfAgentId` and `self:true` on the executing Agent (requires `mcp:read`) |
| `get_agent` | `agent` (`owner/name` or ID) | One agent's metadata; returns `self:true` for the executing Agent (requires `mcp:read`) |
| `chat` | `agent`, `prompt`, optional `sessionId`, `idempotencyKey` | Waits for a full reply: `{result, sessionId, turnId, status}` |
| `start_chat` | `agent`, `prompt`, optional `sessionId`, `idempotencyKey` | Immediately returns `{turnId, sessionId, status, replayed}` |
| `get_turn` | `turnId` | Status, session ID, and terminal `result`, `error`, `resultTruncated` when applicable |
| `get_turn_events` | `turnId`, optional `after`, `limit` | `{turnId, sessionId, status, events, nextAfter, hasMore}` |
| `cancel_turn` | `turnId` | Requests cancellation: `{turnId, sessionId, status: "canceling"}` |

All five conversation/execution tools require `mcp:chat`. A metadata-only `mcp:read` token cannot read transcripts. Reading or canceling a turn also requires ownership of its session; public agent visibility does not expose another user's conversations.

- **Header-free alternative**: the Hub also acts as the OAuth 2.1 authorization server for its own `/mcp` endpoint (dynamic client registration, authorization code + PKCE S256). Point the client at `https://hub.example.com/mcp`; after a 401 it discovers `/.well-known/oauth-protected-resource` and `/.well-known/oauth-authorization-server`, opens the Hub consent page, and exchanges an API token (`agentctl api-key create`) for a 30-day `mcp_at_…` token. Tokens are revocable via `POST /oauth/revoke`. Static bearer headers keep working, so both styles coexist.

### Discussion and delegation

Ask your calling agent to discover suitable agents, discuss a plan, delegate implementation and verification, and summarize the results. The caller chooses participants, relays opinions, and decides when discussion is complete.

1. Use `list_agents` / `get_agent` to inspect visible agents' responsibilities and status.
2. Discuss a plan through `chat`. Pass the same agent's returned `sessionId` to follow-up calls. Each agent has a separate conversation; the caller passes relevant context between them.
3. Delegate longer work with `start_chat` and save its `turnId` and `sessionId`. Example tool call:

   ```json
   {"name":"start_chat","arguments":{"agent":"alice/my-codex","prompt":"Implement the agreed plan and report changes and tests","idempotencyKey":"feature-42-implementation"}}
   ```

4. Poll `get_turn` every few seconds while status is `queued` or `streaming`. Terminal states are `done`, `error`, `canceled`, and `timeout`. Use `get_turn_events` for progress output.
5. After completion, send the result to another agent for review, or continue through `chat` / `start_chat` using the original `sessionId`. Only one turn can run in a session at a time.

An `idempotencyKey` is at most 128 bytes. Reuse it when retrying the same message to obtain its existing execution ID; use a new key for new work. The same key with another prompt or an explicitly different session returns a conflict.

### Progress and cancellation

`get_turn_events` returns an immediate snapshot. `after` defaults to 0; `limit` defaults to 100 and accepts at most 500. Pass `nextAfter` as the next request's `after`. `hasMore=true` means another page is currently available. When it is false, a running turn can still produce more events later. Stop reading only after the turn is terminal and all pages are consumed.

`get_turn` limits its result preview to 64 KiB and reports `resultTruncated=true` when shortened. Retrieve complete output through `get_turn_events`. Event pages are limited by count; an individual event may contain a long full result.

Disconnecting MCP or canceling a tool wait leaves submitted work running. Call `cancel_turn` explicitly, then query `get_turn` for the final status. Hub restarts preserve stored output and mark interrupted work failed; processes are not resumed automatically. Completion is polled by the caller and does not automatically wake a stopped client.

Different agents on one Runner execute concurrently; calls to the same agent remain serialized. Work canceled or expired while queued never starts. Avoid synchronous call cycles such as A waiting for B while B waits for A; execution timeouts bound these cycles. The caller must coordinate writes when agents share a working directory.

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

> When any native adapter below is executed by this project's Runner, every turn automatically receives the current caller's Hub MCP connection; existing MCP configuration files are not rewritten. See §4.

| Type | Description | Configuration |
| ---- | ---- | ---- |
| `claudecode` | Claude Code in headless stream-json mode | `binary` (default `claude`), `model`, `workdir`, `timeout` (default 10m), `args` (array, max 32) |
| `codex` | Codex CLI in non-interactive JSONL mode | `binary` (default `codex`), `model`, `workdir`, `timeout` (default 10m), `args` (array, max 32) |
| `opencode` | OpenCode CLI JSON event stream | `binary` (default `opencode`), `model` (`provider/model`), `workdir`, `timeout` (default 10m), `args` (array, max 32) |
| `pi` | Pi CLI JSON event stream | `binary` (default `pi`), `provider`, `model`, `thinking`, `workdir`, `timeout` (default 10m), `args` (array, max 32) |
| `omp` | oh-my-pi through its native ACP server (`omp acp`) | `binary` (default `omp`), `provider`, `model`, `thinking`, `workdir`, `timeout` (default 10m), `approvalPolicy` (`ask` default / `never`), `args` (array, max 32; disabled for discussions) |
| `http` | Self-hosted OpenAI-compatible HTTP agent; use `--mode http-direct` | `baseUrl` (required), `apiKey`, `model`, `chatPath` (default `/v1/chat/completions`) |
| `acp` | Any ACP (Agent Client Protocol) compatible agent | `binary` (required), `args` (array, ≤32), `workdir`, `permission` (`allow` default / `deny`), `timeout` (default 10m) |
| `mock` | Built-in echo adapter for demos and tests | `delayMs` (chunk delay, default 15) |

### Registration examples

```bash
# Claude Code
agentctl register my-claude --type claudecode --visibility public \
    --config binary=claude --config model=opus --workdir /home/alice/proj

# Codex CLI
agentctl register my-codex --type codex --visibility public \
    --config binary=codex --config model=gpt-5.4 --workdir /home/alice/proj

# OpenCode CLI
agentctl register my-opencode --type opencode --visibility public \
    --config binary=opencode --config model=anthropic/claude-sonnet-4-20250514 \
    --workdir /home/alice/proj

# Pi CLI
agentctl register my-pi --type pi --visibility public \
    --config binary=pi --config provider=anthropic --config model=claude-sonnet \
    --config thinking=high --workdir /home/alice/proj

# oh-my-pi (native ACP entrypoint with real approvals and session continuation)
agentctl register my-omp --type omp --visibility public \
    --config binary=omp --config model=openai/gpt-5.4 \
    --config thinking=high --workdir /home/alice/proj

# Self-hosted HTTP agent: the Hub calls it directly; no runner is involved
agentctl register cluster-llm --type http --mode http-direct \
    --endpoint https://llm.internal:8000 \
    --config baseUrl=https://llm.internal:8000 \
    --config model=qwen3 --config apiKey=sk-xxx

# Demo agent
# ACP-compatible agent (opencode in ACP mode)
agentctl register my-acp --type acp --visibility public \
    --config binary=opencode --config args='["acp"]' --workdir /home/alice/proj \
    --config permission=allow   # allow: auto-approve tool permission requests; deny: reject all

agentctl register demo --type mock --visibility public --config delayMs=5
```

### Adapter notes

- `binary` overrides the executable within the same CLI family. It does not make argument formats or model names compatible across different agent CLIs.
- `--workdir` sets an independent working directory for each `claudecode`, `codex`, `opencode`, `pi`, `omp`, or `acp` agent. It takes precedence over the older `--config workdir=...` spelling. The directory must already exist and is never created automatically. One Runner can host agents in separate directories:
  ```bash
  agentctl register planner --type codex --config binary=codex --workdir ~/workspaces/planner
  agentctl register backend --type codex --config binary=codex --workdir ~/workspaces/backend
  ```
  Each agent starts in its own directory and the caller can schedule them independently through MCP. When they share files, assign ownership explicitly so concurrent changes do not overwrite one another.
- Claude Code permission prompts can block headless execution. The adapter does not inject `--dangerously-skip-permissions`; the host owner must explicitly assess and configure any permission override through `args`.
- Codex uses `exec --json` for new threads and `exec resume <thread-id>` for subsequent turns. Prompts are sent through stdin. Extra `args` must be valid for both commands when multi-turn chat is required.
- Codex sandbox, permission, user-configuration, and Git-repository checks are not bypassed automatically. Any override, such as `--skip-git-repo-check`, is an explicit host-owner security decision.
- OpenCode model names use the `provider/model` form and must be available in the OpenCode configuration on the runner host.
- oh-my-pi uses `omp acp`: `approvalPolicy=ask` maps to `--approval-mode always-ask` and forwards real `session/request_permission` requests; `never` maps to `yolo`; AI-assisted approval is not supported. This adapter does not read or rewrite OMP's local `mcp.json`; Registry MCP is injected through ACP client parameters per turn.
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

Event types include `text`, `thinking`, `tool_call`, `tool_result`, `approval_request`, `approval_resolved`, `result`, `error`, and `status`. Tool calls and results share `toolCallId`, so clients can merge output and status into one operation. The final `end` frame contains the turn ID, registry session ID, and terminal status:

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
| An agent needs a new name | Update `name` through `PATCH /api/v1/agents/{id}` or the desktop edit dialog. |

Owners can edit the agent name, description, visibility, connection configuration, and execution policy through the web console or `PATCH /api/v1/agents/{id}`. Agent type and connection mode are immutable.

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
    --config binary=claude --workdir /home/alice/proj \
    --runner-dir ~/runners/claude-runner

agentctl register my-codex --type codex \
    --config binary=codex --workdir /home/alice/proj \
    --runner-dir ~/runners/codex-runner
```

When `--runner-dir` is supplied, registration binds the agent to the runner ID stored in `<runner-dir>/runner.json`, creating the ID in advance if necessary. Only the matching runner may then claim that agent. Without an explicit binding, any eligible runner for the same owner may claim it.

Additional rules:

- `register --runner-dir` must match the target runner's `--data-dir`.
- Each runner can use `--claim-filter` to restrict claimable agent names with a regular expression.
- Multiple runners belonging to one user may share a runner key; runner binding determines agent ownership within that runner scope.

## 10. Desktop Local Workspace and Parallel Comparison

> For per-feature desktop instructions, see the [desktop user guide (Chinese)](../desktop/docs/usage.md). The in-app Documentation link opens the matching section directly.

The desktop Worktree, Diff, Merge, and PTY features operate only on the local Linux desktop. They do not go through the Hub, and local paths, diffs, and terminal output are never uploaded to a remote service.

1. Open **Workspace** and add one or more local Git repositories. The project list on the left switches between them, and each project keeps its own worktrees.
2. Click **New** to create an isolated worktree. Enter a new branch name; leave the base empty to use the current `HEAD`.
3. With a worktree selected you can:
   - click **Launch Agent Here** to reuse the quick-start dialog with its `workdir` prefilled;
   - use **Project Changes** to browse staged, unstaged, untracked, and conflicted files by directory, then open a combined diff or a line-numbered per-file diff;
   - use **Project Files** to lazily browse the worktree, inspect Git decorations, and preview text files;
   - click **Open Terminal** to run shell commands in a real PTY;
   - click **Merge to Main Worktree** to merge the current branch back. A dirty target is rejected; conflicts are listed and can be resolved in the terminal or aborted with **Abort Merge**;
   - click **Remove this Worktree** to delete the isolated directory while keeping the Git branch.
4. Open **Parallel Compare**, select at least two online agents, and enter one shared prompt. Each agent gets its own new session, and its streamed answer, thinking, tool output, and approval requests remain inside its own card. Each run can be stopped independently.
5. After completion, open the full session, or open the worktree diff when the agent configuration exposes a local `workdir`.

In remote mode these features still operate on the local desktop. To launch an agent in a worktree, connect the existing local Runner to the remote Hub; files on a remote machine are not exposed to the local Diff view.

The desktop **Group Chats** workspace supports two explicit discussion modes: the default text-only mode, which accepts only agents with verified tool/MCP isolation, and a tools-enabled mode that lets any online registered agent use its configured workdir, tools, MCP connection, and approval policy. Approvals appear on the corresponding member sub-turn. Tools-enabled discussions are not sandboxed: members can execute commands or modify files, concurrent changes are not merged or rolled back, and the user is responsible for workdir and approval-policy choices.

The terminal Desktop **Project Groups** workspace turns a long-lived project into an orchestrated multi-agent workflow. A project can own multiple repositories; a human configures the leader, developer assignments, an independent reviewer, and deployment environments. Each developer assignment binds exactly one agent to one repository; when one agent owns multiple repositories, the human adds another assignment. A project-level unified `workspaceRoot` is configured first and inherited by new developer agents, who may override it with their own `workspaceRoot`. Each assignment stores the agent work directory plus a safe relative `projectSubpath`, and Hub derives the long-lived `(Agent, Repository)` worktree path from them. A project group may start with only a leader. The leader must be selected from existing agents or newly created by a human. Non-leader agents can reuse existing agents or choose to create a new reviewer/developer agent inside the project dialog, specifying type, binary, model, workdir, approval policy, and description (with an auto-generated editable name and Agent description); saving reuses QuickStart / Runner to create them. The leader clarifies a requirement with the human, proposes a team plus task plan that the human must confirm, and only then creates proposed new agents, dispatches development turns, verifies pushed task branches with read-only checks, coordinates leader and reviewer approval, and merges approved branches through Hub-managed Git operations. Disagreements and merge-conflict fixer selection are resolved by the human. A deployment webhook publishes a verification branch and the human performs final functional verification. No shared filesystem is required: agents deliver code by pushing task branches to repository remotes. Waiting for humans, approvals, or dependencies is not treated as a stall; stalled attempts are retried at most twice and can be canceled at task or requirement scope. See the [project group design](superpowers/specs/2026-12-19-project-group-orchestration-design.md) for the complete state machine and API contract.

## 11. Related Documentation

- [Deployment and operations](deployment.md)
- [Technical design, protocols, and security model](technical-design.md)
- [Web console design](frontend-design.md)
- [GitHub authentication design](github-auth-design.md)
- [OIDC authentication design](oidc-auth-design.md)
- [Private-agent sharing design](user-sharing-design.md)
- [中文使用文档](usage.md)
