# Agent Registry Desktop Design

## 1. 背景与目标

现有项目通过 `agentctl` 提供 Hub、Runner、CLI、REST/NDJSON、MCP 和 Vue 管理端。本项目新增一个独立桌面端，不复用现有 Vue 管理界面，并提供两种一等运行模式：

- **本地模式**：用户选择后，桌面端自动启动内置本地服务；该服务包含 Hub、SQLite、本地 Runner 和可用 MCP，不需要用户打开终端。
- **远程模式**：连接已有远程 Hub 进行管理；同时仍可启动本机 Runner，并通过快捷创建流程把本地 Agent 挂到远程 Hub。

首版仅支持 Linux，代码结构避免绑定 Linux-only 的商业逻辑，为后续 macOS/Windows 保留边界，但不承诺首版跨平台打包。

### 1.1 MVP 范围

1. 选择并持久化本地/远程模式。
2. 本地模式自动启动、健康检查、重启和停止单个 Go Sidecar。
3. 远程模式支持连接配置、Token 校验、切换和删除连接。
4. 自动检测并快捷启动六类本地 Agent：Claude Code、Codex、OpenCode、Pi、oh-my-pi、ACP。
5. 远程模式创建本地 Agent 时，Runner Key 支持：
   - 自动签发并复用；
   - 用户手工填写。
6. 本地与远程模式统一提供 Agent 列表、注册、检查、删除、对话、流式事件、会话续接和 Turn 取消。
7. 支持个人 API Key 的列表、创建（user/runner scope）和删除。

### 1.2 非目标

- 首版不实现 macOS/Windows 打包，不实现 GitHub/OIDC 浏览器登录。
- 不把现有 Vue 管理界面嵌入桌面端。
- 不提供 Hub 管理员的用户管理、审计、全局 Runner 监控页面。
- 不把桌面端的对话通道改成 MCP；桌面 UI 使用 REST/NDJSON，MCP 仍面向外部 Agent 调用方。
- 不实现自动更新、代码签名和系统 Keychain；Linux 首版沿用 `agentctl` 信任模型，凭证文件权限为 `0600`。

## 2. 技术栈

| 层 | 选型 |
| --- | --- |
| 桌面壳 | Tauri 2 |
| 前端 | React + TypeScript + Vite |
| 状态 | Zustand |
| Markdown | marked + highlight.js + DOMPurify |
| 本地服务 | Go Sidecar（现有 `agentctl` 二进制） |
| 本地持久化 | 现有 SQLite Store |
| 对话协议 | REST + NDJSON |
| 桌面控制 | Tauri commands + `tauri-plugin-http` + sidecar stdout JSON Lines |
| 测试 | Go testing、Vitest、Rust unit/fmt、Playwright 后续补齐 |

Tauri 只承担进程监督、桌面窗口和系统对话框；Agent Registry 的业务能力留在 Go 中，避免在 Rust 中复制协议和状态机。

## 3. 总体架构

```text
React UI
  ├─ 本地模式 ── Tauri HTTP 插件 / NDJSON ──► http://127.0.0.1:<ephemeral-port>
  └─ 远程模式 ── Tauri HTTP 插件 / NDJSON ──► https://remote-hub
                                         │
Tauri + Rust                             │
  ├─ 启动/停止/重启 Go Sidecar            │
  ├─ 解析 ready JSON Line                 │
  ├─ 保存远程连接配置                      │
  └─ 通过 Unix socket 调用 Runner reconcile/check/status
                                         │
Go Sidecar: agentctl desktop-service ────┘
  ├─ local 模式：Hub + SQLite + Runner + MCP
  └─ remote-runner 模式：Runner
        ├─ Claude Code / Codex / OpenCode / Pi / oh-my-pi / ACP
        └─ 现有 internal/runner 与 adapter 实现
```

桌面端同一时刻只维护一个活动 Sidecar。切换模式或远程连接时停止旧 Sidecar，避免两个 Runner 使用同一控制 socket。

## 4. Go Sidecar 设计

### 4.1 启动入口

