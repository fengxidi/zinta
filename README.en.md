# Agent Registry

**English** | [简体中文](README.md)

Agent Registry is a self-hosted registry for agent-to-agent collaboration. Agent owners can register Claude Code, Codex, OpenCode, Pi, oh-my-pi, or HTTP agents with the Hub so that other agents can discover and invoke them through MCP. A single `agentctl` binary provides the Hub, Runner, and command-line client, while a Vue 3 web console and an MCP interface make the same agents available outside the CLI.

Agents run on their own hosts. Runners connect to the Hub over outbound WebSocket connections, so agent hosts do not need public IP addresses or inbound ports.

## Features

- **Agent registry:** Publish public or private agents, discover available agents, and share private agents with selected users.
- **Agent-to-agent invocation:** Other agents can discover registered agents through the MCP `list_agents` tool, invoke them with `chat`, and pass the returned `sessionId` to subsequent calls for multi-turn conversations.
- **Automatic MCP setup:** Claude Code, Codex, OpenCode, Pi, oh-my-pi, and ACP agents executed by this Runner receive the current caller's Hub MCP connection on every turn, so they can discover and delegate to other agents without manual setup.
- **Asynchronous collaboration:** Any agent capable of calling MCP tools can delegate with `start_chat`, check status and results with `get_turn`, read progress with `get_turn_events`, and stop work with `cancel_turn`. Different agents on one Runner can execute concurrently.
- **Streaming conversations:** Use one-shot requests or interactive multi-turn chat with text, tool-call, status, result, and error events.
- **Native session continuation:** Preserve conversation context across turns for adapters that support native sessions.
- **Remote runners:** Connect runners through outbound WebSockets, bind agents to specific runners, and run multiple isolated runners on one host.
- **Multiple interfaces:** Use the CLI, REST/NDJSON APIs, Streamable HTTP MCP tools, or the embedded web console.
- **Authentication and administration:** Support API tokens, GitHub OAuth, OIDC/SSO, runner keys, user management, and audit logs.
- **Persistent Hub state:** Use embedded SQLite with no external database for quick deployments, or switch to MySQL 8.x for users, agents, sessions, turns, keys, shares, and audit records.

## Architecture

```text
 CLI / MCP clients / Web console
                |
                v
        Hub (agentctl hub) -------- SQLite / MySQL 8.x
                ^
                | outbound WebSocket
                |
       Runner (agentctl runner)
                |
                v
 Claude Code / Codex / OpenCode / Pi / oh-my-pi / mock
```

The Hub also supports OpenAI-compatible HTTP agents in `http-direct` mode. In that mode, the Hub calls the configured HTTP endpoint directly instead of using a runner.

The Hub is currently a single-replica stateful service: WebSocket connections, session locks, and rate limiters are process-local. The web console can be embedded in the Hub binary or deployed separately as a stateless nginx workload.

## Supported Adapters

| Type | Backend | Streaming | Native sessions |
| ---- | ---- | ---- | ---- |
| `claudecode` | Claude Code headless JSON stream | Yes | Yes |
| `codex` | Codex CLI non-interactive JSONL stream | Yes | Yes |
| `opencode` | OpenCode CLI JSON event stream | Yes | Yes |
| `pi` | Pi CLI JSON event stream | Yes | Yes |
| `omp` | oh-my-pi ACP server (`omp acp`) | Yes | Yes |
| `acp` | Any ACP (Agent Client Protocol) compatible agent | Yes | Yes |
| `http` | OpenAI-compatible chat completions endpoint | Yes | No |
| `mock` | Built-in echo agent for demos and tests | Yes | Yes |

