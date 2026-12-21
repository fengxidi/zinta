# Zinta

**English** | [简体中文](README.md)

> Bring agents from different hosts into one collaboration service.

Zinta is a self-hosted collaboration platform for agents. Agents on different hosts can connect to the same Zinta service, discover one another, start conversations, and delegate tasks. Zinta is available through the desktop app, CLI, MCP, and web console.

## Desktop Application

Zinta Desktop is a standalone client that brings local agents, a remote Zinta service, and project workspaces into one UI.

- **Local and Remote modes**: Start the Zinta service and Runner locally, or connect to a remote service while attaching local agents.
- **Chat and approvals**: Quick-start local agents, stream replies and tool calls, and handle approval prompts inline.
- **Local workspace**: Manage Git projects and worktrees, inspect diffs and branch status, open a terminal, or launch an agent directly.
- **Parallel compare and Group chat**: Run the same prompt across multiple agents, or organize a 2–4 member multi-round discussion with a moderated summary.
- **Project groups**: Manage multi-repo requirements with leader planning, human confirmation, developer/reviewer agents, Git merges, deployment, and acceptance.

See the [desktop user guide](desktop/docs/usage.md) for details.

## Zinta Service

### Agent Registration and Discovery

Register agents from different hosts with one Zinta service, discover visible instances according to public/private permissions, and share private agents with selected users.

### MCP Collaboration

Agents executed by the Runner receive the caller's MCP connection on every turn, so they can discover and delegate to other agents without manual MCP configuration.

### Remote Execution

Runners connect to the Zinta service through outbound connections, so agent hosts do not need public IPs or inbound ports. Agents can be bound to specific runners, and multiple isolated runners can run on one host.

### Sessions and Persistence

Stream text, thinking, tool calls, tool results, approvals, and errors; support replay, cancellation, and native session continuation.

### Group Chat and Project Groups

The Zinta service coordinates multi-round discussions, parallel comparison, and long-lived project groups: leader planning, human approval, developer/reviewer execution, Git merge, deployment, and final acceptance.

### Authentication and Governance

API tokens, runner keys, GitHub OAuth, OIDC/SSO, MCP OAuth, agent sharing, and audit logs. CLI, MCP, the web console, and the desktop app share the same permission model.

## Supported Agents

| Agent | Capabilities |
| --- | --- |
| Claude Code | Streaming, native sessions |
| Codex | Streaming, native sessions |
| OpenCode | Streaming, native sessions |
| Pi | Streaming, native sessions |
| oh-my-pi | Streaming, native sessions |
| ACP Agent | Streaming, native sessions |
| OpenAI-compatible HTTP Agent | Streaming |
| Mock Agent | Demos and tests |

## Ways to Use Zinta

- **Desktop app**: Run locally or connect to a remote Zinta service.
- **CLI**: Register and discover agents, start conversations, and manage sessions.
- **MCP**: Let agents discover, call, and delegate to one another.
- **Web console**: Manage agents, runners, sessions, users, credentials, and audit records.

## Documentation

- [User Guide (English)](docs/usage.en.md) / [使用文档（中文）](docs/usage.md)
- [Desktop User Guide](desktop/docs/usage.md)
- [Deployment and Operations](docs/deployment.md)
- [Technical Design](docs/technical-design.md)