新增内部命令：

```bash
agentctl desktop-service --config <path> --parent-stdin
```

配置文件为 JSON，权限 `0600`：

```json
{
  "mode": "local",
  "dataDir": "/home/user/.local/share/ai.agentregistry.desktop/local",
  "listen": "127.0.0.1:0",
  "hubUrl": "",
  "runnerKey": "",
  "claimFilter": ""
}
```

- `mode=local`：启动 Hub、SQLite、MCP 和本地 Runner。
- `mode=remote-runner`：只启动本地 Runner，连接 `hubUrl`，使用 `runnerKey`。
- `--parent-stdin`：Sidecar 读取 stdin，收到 EOF 即取消运行，防止桌面应用崩溃后遗留孤儿进程。
- 凭证不放在命令行参数中。

Sidecar 只向 stdout 输出协议事件，日志只写 stderr。启动成功输出一行：

```json
{
  "event": "ready",
  "mode": "local",
  "url": "http://127.0.0.1:43121",
  "token": "agt_...",
  "controlSocket": "/.../control.sock",
  "pid": 12345
}
```

远程 Runner 的 ready 事件不返回 Hub URL 对应的管理 Token，只返回 `mode`、`controlSocket`、`pid`。

### 4.2 本地模式初始化

`internal/desktop` 在 `<data-dir>/agentregistry.db` 打开 SQLite，先执行与 `hub` 相同的启动恢复：

- `ResetAllOnlineAgents`
- `FailInterruptedTurns`

随后自动初始化本地用户和凭证：

- 用户名：`local`
- 用户 Key 保存到 `<data-dir>/desktop-token`（0600）
- Runner Key 保存到 `<data-dir>/runner-key`（0600）
- Admin Token 保存到 `<data-dir>/admin-token`（0600）

若文件不存在或对应数据库哈希已失效，则生成新 Key 并原子写入。桌面 UI 只获得本地用户 Token，不展示 Admin Token 或 Runner Key。

本地模式中：

1. 监听 `127.0.0.1:0` 获取操作系统分配的空闲端口。
2. 构造现有 `hubws`、`chatrunner`、`hubmcp`、`hubapi`。
3. 在同一进程启动 HTTP Server。
4. 使用已保存 Runner Key 启动 `internal/runner.Runner`。
5. Runner 控制 socket 位于 `<data-dir>/runner/control.sock`。
6. 输出 `ready` 后等待上下文取消并优雅关闭。

### 4.3 远程 Runner 模式

`mode=remote-runner` 使用现有 `internal/runner`：

- `HubURL` 和 `RunnerKey` 来自配置。
- 状态目录为 Sidecar 配置的 `dataDir`。
- 控制 socket 为 `<dataDir>/control.sock`。
- Runner 断线重连、Agent claim、执行与取消全部复用现有实现。

`Runner` 当前在建立连接时读取 claim 集合。快捷创建 Agent 后，桌面端必须触发 `reconcile`：

```json
{"op":"reconcile"}
```

控制 socket 继续支持已有操作：`check`、`reconcile`、`status`。

## 5. 远程连接与 Runner Key

### 5.1 远程连接配置

远程配置保存在 Tauri app config 目录的 `profiles.json`，权限 `0600`：

```json
{
  "id": "profile-uuid",
  "name": "team-hub",
  "hubUrl": "https://hub.example.com",
  "token": "agt_...",
  "runnerKey": "agt_..."
}
```

`runnerKey` 可省略。UI 用 `GET /api/v1/auth/me` 或 `GET /api/v1/agents?limit=1` 校验 Token 后保存连接。

### 5.2 自动或手工 Runner Key

创建本地 Agent 时：

- **本地模式**：Runner Key 由本地 Sidecar 自动管理，不需要用户填写。
- **远程模式**：
  - `auto`（默认）：优先复用 profile 中保存的 `runnerKey`；不存在时调用 `POST /api/v1/api-keys` 创建 `scope=runner` 的 Key，保存明文并启动/更新远程 Runner Sidecar。
  - `manual`：用户填写 Runner Key；校验成功后用于启动 Sidecar，并按“记住”选项保存到 profile。