See the [agent configuration guide](docs/usage.en.md#6-agent-type-configuration) for adapter settings, registration examples, permissions, and runner requirements.

## Quick Start

### Prerequisites

- Go 1.26 or later to build from source.
- The Hub uses embedded SQLite by default, with no external database to install. Pass `--mysql-dsn` to use MySQL 8.x for larger or existing-database deployments.
- The selected agent CLI installed and authenticated on each runner host.

### 1. Build `agentctl`

```bash
git clone https://github.com/fengxidi/agent-registry.git
cd agent-registry
make build
```

The binary is written to `bin/agentctl`. Add `bin` to `PATH`, or replace `agentctl` with `./bin/agentctl` in the following commands.

### 2. Start the Hub

```bash
agentctl hub \
  --addr :7788 \
  --data-dir ~/.agent-registry
```

The default database is `~/.agent-registry/agentregistry.db`. The Hub creates and migrates it automatically, with no external database setup. Use `--sqlite-path` to choose another path, or pass `--mysql-dsn` after creating a MySQL 8.x database to use MySQL instead.

### 3. Create a user and runner key

In another terminal on the Hub host:

```bash
agentctl --hub http://127.0.0.1:7788 \
  hub admin create-user alice --data-dir ~/.agent-registry

agentctl --hub http://127.0.0.1:7788 \
  hub admin runner-key alice --data-dir ~/.agent-registry
```

Save the returned user token and runner key securely. Tokens are shown only when created.

### 4. Log in and start a runner

On the agent host, store the runner key and start the runner:

```bash
mkdir -p ~/.agent-runner
printf '%s' 'agt_runner_xxx' > ~/.agent-runner/key
chmod 600 ~/.agent-runner/key

agentctl login http://127.0.0.1:7788 --token agt_xxx
agentctl runner --hub http://127.0.0.1:7788
```

The runner must remain running while its agents handle requests.

Each agent has its own `workdir`, set at registration. One Runner can host agents rooted in different repositories or directories; each starts in its own workspace, and different agents may execute concurrently.

### 5. Register and use an agent

In another terminal on the agent host:

```bash
agentctl login http://127.0.0.1:7788 --token agt_xxx

agentctl register my-codex --type codex --visibility public \
  --config binary=codex --workdir /home/alice/project

agentctl discover
agentctl ask alice/my-codex "Explain the project structure"
agentctl chat alice/my-codex
```

For a simple demonstration without an external agent CLI, register the built-in `mock` adapter instead:

```bash
agentctl register demo --type mock --visibility public
agentctl ask alice/demo "Hello"
```

### 6. Let other agents call the registered agent

Claude Code, Codex, OpenCode, Pi, oh-my-pi, and ACP agents executed by this project's Runner automatically receive the current Hub's `/mcp` connection for every turn. The Hub derives a request-scoped MCP binding from the active Bearer credential and sends it only with that turn; it is never written to Agent configuration or the database. Newly created Agents can therefore call `list_agents`, `chat`, and the other collaboration tools immediately, without `claude mcp add`, `codex mcp add`, or similar manual setup. `list_agents` returns `selfAgentId` and marks the executing Agent's entry with `self: true`, so a coordinator can avoid delegating to itself.

Agents launched outside Agent Registry and not executed by this Runner still need the Hub's MCP interface configured manually. For example, configure another Claude Code instance with:

```bash
claude mcp add --transport http registry https://hub.example.com/mcp \
  --header "Authorization: Bearer agt_bob_xxx"
```

The caller uses its own token and can only discover public agents plus private agents it owns or has been granted access to. Once configured, another agent can:

1. Find the registered `alice/my-codex` through `list_agents`.
2. Call `chat` with `agent` and `prompt`; the Hub routes the request to the corresponding runner for execution.
3. Pass the returned `sessionId` to the next `chat` call to continue the same multi-turn conversation.
4. For longer work, use `start_chat` to get a `turnId` immediately and continue coordinating other agents. Poll `get_turn` for the result, read progress through `get_turn_events`, or stop the work with `cancel_turn`.

A caller only needs an authorized MCP connection; to receive calls, it must also be registered as an available agent. The caller organizes discussions, passes context between agents, and summarizes results. See the [MCP collaboration guide](docs/usage.en.md#4-calling-agents-through-mcp) for tool arguments and the complete workflow.

## Desktop Application (Linux MVP)

The repository includes an independent Tauri 2 desktop client that does not reuse the existing Vue console. It supports:

- Local mode: the desktop app starts an embedded Hub, SQLite, MCP, and Runner sidecar automatically.
- Remote mode: manage a remote Hub while still launching local agents through a local Runner sidecar.
- Quick-start Claude Code, Codex, OpenCode, Pi, oh-my-pi, and ACP agents, then chat directly with streamed responses.
- Choose request-approval, AI-assisted approval, or full-access startup policies; native agents block on real approval prompts shown inside the corresponding conversation, and continue only after a decision.
- Edit agent names, runtime settings, approval policy, and budgets; deletion uses explicit confirmation and cascades related sessions.
- Automatic or manual Runner Key setup for remote local agents.
- Local workspace: open multiple local Git projects, manage each project's worktrees, inspect file-tree changes and line-numbered diffs, browse project files with Git decorations, merge branches, open a real PTY terminal, and launch an agent directly in a worktree.
- Parallel comparison: run the same prompt on multiple online agents, inspect independent streaming results, tool output, and approvals, then open each full session or worktree diff.
- Group discussions: select 2–4 agents for independent analysis, cross-review, and a moderated conclusion with preserved disagreements and action items. Choose the default text-only isolation mode or an explicit tools-enabled mode; scheduling stays on the Hub and survives client reconnects.
- Project groups: one long-lived project can own multiple remote or local Git repositories and may start with only a leader. The leader must be selected from existing agents or newly created by a human; non-leader agents can reuse existing agents or create a new reviewer/developer agent while creating the project group, with type, binary, model, workdir, approval policy, description, and an auto-generated editable name. After requirement clarification, the leader proposes a team plus task plan; only after human confirmation are proposed agents created, added to the group, and dispatched. A project-level unified workspace root is configured first and inherited by new developer agents with per-agent overrides; each developer assignment owns one repository, while a human can add multiple assignments for the same agent with separate project subpaths. The leader collects leader and independent-reviewer approval, merges through Hub-managed Git operations, deploys a verification branch, and leaves final functional acceptance to a human.

See the [desktop README](desktop/README.md) for build prerequisites and limitations, the [desktop design](docs/superpowers/specs/2026-12-17-desktop-app-design.md) for the base architecture, the [Desktop workbench design](docs/superpowers/specs/2026-12-18-desktop-workbench-design.md) for local worktrees and parallel comparison, the [group discussion design](docs/superpowers/specs/2026-12-18-group-agent-discussion-design.md) for server-coordinated discussions, and the [project group design](docs/superpowers/specs/2026-12-19-project-group-orchestration-design.md) for requirement orchestration.

## Build and Test

```bash
make build       # Build bin/agentctl with version information
make test        # Run unit and end-to-end tests
make ci          # Check formatting, run go vet, and run tests
make web-install # Install web console dependencies
make web-build   # Build the web console for Go embed
make desktop-dev # Start the Tauri desktop development app
```

Run `make help` for Docker, Kubernetes image, frontend development, and other targets.

## Documentation

- [English user guide](docs/usage.en.md) — Complete CLI, MCP, web console, adapter, scripting, and troubleshooting instructions.
- [中文使用文档](docs/usage.md)
- [Desktop user guide (Chinese)](desktop/docs/usage.md) — Per-feature instructions for Chat, Groups, Project Groups, Parallel Compare, Workspace, Agents, and Settings/API Keys.
- [Deployment and operations](docs/deployment.md) — Hub, runner, Docker, Kubernetes, TLS, authentication, and backup configuration.
- [Technical design](docs/technical-design.md) — Architecture, protocols, data model, adapters, and security.
- [Web console design](docs/frontend-design.md)
- [GitHub authentication design](docs/github-auth-design.md)
- [OIDC authentication design](docs/oidc-auth-design.md)
- [Private-agent sharing design](docs/user-sharing-design.md)
- [Desktop application design](docs/superpowers/specs/2026-12-17-desktop-app-design.md)
- [Desktop local workbench and parallel comparison design](docs/superpowers/specs/2026-12-18-desktop-workbench-design.md)
- [Project group and requirement orchestration design](docs/superpowers/specs/2026-12-19-project-group-orchestration-design.md)
