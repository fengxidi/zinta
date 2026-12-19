# Agent Registry Desktop (Linux MVP)

独立桌面客户端，使用 **Tauri 2 + React + TypeScript + 单个 Go Sidecar**。本地模式和远程模式都通过同一个 Hub REST/NDJSON 接口操作 Agent，不依赖现有 Vue 管理界面。

逐功能使用说明见 [desktop/docs/usage.md](docs/usage.md)。应用内每个功能页顶栏的「使用文档」会直接打开对应章节，并可在目录中切换其他功能。

## 功能

- **本地模式**：选择后自动启动一个 Go Sidecar，其中包含 Hub、SQLite、MCP 和本地 Runner；无需用户手工执行 `agentctl hub/runner`。
- **远程模式**：使用 API Token 连接远程 Hub，并可在创建本地 Agent 时自动启动远程 Runner Sidecar。
- **快捷启动 Agent**：支持 Claude Code、Codex、OpenCode、Pi、oh-my-pi、ACP；自动执行本机检测、读取各 CLI 当前配置中的可选模型、注册 Agent、Runner reconcile，并进入对话。
- **Agent 自动互联**：快捷启动的 Agent 在每轮对话中自动连接当前 Hub 的 `/mcp`，可直接发现并调用其他 Agent，无需手工配置；MCP Token 仅随当前 Turn 下发，不写入 Agent 配置或数据库。Pi 使用每轮临时加载的轻量桥接扩展；oh-my-pi 通过 ACP 客户端 MCP 参数接入。
- **Runner Key**：远程模式下可自动签发并复用 Runner Key，也可手工填写。
- **对话**：流式 NDJSON 输出、多轮 Session、历史回放和 Turn 取消；同一 Turn 的多个工具操作合并为默认折叠的工具组，展开后可查看参数和输出；思考过程同样默认折叠，按需展开。
- **真实工具审批**：启动 Agent 时可选择请求批准、AI 协助批准或完全访问；Agent 等待审批时，会在对应对话的消息内显示审批卡片，允许后原生 Agent 才继续执行。
- **API Keys**：位于“设置 → API Keys”分区，查看、创建和删除 user/runner scope 的 Key；远程连接和 Runner Key 配置中提供直达入口。
- **本地工作区**：三栏布局，左侧管理多个本地项目及其 Worktree（可收起为窄轨），中间为可选择 Agent、会话和模型的对话区，右侧为可拖动调整宽度、可收起的“项目变更 / 项目目录”面板；应用全局左侧导航栏也可从顶栏收起。支持文件树变更状态、带行号的单文件/全部 Diff、项目文件预览、真实 PTY 终端以及 Worktree 合并。
- **真实 PTY 终端**：在选中的 Worktree 中打开 xterm.js 终端，使用 `portable-pty` 创建原生伪终端，支持初始尺寸与实时 resize、ANSI 输出、批量事件传输、复制粘贴快捷键、退出状态和重启。
- **并行对比**：同时选择多个在线 Agent 执行同一提示，每个卡片独立显示流式正文、思考、工具输出、审批、耗时和停止按钮；可打开完整会话或对应 Worktree Diff。
- **工作区到 Agent 的闭环**：在 Worktree 中点击“在此启动 Agent”会复用快捷启动弹窗并预填 `workdir`。
- **六套配色主题**：提供三套夜间配色（暖石墨、深海蓝、暮光紫）与三套日间配色（暖纸白、雾海蓝、砂岩橙）；顶栏可快速切换，设置页可查看完整色板，选择会自动保存在本机。
- **安全**：本地 Hub 只监听 `127.0.0.1`；Token、Runner Key 和 profile 文件使用 `0600` 权限。Hub 请求通过 Tauri HTTP 插件从 Rust 后端发出，避免 WebView CORS 限制并保持 NDJSON 流式读取。

## 目录

```text
desktop/
├── src/                  React UI、API 客户端和 Zustand 状态
├── src-tauri/            Tauri 窗口、Sidecar 监督、profile/控制命令、Git Worktree 与 PTY
├── scripts/              构建 Go Sidecar 到 Tauri binaries
└── package.json
```

