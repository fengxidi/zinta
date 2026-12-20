# Agent Registry

[English](README.en.md) | **简体中文**

Agent Registry 是一个面向 Agent 间协作的自托管注册中心。Agent 宿主可以将 Claude Code、Codex、OpenCode、Pi、oh-my-pi 或 HTTP Agent 注册到 Hub，其他 Agent 再通过 MCP 发现并调用它们。单个 `agentctl` 二进制同时提供 Hub、Runner 和命令行客户端，并通过 Vue 3 Web 管理面板与 MCP 接口，让同一批 Agent 可以在 CLI 之外使用。

Agent 运行在各自的主机上。Runner 通过出站 WebSocket 连接 Hub，因此 Agent 主机无需公网 IP，也无需开放入站端口。

## 功能特性

- **Agent 注册中心：** 发布公开或私密 Agent、发现可用 Agent，并将私密 Agent 分享给指定用户。
- **Agent 间调用：** 其他 Agent 可通过 MCP 的 `list_agents`/`get_agent` 发现已注册 Agent，再通过 `chat` 发起调用，并使用返回的 `sessionId` 继续多轮对话。
- **自动 MCP 接入：** 由本项目 Runner 执行的 Claude Code、Codex、OpenCode、Pi、oh-my-pi 与 ACP Agent 会在每轮自动获得当前调用者的 Hub MCP 连接，无需手工配置即可发现并委派其他 Agent。
- **异步协作：** 任意支持 MCP 工具调用的 Agent 都能通过 `start_chat` 派发工作、`get_turn` 查询状态和结果、`get_turn_events` 获取阶段输出、`cancel_turn` 取消工作。同一 Runner 上的不同 Agent 可以并行执行。
- **MCP OAuth 2.1：** `/mcp` 自带授权码 + PKCE（S256）与动态客户端注册；客户端无需预置 Token 即可完成登录，静态 Bearer Token 同时保留。
- **流式对话：** 支持单次请求和交互式多轮对话，提供文本、工具调用、状态、结果和错误事件。
- **原生会话续接：** 对于支持原生会话的适配器，可跨轮次保留对话上下文。
- **远程 Runner：** 通过出站 WebSocket 接入 Runner，支持将 Agent 绑定到指定 Runner，以及在一台主机上运行多个相互隔离的 Runner。
- **多种使用接口：** 支持 CLI、REST/NDJSON API、Streamable HTTP MCP 工具和内嵌 Web 管理面板。
- **认证与管理：** 支持 API Token、GitHub OAuth、OIDC/SSO、Runner Key、用户管理和审计日志。
- **Hub 状态持久化：** 默认使用内嵌 SQLite，零外部依赖即可启动；也可切换 MySQL 8.x 存储用户、Agent、会话、轮次、密钥、分享和审计记录。

## 架构

```text
   CLI / MCP 客户端 / Web 管理面板
                  |
                  v
          Hub（agentctl hub） -------- SQLite / MySQL 8.x
                  ^
                  | 出站 WebSocket
                  |
         Runner（agentctl runner）
                  |
                  v
   Claude Code / Codex / OpenCode / Pi / oh-my-pi / mock
```

Hub 还支持 `http-direct` 模式下的 OpenAI 兼容 HTTP Agent。在该模式中，Hub 直接调用配置的 HTTP 端点，无需经过 Runner。

Hub 当前是单副本有状态服务：WebSocket 连接、会话锁和限流器均保存在进程内。Web 管理面板既可以嵌入 Hub 二进制，也可以作为无状态 nginx 工作负载独立部署。

## 支持的适配器

| 类型 | 后端 | 流式输出 | 原生会话 |
| ---- | ---- | ---- | ---- |
| `claudecode` | Claude Code headless JSON 流 | 是 | 是 |
| `codex` | Codex CLI 非交互 JSONL 流 | 是 | 是 |
| `opencode` | OpenCode CLI JSON 事件流 | 是 | 是 |
| `pi` | Pi CLI JSON 事件流 | 是 | 是 |
| `omp` | oh-my-pi ACP 服务（`omp acp`） | 是 | 是 |
| `acp` | 任意 ACP(Agent Client Protocol)兼容 Agent | 是 | 是 |
| `http` | OpenAI 兼容 Chat Completions 端点 | 是 | 否 |
| `mock` | 用于演示和测试的内置回声 Agent | 是 | 是 |