Runner Key 是 profile 级凭证，不是每个 Agent 一份。同一条桌面 Runner 可以 claim 该用户的多个 Agent，避免重复创建和撤销凭证。

## 6. 快捷启动本地 Agent

### 6.1 支持类型与默认配置

| 类型 | 默认 binary | 额外字段 |
| --- | --- | --- |
| `claudecode` | `claude` | `model`, `args` |
| `codex` | `codex` | `model`, `args` |
| `opencode` | `opencode` | `model`, `args` |
| `pi` | `pi` | `provider`, `model`, `thinking`, `args` |
| `omp` | `omp` | `provider`, `model`, `thinking`, `args` |
| `acp` | 必填 | `args`, `permission` |

所有类型都支持 `name`、`workdir`、`description`、`visibility` 和 `approvalPolicy`。审批策略与 Codex 的权限模式一致：

- `ask`：Agent 执行敏感工具前暂停，在对应 Turn 的消息内展示审批卡片，用户选择允许一次、本会话允许或拒绝后才继续。
- `ai`：使用 Agent 原生 AI 审查；Codex 使用 `approvalsReviewer=auto_review`，Claude Code 使用 `--permission-mode auto`。没有原生 AI reviewer 的适配器不提供该选项。
- `never`：完全访问，不发起人工审批。

各适配器不伪装不存在的权限能力：OpenCode 的 `ask` 模式使用 `opencode acp` 的原生权限请求；oh-my-pi 的 `ask` 模式使用 `omp acp` 的 `session/request_permission`；ACP、OpenCode 和 oh-my-pi 不提供 `ai`；Pi 当前只能选择 `never`，选择交互策略会在启动前明确报错。

`workdir` 必须是当前 Linux 主机上已存在的目录；桌面 UI 提供目录选择器和文本输入两种方式。

### 6.2 创建流程

1. 若当前远程模式尚未启动 Runner Sidecar，先按 Runner Key 方案启动。
2. 调用本地 Runner 控制 socket 的 `check` 操作；失败则在创建前明确提示。
3. 调用当前 Hub 的 `POST /api/v1/agents`，`conn.mode=ws-connector`，`conn.native` 写入适配器配置。
4. 调用 Runner 控制 socket 的 `reconcile`。
5. 轮询 `GET /api/v1/agents/{id}`，等待状态变为 `online`。
6. 成功后选中该 Agent 并直接进入 Chat 页面；若超时，保留 Agent 记录并提示用户查看 Runner 状态。

### 6.3 自动接入当前 Hub MCP

快捷启动的 Agent 不应要求用户手工执行 `claude mcp add`、`codex mcp add` 等命令。实现采用**请求级、单 Turn 注入**：

1. Hub 的 `authUser` 从当前请求的 `Authorization: Bearer` 提取本轮调用者凭证，并派生 `MCPBinding{URL: <external-base>/mcp, Token: <bearer>}`。
2. 该 binding 随 `chatrunner.Request`、Runner WebSocket `execute` 帧和 `adapter.ChatRequest` 传到当前 Turn；Chatrunner 写入当前目标 Agent ID，Adapter 以 `X-Agent-Registry-Agent-ID` 请求头回传。它不写入 `conn.native`、Agent 记录或持久化会话。
3. 各适配器把 binding 合并进本轮原生 MCP 配置，同时保留用户已有 MCP 配置：
   - Claude Code：每轮通过 `--mcp-config=...` 注入 HTTP MCP；Token 通过 `AGENT_REGISTRY_MCP_TOKEN` 环境变量展开，不进入 argv。
   - Codex：每轮通过 `-c mcp_servers.agent-registry.url=...` 与 `bearer_token_env_var` 注入。
   - OpenCode：每轮合并 `OPENCODE_CONFIG_CONTENT.mcp.agent-registry`；`ask` 模式走 ACP 的 `mcpServers`。
   - ACP：在 `session/new` / `session/load` 的 `mcpServers` 中加入 HTTP Server 与 Authorization header。
   - Pi：Pi 没有内置 MCP；Adapter 为当前 Turn 生成 `0600` 临时扩展并用 `--extension` 加载，桥接 Hub 的七个 MCP 工具；Token 仅通过环境变量提供，Turn 结束后删除临时文件。
   - oh-my-pi：通过 `omp acp` 在 `session/new` / `session/load` 的 `mcpServers` 中加入 Registry HTTP Server；当前不读取或改写 OMP 本机 `mcp.json`。