设计文档：[`../docs/superpowers/specs/2026-12-17-desktop-app-design.md`](../docs/superpowers/specs/2026-12-17-desktop-app-design.md)

本地工作区与并行对比设计：[`../docs/superpowers/specs/2026-12-18-orca-inspired-desktop-workbench.md`](../docs/superpowers/specs/2026-12-18-orca-inspired-desktop-workbench.md)

## 环境要求

- Node.js 20+ 与 npm
- Go 1.26+
- Rust stable（建议先执行 `rustup update stable`；当前验证版本 Rust 1.100.1）
- Linux 图形开发依赖（Ubuntu 22.04/24.04）：

```bash
sudo apt update
sudo apt install -y \
  build-essential curl wget file pkg-config \
  libwebkit2gtk-4.1-dev libgtk-3-dev \
  libayatana-appindicator3-dev librsvg2-dev \
  libxdo-dev
```

> 当前桌面端依赖中没有 `openssl-sys`，不需要安装 `libssl-dev`。如果系统启用了多架构，安装 `libssl-dev` 反而可能触发 `amd64/arm64/i386` 版本必须完全一致的依赖冲突。

Tauri 2 与相关插件使用当前最新兼容版本。仓库级 `.cargo/config.toml` 使用 sparse 镜像，避免受本机失效的全局 Git 镜像影响。

## 开发与构建

```bash
cd desktop
npm install
npm run tauri dev       # 自动构建 Sidecar、启动 Vite 和 Tauri 窗口
```

单独构建 Sidecar：

```bash
npm run sidecar
# 输出：src-tauri/binaries/agentctl-<rust-target-triple>
```

Production bundle：

```bash
npm run build           # TypeScript 检查 + Vite production build
npm run tauri build     # 生成 deb / AppImage
```

Sidecar 路径查找顺序：

1. `AGENTCTL_SIDECAR`
2. Tauri 应用可执行文件同目录的 `agentctl`
3. `desktop/src-tauri/binaries/agentctl-*`
4. 仓库 `bin/agentctl`

## 测试

```bash
npm test                # Vitest：NDJSON、Agent 预设、主题、Worktree 与并行对比辅助逻辑
npm run build           # TypeScript + Vite 构建
cd ..
go test ./internal/desktop ./internal/cli -count=1
```

在缺少 GTK/WebKit 开发包的 CI 环境中，可以只验证 Rust 语法与类型：

```bash
cd desktop
npm run sidecar
cargo fmt --manifest-path src-tauri/Cargo.toml -- --check
# 安装系统依赖后执行完整检查：
cargo test --manifest-path src-tauri/Cargo.toml
cargo check --manifest-path src-tauri/Cargo.toml
```

`tauri.conf.json` 将 Sidecar 声明为 `externalBin`，因此直接在干净工作区执行 `cargo check` 前需要先运行 `npm run sidecar`。使用 `npm run tauri dev/build` 时会自动完成。

## 数据位置

Tauri 应用数据目录下：

```text
<app-data>/local/
├── agentregistry.db
├── admin-token
├── desktop-token
├── runner-key
└── runner/control.sock

<app-data>/remote-runner/
├── runner.json
└── control.sock

<app-data>/worktrees/<repo>/  # 由桌面端创建的隔离 Worktree

<app-config>/profiles.json     # 远程连接配置，0600
```

本地模式生成的 Admin Token、Runner Key 不会展示在界面中；界面只使用自动生成的本地用户 Token。

## 当前限制