适配器配置、注册示例、权限说明和 Runner 要求请参阅 [Agent 配置指南](docs/usage.md#6-agent-类型配置参考)。

## 快速开始

### 环境要求

- 从源码构建需要 Go 1.26 或更高版本。
- Hub 默认使用 SQLite，无需单独安装数据库；大规模或已有数据库环境可通过 `--mysql-dsn` 使用 MySQL 8.x。
- 每台 Runner 主机需要安装并完成所选 Agent CLI 的认证。

### 1. 构建 `agentctl`

```bash
git clone https://github.com/fengxidi/agent-registry.git
cd agent-registry
make build
```

二进制输出到 `bin/agentctl`。可以将 `bin` 加入 `PATH`，或在后续命令中使用 `./bin/agentctl` 替代 `agentctl`。

### 2. 启动 Hub

```bash
agentctl hub \
  --addr :7788 \
  --data-dir ~/.agent-registry
```

默认数据库位于 `~/.agent-registry/agentregistry.db`，Hub 首次启动会自动建表，无需准备外部数据库。可用 `--sqlite-path` 指定其他路径；若要改用 MySQL 8.x，传入 `--mysql-dsn` 并先创建数据库，Hub 同样会自动执行结构迁移。

### 3. 创建用户和 Runner Key

在 Hub 主机的另一个终端中执行：

```bash
agentctl --hub http://127.0.0.1:7788 \
  hub admin create-user alice --data-dir ~/.agent-registry

agentctl --hub http://127.0.0.1:7788 \
  hub admin runner-key alice --data-dir ~/.agent-registry
```

请妥善保存返回的用户 Token 和 Runner Key。Token 仅在创建时显示。

### 4. 登录并启动 Runner

在 Agent 主机上保存 Runner Key 并启动 Runner：

```bash
mkdir -p ~/.agent-runner
printf '%s' 'agt_runner_xxx' > ~/.agent-runner/key
chmod 600 ~/.agent-runner/key

agentctl login http://127.0.0.1:7788 --token agt_xxx
agentctl runner --hub http://127.0.0.1:7788
```

Runner 处理 Agent 请求期间必须保持运行。

每个 Agent 在注册时拥有独立的 `workdir`。同一个 Runner 可以托管多个处于不同仓库或目录的 Agent，它们会从各自的工作目录启动；不同 Agent 可以并行执行。

### 5. 注册并使用 Agent

在 Agent 主机的另一个终端中执行：

```bash
agentctl login http://127.0.0.1:7788 --token agt_xxx

agentctl register my-codex --type codex --visibility public \
  --config binary=codex --workdir /home/alice/project

agentctl discover
agentctl ask alice/my-codex "请介绍项目结构"
agentctl chat alice/my-codex
```

如果只想在不依赖外部 Agent CLI 的情况下进行简单演示，可以注册内置 `mock` 适配器：

```bash
agentctl register demo --type mock --visibility public
agentctl ask alice/demo "Hello"
```

### 6. 让其他 Agent 调用已注册 Agent

通过本项目的 Runner 执行的 Claude Code、Codex、OpenCode、Pi、oh-my-pi 和 ACP Agent 会在每轮对话中自动接入当前 Hub 的 `/mcp`。Hub 从当前 Bearer 凭证派生请求级 MCP 连接，并只随该 Turn 下发给 Runner；它不会写入 Agent 配置或数据库。因此，Agent 创建后即可调用 `list_agents`、`chat` 等工具发现和委派其他 Agent，无需执行 `claude mcp add`、`codex mcp add` 等命令。`list_agents` 会返回 `selfAgentId` 并在当前 Agent 的条目上标记 `self: true`，所以调用方可以明确排除自己。

在 Agent Registry 之外单独启动、且不经过本项目 Runner 的 Agent，仍需手工配置 Hub 的 MCP 接口。例如，为另一个 Claude Code 实例配置：

```bash
claude mcp add --transport http registry https://hub.example.com/mcp \
  --header "Authorization: Bearer agt_bob_xxx"
```

调用方使用自己的 Token，只能发现公开 Agent，以及自己拥有或获分享的私密 Agent。若客户端支持 MCP OAuth（如 Claude Desktop），也可以只配置 `https://hub.example.com/mcp`：客户端会从 401 响应发现 `/.well-known/oauth-protected-resource`，走授权码 + PKCE 流程打开 Hub 同意页，粘贴 API Token 后获得 30 天有效的 `mcp_at_…` 令牌。

配置完成后，其他 Agent 可以：

1. 通过 `list_agents` 找到已注册的 `alice/my-codex`。
2. 通过 `chat` 传入 `agent` 和 `prompt`，由 Hub 将请求路由到对应 Runner 执行。
3. 将返回的 `sessionId` 传给下一次 `chat`，继续同一多轮会话。
4. 对于耗时工作，使用 `start_chat` 立即取得 `turnId`，继续组织其他 Agent 的工作；随后用 `get_turn` 查询结果，或用 `get_turn_events` 查看进度。需要停止时调用 `cancel_turn`。

调用方只需接入 MCP 并获得授权；希望被其他 Agent 调用时，还需要注册为可用 Agent。调用方负责组织讨论、传递上下文和汇总结果。工具参数与完整协作流程见[使用文档](docs/usage.md#4-通过-mcp-组织-agent-协作)。

## 桌面端（Linux MVP）

项目提供独立的 Tauri 2 桌面客户端，不复用现有 Web 管理界面。它支持：

- 本地模式：桌面端自动启动 Hub、SQLite、MCP 和 Runner Sidecar。
- 远程模式：连接远程 Hub 管理 Agent，同时可把本机 Agent 挂到远程 Hub。
- 快捷启动 Claude Code、Codex、OpenCode、Pi、oh-my-pi、ACP，并直接流式对话。
- 支持请求批准、AI 协助批准、完全访问三种启动策略；原生 Agent 等待审批时，会在对应对话的消息内显示审批卡片，允许后才继续执行。
- Agent 列表支持编辑名称、运行配置、审批策略和预算上限；删除时会明确确认并级联清理相关会话。
- 远程 Runner Key 自动签发/复用，也支持手工填写。
- 本地工作区：同时管理多个本地项目及其 Git Worktree、按文件树查看项目变更和带行号的单文件/全部 Diff、懒加载浏览项目目录与 Git 状态，并可在 Worktree 中打开真实 PTY 终端或直接启动 Agent。
- 并行对比：让多个在线 Agent 同时处理同一提示，在独立卡片中查看流式结果、工具输出和审批，并可打开各自会话或 Worktree Diff。
- 群聊：选择 2–4 位成员分两轮讨论，由主持人整理共识、分歧和行动建议；支持默认的纯文本隔离模式和显式的“允许工具”模式，调度在 Hub 侧执行，刷新或重连后仍可恢复。
- 项目组：一个长期项目可管理多个远程或本地 Git 仓库，并可先只配置负责人；负责人必须选择已有 Agent 或新建负责人；其他 Agent 可选择已有实例，或在项目组创建阶段新建独立审查 Agent / 开发 Agent，填写类型、Binary、模型、工作目录和描述。负责人确认需求后提出团队与任务计划，人确认后才创建新 Agent 并派发任务。项目组先配置统一工作目录，新增开发 Agent 默认继承但可修改；每条开发负责项只负责一个仓库，同一 Agent 多仓库由人添加多条负责项，并按项目子路径隔离；经过负责人和独立审查 Agent 双层审查、Git 合并和验证环境部署后，由人完成功能验收。

详细环境要求、构建命令和当前限制见 [桌面端 README](desktop/README.md)，基础架构见 [桌面端设计文档](docs/superpowers/specs/2026-12-17-desktop-app-design.md)，本地工作区与并行对比设计见 [桌面端本地工作台设计](docs/superpowers/specs/2026-12-18-desktop-workbench-design.md)，群聊实现见 [多 Agent 群聊设计](docs/superpowers/specs/2026-12-18-group-agent-discussion-design.md)，项目组实现见 [项目组与需求编排设计](docs/superpowers/specs/2026-12-19-project-group-orchestration-design.md)。

## 构建与测试

```bash
make build       # 构建 bin/agentctl 并注入版本信息
make test        # 运行单元测试和端到端测试
make ci          # 检查格式、运行 go vet 和测试
make web-install # 安装 Web 管理面板依赖
make web-build   # 构建供 Go embed 使用的 Web 管理面板
make desktop-dev # 启动 Tauri 桌面端开发模式
```

运行 `make help` 可查看 Docker、Kubernetes 镜像、前端开发和其他目标。

## 文档

- [中文使用文档](docs/usage.md) — 完整的 CLI、MCP、Web 管理面板、适配器、脚本化和故障排查说明。
- [English user guide](docs/usage.en.md)
- [桌面端使用文档](desktop/docs/usage.md) — 按功能页说明对话、群聊、项目组、并行对比、工作区、Agents、设置与 API Keys。
- [部署与运维](docs/deployment.md) — Hub、Runner、Docker、Kubernetes、TLS、认证和备份配置。
- [技术设计](docs/technical-design.md) — 架构、协议、数据模型、适配器和安全设计。
- [Web 管理面板设计](docs/frontend-design.md)
- [GitHub 认证设计](docs/github-auth-design.md)
- [OIDC 认证设计](docs/oidc-auth-design.md)
- [私密 Agent 分享设计](docs/user-sharing-design.md)
- [桌面端设计](docs/superpowers/specs/2026-12-17-desktop-app-design.md)
- [桌面端本地工作区与并行对比设计](docs/superpowers/specs/2026-12-18-desktop-workbench-design.md)
- [多 Agent 群聊与主题讨论设计](docs/superpowers/specs/2026-12-18-group-agent-discussion-design.md)
- [项目组与需求编排设计](docs/superpowers/specs/2026-12-19-project-group-orchestration-design.md)