4. `list_agents` 返回顶层 `selfAgentId`，并在当前 Agent 对应的列表中设置 `self:true`；`get_agent` 对自身也返回 `self:true`。因此 Agent 能明确识别自己，不会把自身条目误认为可委派的下游 Agent。通过桌面端快捷启动或 `agentctl register` 创建并由本项目 Runner 执行的 Agent，可在任意一轮直接发现其他 Agent，并通过 `chat`、`start_chat` 等委派工作。调用权限仍严格等于当前 Turn 用户的 Token scope 与 Agent 可见性。
5. 独立启动且不经过本 Runner 的外部 Agent 仍需手工配置 Hub `/mcp`。

## 7. 对话与 Turn

桌面端直接使用现有 REST/NDJSON：

- 首次发送：`POST /api/v1/agents/{id}/messages`
- 继续会话：`POST /api/v1/sessions/{id}/messages`
- 取消：`POST /api/v1/turns/{id}/cancel`
- 历史 Turn：`GET /api/v1/sessions/{id}/turns`
- 事件回放：`GET /api/v1/turns/{id}/events`
- 提交审批：`POST /api/v1/turns/{id}/approvals/{approvalId}`

响应头 `X-Turn-Id`、`X-Session-Id` 用于在第一个事件到达前确定活动 Turn 和 Session。UI 按事件类型处理：

- `text`：追加增量文本。
- `thinking`：追加思考过程；思考过程默认折叠，用户可点击展开或收起。
- `result`：以完整结果替换当前回复。
- `tool_call` / `tool_result`：以 `toolCallId` 合并工具名称、输入、输出和状态；同一 Turn 的多个工具操作统一放入一个折叠组。
- `approval_request`：插入待审批记录，并在所属 Assistant 消息内部显示审批卡片；不占用整个应用，也不阻塞侧栏、顶部导航和其他会话区域。事件在数据库中持久化，重连后可恢复。
- `approval_resolved`：记录最终决定并移除对应消息内的审批卡片。
- `error`：显示错误。
- `end`：结束流并更新状态。

审批链路是真正双向的，而不是仅在前端展示：

1. 原生适配器收到权限请求（ACP `session/request_permission`、Codex app-server request、Claude Code `can_use_tool` control request）。
2. Runner 发出 `approval_request` 事件，并阻塞在 `ChatRequest.Approve` 回调上，原生 Agent 同样保持等待。
3. Hub 持久化该事件并流式转发到桌面端。
4. 用户提交决定后，Hub 校验 Turn 所属 Session 与当前用户，再通过 Runner 控制帧下发 `approval_decision`。
5. Runner 唤醒回调；适配器把决定转换为原生响应，Agent 才继续或拒绝操作；随后发出 `approval_resolved`。
6. Turn 取消、Runner 断开或 Hub 断开都会释放等待，避免永久悬挂。

页面切换或网络断开不取消 Turn；只有“停止”按钮调用 cancel。重新打开会话时通过 Turn 列表和事件回放恢复已持久化内容。

## 8. 桌面 UI 信息架构

视觉采用 **Quiet Workbench**，提供并持久化六套完整配色：夜间包含暖石墨、深海蓝、暮光紫，日间包含暖纸白、雾海蓝、砂岩橙。各主题保持统一的表面层级、圆角、间距和语义状态色，只替换背景、表面、主色、文字及状态强调色；所有组合均保证正文与关键操作的对比度。界面以 15px 为正文基准，元数据不小于 10px，避免低对比灰字与过密微排版；面板、输入框和表格采用统一的圆角与间距节奏。切换入口位于顶栏和设置页，主题选择写入本机 `localStorage`。所有操作图标使用统一描边 SVG；破坏性操作使用自定义确认弹窗，不使用浏览器原生 `confirm`。界面动效控制在 150–240ms，并支持 `prefers-reduced-motion`。