- 首版仅支持 Linux；macOS/Windows 在后续版本实现。
- 首版远程认证仅支持 API Token，不包含 GitHub/OIDC 浏览器登录。
- 当前凭证按 `agentctl` 的 Linux 信任模型保存在 `0600` 文件中，后续可切换到桌面系统 Keychain。
- 真实 Agent 执行依赖本机已安装并登录对应 CLI；测试不调用外部模型服务。
- 审批能力由原生 CLI 决定：Codex、Claude Code、ACP/OpenCode、oh-my-pi 的请求批准模式使用真实双向权限协议；Pi 当前不支持交互审批，只能使用完全访问模式。
- Worktree、Diff 和 PTY 始终操作当前桌面机器，不会通过远程 Hub 暴露；远程 Agent 若位于其他机器，无法从本机 Diff 页面读取其文件。
- PTY 后端使用 `portable-pty`：Linux 已作为首版运行环境验证；macOS/Windows 使用同一原生 PTY 抽象，但尚未完成桌面打包验证。

## 群聊与主题讨论

侧栏「群聊」使用当前本地或远程 Hub 的 `/api/v1/groups` 与 `/api/v1/discussions` API。

- 创建群聊，选择 2–4 位在线成员、填写职责并指定主持人。能否加入以服务端 `groups/capabilities` 为准；不支持的类型、旧 Runner 或配置显示具体原因。
- 群聊可选择两种模式：**纯文本（默认）**与**允许工具**。纯文本模式只启用能证明无工具、无 MCP、无启动副作用的 Claude Code（无自定义参数、版本 >= 2.1.92）、oh-my-pi（无自定义参数、OMP 19.x >= 19.6.1）与 Mock；其他类型会显示服务端给出的禁用原因。
- 允许工具模式允许所有当前在线且 Hub 已注册的 Agent 加入（包括 Codex、OpenCode、Pi、ACP），成员使用各自配置的工作目录、工具和 MCP；审批沿用 Agent 自身策略，并显示在对应成员的子 Turn 中。该模式不是沙箱，不会自动回滚修改，也不能阻止多个成员并发修改同一目录。
- 填写话题、公共资料／约束、预期产出，选择 1–2 轮和 1–30 分钟总超时。运行期间可编辑下一次草稿。
- 时间线按轮次与成员快照顺序展示，保留工具操作、折叠思考、审批、执行状态和错误。审批沿用现有对话框，仅作用于相应子 Turn。
- 「停止全部」调用讨论取消接口；切换页面、群聊或连接仅断开订阅，不取消后台任务。NDJSON 从已处理游标重连，初次进入从头回放子事件并按双层序号去重；快照轮询补充状态。收到终态结束帧后停止事件订阅，只有快照出现新事件或活跃修订时才重新订阅；不会跳过未消费的历史事件。
- 终态失败步骤可按服务端额度重试，产生新修订；通过修订选择器查看旧发言与旧总结。「继续追问」关联父讨论，「新话题」启动独立讨论。
- 子会话在只读浮层中分页读取完整 Turn 事件。当前讨论与父讨论链的输入从执行快照恢复，其余输入显示服务端摘要；浮层没有发送消息或审批入口。
- 空闲群聊可编辑或归档，归档后保留历史。导航按模式、连接配置、Hub、用户及凭证的 SHA-256 摘要隔离；仅保存群聊／讨论 ID，不把凭证或聊天内容写入导航存储。
- 使用已有主题变量；向上阅读时不自动滚动，新输出通过按钮提示。

验证：`npm test` 包含群聊事件归并、UI 策略、API JSON／NDJSON 契约和导航隔离测试；`npm run build` 执行 TypeScript 与生产打包。Node 中的静态 UI 测试替换 Markdown 展示组件，不覆盖浏览器 DOMPurify、原生 Tauri 或真实 Agent 执行；这些仍需本地／远程桌面联调。

中断讨论的快照若返回 `canResume: true`，界面提供「继续未完成阶段」，调用 `POST /api/v1/discussions/{id}/resume` 并接收完整的 202 Discussion。是否存在缺失阶段、最新有效执行是否失败等条件由后端判断；前端同时要求状态为 `interrupted`，字段缺失或为 false 时不显示按钮。恢复不会由前端直接重跑成员 Turn。总结重试按相同 `inputHash` 计数；材料变化后生成的新总结独立计算该次数，讨论总调用额度仍适用。