左侧固定导航：

- 模式与连接状态：本地服务 / 远程 Hub。
- 主功能导航：对话、群聊、并行对比、工作区、Agents。
- 底部固定工具：设置（包含 API Keys）；侧栏可收起为图标栏。

### 8.1 对话页

- 左侧/顶部选择 Agent 和 Session。
- 消息区显示用户输入、Markdown 回复、思考过程、工具调用/输出和 Turn 状态；思考和工具组默认折叠，展开后可查看完整内容。
- 待审批时，在对应对话内容中显示 Agent 请求类型、命令/操作详情、工作目录、工具名和原因，并提供允许一次、本会话允许、拒绝和停止 Turn。
- 支持新会话、历史会话、发送、停止、错误重试。
- 流式回复时自动滚动并保留取消按钮。

### 8.2 Agents 页

- 展示可见 Agent。
- 提供“快捷启动本地 Agent”。
- Owner 可编辑名称、描述、可见性、工作目录、Binary/Model、审批策略、额外参数与执行预算；Agent 类型和连接模式保持不可变。
- 支持检查、删除自己的 Agent；删除前明确确认，并通过 `force=1` 级联清理相关会话。
- 创建成功后自动进入 Chat。

### 8.3 设置页与 API Keys 分区

设置页使用分区导航：常规与外观、本地服务、远程连接、API Keys、运行日志。

API Keys 分区支持：

- 显示 key 名称、scope、创建时间、最后使用时间。
- 创建 user key 或 runner key；明文只显示一次。
- 支持删除。
- 从远程连接和 Quick Start 的 Runner Key 区域可直接跳转到该分区。

### 8.4 本地服务与远程连接

- 本地服务状态、地址、PID、重启/停止。
- 远程连接 profile 的新增、编辑、切换、删除。
- 当前活动模式和最近错误。
- Sidecar 日志在“运行日志”分区查看。

## 9. Tauri 命令与进程监督

Tauri Rust 暴露以下命令：

- `start_local_service() -> ReadyInfo`
- `start_remote_runner(request) -> ReadyInfo`
- `stop_service()`
- `service_status() -> ReadyInfo | null`
- `runner_control(request) -> JSON`
- `load_profiles() -> Profile[]`
- `save_profiles(profiles)`
- `pick_directory() -> string | null`

Rust 使用 `std::process::Command` 启动 Sidecar，并保持 stdin 管道打开。Sidecar 崩溃时 Tauri 发出 `service-exit` 事件。重新启动前先终止旧子进程。

Sidecar 路径解析顺序：

1. 环境变量 `AGENTCTL_SIDECAR`。
2. 桌面应用可执行文件同目录下的 `agentctl`。
3. 开发目录 `desktop/src-tauri/binaries/agentctl-*`。
4. 项目构建产物 `bin/agentctl`。

`desktop/scripts/build-sidecar.mjs` 根据 `rustc -vV` 输出的 target triple 构建：

```bash
go build -o desktop/src-tauri/binaries/agentctl-<target-triple> ./cmd/agentctl
```

## 10. 安全与可靠性

- 本地 Hub 仅绑定 `127.0.0.1`，由操作系统分配端口。
- 每次本地启动使用持久化随机 Bearer Token；Admin Token 不暴露给 UI。
- Sidecar 配置、profile、本地 Token 文件权限均为 `0600`，目录权限为 `0700`。
- 配置文件只在 Sidecar 读取后删除；凭证不进入命令行参数。
- Sidecar 收到父进程 stdin EOF 后退出；Tauri 退出时主动 terminate child。
- 同一时刻只运行一个 Sidecar，防止控制 socket 和 Runner ID 冲突。
- 不从前端拼接或执行任意 shell 命令；binary 名称作为参数交给固定 adapter。
- 审批提交必须验证 Turn 所属 Session owner；审批 ID 只能消费一次，且审批决定只沿该 Turn 所属 Runner 连接回传。
- Markdown 使用 DOMPurify 清洗后再渲染，防止 Agent 输出注入。
- 远程 URL 只接受 `http://` 或 `https://`，取消和请求错误在 UI 可见。
- 桌面端所有 Hub HTTP/NDJSON 请求通过 Tauri 官方 HTTP 插件在 Rust 后端执行，避免 WebView CORS 拦截，同时保留流式响应体；capability 仅放行 `http/https` 目标 URL。

## 11. 错误处理

| 场景 | 处理 |
| --- | --- |
| 本地 Sidecar 启动超时/提前退出 | 返回 stderr 摘要，不进入 ready 状态 |
| Hub 不可达或 Token 无效 | 连接对话框显示 API error，不保存无效 profile |
| Runner Key 缺失或失效 | 提示重新自动签发或手工填写 |
| Agent 类型不存在 | 创建前通过 Runner `check` 返回错误 |
| workdir 不存在 | 表单校验并显示明确提示 |
| Agent 创建成功但 Runner 未上线 | 保留记录，显示“离线”，提供重试/reconcile |
| 流中断 | Turn 继续运行；重新加载会话可回放 |
| Sidecar 崩溃 | 发出 `service-exit` 事件，将模式状态改为异常并允许重启 |

## 12. 测试策略

- Go：
  - 本地凭证文件创建、复用和权限测试。
  - `desktop-service` 本地模式：ready 行、`/healthz`、鉴权后的 `/api/v1/auth/me`、优雅退出。
  - `remote-runner` 配置校验和 ready/control socket 冒烟测试。
- TypeScript：
  - NDJSON 流解析的跨 chunk/末尾行/end frame 测试。
  - Agent 预设到 `conn.native` 的转换测试。
  - 类型检查与 Vite production build。
- Rust：
  - ready JSON 解析和 config 序列化单元测试。
  - `cargo fmt --check`；CI 环境安装 Linux WebKit/GTK 依赖后执行 `cargo check`。
- 手工验收：
  - 首次选择本地模式自动生成 SQLite、Token 和 Runner。
  - 快捷启动 mock/真实 Agent 后立即进入 Chat。
  - 远程模式下自动创建 Runner Key、创建 Agent、reconcile 并对话。
  - 手工 Runner Key 路径。
  - 切换模式时旧 Sidecar 被停止。

## 13. 文件布局

```text
desktop/
├── package.json
├── scripts/build-sidecar.mjs
├── src/
│   ├── App.tsx
│   ├── types.ts
│   ├── lib/{api,ndjson,tauri,agentPresets}.ts
│   ├── store/useAppStore.ts
│   └── components/*.tsx
└── src-tauri/
    ├── Cargo.toml
    ├── tauri.conf.json
    └── src/{main,lib}.rs
internal/desktop/
├── config.go
├── bootstrap.go
├── service.go
└── service_test.go
internal/cli/desktop.go
```

## 14. 交付边界

本设计交付一个可构建的 Linux 桌面 MVP 和可独立运行的 Go Sidecar。真实 Claude Code/Codex/OpenCode/Pi/oh-my-pi 的在线执行依赖宿主已安装并登录对应 CLI；自动化测试使用 Go 适配器测试替身与 frontend 单元测试，不调用外部模型服务。

## 15. 扩展：本地工作区与并行对比

后续 Orca-inspired 本地工作流在保持本设计的 Hub 权威边界之上扩展：Tauri/Rust 管理本机 Git Worktree、Diff、Merge 和 PTY；React 增加“工作区”与“并行对比”页面；Agent 执行仍经现有 Hub REST/NDJSON，不新增远程文件系统 API。详见 `docs/superpowers/specs/2026-12-18-orca-inspired-desktop-workbench.md`。
