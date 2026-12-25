# Zinta Desktop (Linux MVP)

独立桌面客户端，使用 **Tauri 2 + React + TypeScript + 单个 Go Sidecar**。本地模式和远程模式都通过同一个 Hub REST/NDJSON 接口操作 Agent，不依赖现有 Vue 管理界面。

逐功能使用说明见 [desktop/docs/usage.md](docs/usage.md)。应用内每个功能页顶栏的「使用文档」会直接打开对应章节，并可在目录中切换其他功能。

## 功能

- **本地模式**：选择后自动启动一个 Go Sidecar，其中包含 Hub、SQLite、MCP 和本地 Runner；无需用户手工执行 `zinta hub/runner`。
- **远程模式**：使用 API Token 连接远程 Hub，并可在创建本地 Agent 时自动启动远程 Runner Sidecar。
- **快捷启动 Agent**：支持 Claude Code、Codex、OpenCode、Pi、oh-my-pi、ACP；自动执行本机检测、读取各 CLI 当前配置中的可选模型、注册 Agent、Runner reconcile，并进入对话。
- **Agent 自动互联**：快捷启动的 Agent 在每轮对话中自动连接当前 Hub 的 `/mcp`，可直接发现并调用其他 Agent，无需手工配置；MCP Token 仅随当前 Turn 下发，不写入 Agent 配置或数据库。Pi 使用每轮临时加载的轻量桥接扩展；oh-my-pi 通过 ACP 客户端 MCP 参数接入。
- **Runner Key**：远程模式下可自动签发并复用 Runner Key，也可手工填写。
- **对话**：流式 NDJSON 输出、多轮 Session、历史回放和 Turn 取消；同一 Turn 的多个工具操作合并为默认折叠的工具组，展开后可查看参数和输出；思考过程同样默认折叠，按需展开。
- **真实工具审批**：启动 Agent 时可选择请求批准、AI 协助批准或完全访问；Agent 等待审批时，会在对应对话的消息内显示审批卡片，允许后原生 Agent 才继续执行。
- **API Keys**：位于“设置 → API Keys”分区，查看、创建和删除 user/runner scope 的 Key；远程连接和 Runner Key 配置中提供直达入口。
- **本地工作区**：三栏布局，左侧管理多个本地项目及其 Worktree（可收起为窄轨），中间为可选择 Agent、会话和模型的对话区，右侧为可拖动调整宽度、可收起的“项目变更 / 项目目录”面板；应用全局左侧导航栏也可从顶栏收起。支持文件树变更状态、带行号的单文件/全部 Diff、项目文件预览、真实 PTY 终端以及 Worktree 合并。
- **真实 PTY 终端与响应式侧栏**：对话页与工作区右上角统一提供工作区菜单和侧边栏开关；工作区菜单依次提供“打开文件目录 / 文件变更 / 终端”，侧边栏支持会话、文件与变更页签，并可拖动边缘调整宽度、双击或点击按钮收起。窗口空间不足时侧栏和面板会自动隐藏或收成窄轨，内嵌文件树改为上下堆叠，不会挤压对话区。从菜单（或 `Ctrl/⌘+J`）可在对话下方展开/收起终端抽屉，拖动上沿调整高度；工作区在选中的 Worktree 中打开文件、变更与终端。终端基于 xterm.js 与 `portable-pty`，支持初始尺寸与实时 resize、ANSI 输出、批量事件传输、复制粘贴快捷键、退出状态和重启。
- **并行对比**：同时选择多个在线 Agent 执行同一提示，每个卡片独立显示流式正文、思考、工具输出、审批、耗时和停止按钮；可打开完整会话或对应 Worktree Diff。
- **工作区到 Agent 的闭环**：在 Worktree 中点击“在此启动 Agent”会复用快捷启动弹窗并预填 `workdir`。
- **十六套内置配色与多套自定义配色**：内置七套夜间配色（暖石墨、深海蓝、暮光紫、落日丁香、曜石电紫、荧光墨黑、生物电蓝）与九套日间配色（暖纸白、雾海蓝、砂岩橙、芝士奶黄、纸白绯红、椒芽皇家、元气草木、羊皮抹茶、杏沙克莱因）；用户还可以自行命名并保存多套自定义配色，配置页面底色、面板色、文字色和强调色。自定义主题会根据底色亮度自动判断日间/夜间模式、派生完整界面语义色并提示文字对比度，保存后出现在顶栏“自定义配色”分组中，全部仅保存在本机。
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

本地工作区与并行对比设计：[`../docs/superpowers/specs/2026-12-18-desktop-workbench-design.md`](../docs/superpowers/specs/2026-12-18-desktop-workbench-design.md)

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
# 输出：src-tauri/binaries/zinta-<rust-target-triple>
```

Production bundle：

```bash
npm run build           # TypeScript 检查 + Vite production build
npm run tauri build     # 生成 deb / AppImage
```

构建 AppImage 前，构建机需要安装 `fcitx-frontend-gtk3`、`fcitx5-frontend-gtk3` 和 `ibus-gtk3`；否则 Tauri 打包出的 AppImage 不会包含对应 GTK 输入法模块，运行时将无法使用中文输入法。发布 CI 已安装这些依赖并在上传前校验 AppImage 内的 `im-fcitx.so`、`im-fcitx5.so` 和 `im-ibus.so`。

Sidecar 路径查找顺序：

1. `ZINTA_SIDECAR`
2. Tauri 应用可执行文件同目录的 `zinta`
3. `desktop/src-tauri/binaries/zinta-*`
4. 仓库 `bin/zinta`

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
├── zinta.db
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
- 当前凭证按 `zinta` 的 Linux 信任模型保存在 `0600` 文件中，后续可切换到桌面系统 Keychain。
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

## 项目组

侧栏「项目组」面向长期迭代的项目。创建时先选择「软件开发」或「业务任务」：前者保留 Git 仓库、任务分支、Worktree、diff 审查和合并流程；后者绑定普通业务工作目录，由执行 Agent 把交付文件写入独立输出目录，负责人和独立审查 Agent 只依据任务材料与 Runner 扫描出的交付物清单审查，不需要共享目录。新项目可以只先配置负责人；独立审查和开发 Agent 可以在需求规划阶段由负责人提出，人确认后再创建或加入。负责人可以提出团队提案，但不能直接创建 Agent、移除成员或授予仓库权限。

- 业务任务模式不要求 Git 仓库：项目组绑定 `ProjectGroup.workspaceRoot`，任务使用 `workDir` 和 `outputDir`，Runner 在任务成功后扫描输出目录并回传 `deliverablePaths`。负责人和独立审查 Agent 不接收工作目录，也不读取文件；远程模式下不需要共享文件系统。全部任务通过后直接进入人工验证，返工时不创建分支。
- 软件开发模式下，人创建或选择仓库后，在项目组中填写远程地址或本地 Git 仓库路径（二选一；本地路径支持目录选择），再填写默认分支和集成分支。远程地址用于多主机/远程 Agent 交付；本地路径模式要求 Hub 能直接访问该 Git 仓库，且集成分支未被已有 worktree 检出。
- 项目组先配置统一工作目录 `ProjectGroup.workspaceRoot`；新增开发 Agent 时默认继承该目录，但可以修改为该 Agent 自己的 `workspaceRoot`。一条开发负责项只绑定一个 Agent 和一个仓库；同一 Agent 负责多个仓库时，由人添加多条负责项，同一 `(Agent, Repository)` 不得重复。每条负责项配置项目子路径 `projectSubpath`，最终 worktree 为 Agent 工作目录与项目子路径的拼接结果；同一 Agent 的多条负责项必须共用该 Agent 的工作目录，子路径必须是安全的相对路径且最终目录在项目组内唯一。每个任务使用独立分支 `project/<requirement>/<task>`，Hub 在任务 Turn 中用 workdir 覆盖把 Agent 放进该 worktree；Agent 完成后 push 任务分支，禁止直接 push 集成分支。
- 负责人和独立审查 Agent 使用普通工具执行链路，遵循各自 Agent 配置、工具、MCP 与审批策略；Hub 仍把仓库 diff、检查结果等结构化证据注入审查 Prompt，不再要求二者具备纯文本强隔离能力，因此 Codex 等 Agent 也可担任负责人或独立审查。负责人仍通过受控 Git 服务创建任务分支和合并已批准分支。
- 负责人只能选择已有 Agent 或新建负责人；独立审查和开发 Agent 可选择已有 Agent，或新建独立审查 Agent / 新建开发 Agent，填写类型、Binary、模型、工作目录、审批策略和描述；名称自动生成且可编辑，描述保存为 Agent 介绍，工作目录默认继承项目统一工作目录，模型从 Runner 列表选择，列表不可用时允许手工输入，保存时复用 QuickStart / Runner 创建。计划页会提示并允许手动补加负责人遗漏的独立审查 Agent 或开发 Agent。
- 需求先与负责人讨论，人确认最终需求说明后，负责人先编写整体方案文档；人在界面编辑并确认方案后，负责人才能依据该方案生成“团队 + 任务计划”提案。整体方案保存在 Hub 的 `ProjectRequirement.solutionDocument` 中，并注入后续计划、执行和审查 Prompt；任务记录对应的 `solutionVersion`。每个需求同一时刻只运行一个，任务依赖满足且开发 Agent 空闲时才派发。
- 开发完成后，Hub 校验远程任务分支、运行仓库配置的只读检查，再依次进行负责人审查和独立审查。审查返工不计入自动重试；负责人和审查 Agent 意见不一致时，由人裁决。
- 合并冲突由人选择另一个有仓库权限的开发 Agent 修复；修复分支重新审查和合并，负责人不直接写代码。
- 全部任务通过后，Hub 将分支合入集成分支并创建 `project/<requirement>/verify` 验证分支，然后直接进入人工验证；通过即验收，驳回后负责人重新制定返工计划，仍需人确认。旧项目若仍保留部署环境配置，会继续兼容调用部署 webhook。
- 默认无进展预警 15 分钟、硬停滞 30 分钟；硬停滞取消当前 Turn，自动重试最多 2 次（共 3 次尝试）。等待人工、审批或依赖不计入停滞。支持取消当前任务或整个需求，已推送分支保留。

完整状态机、API 和实现边界见 [项目组与需求编排设计](../docs/superpowers/specs/2026-12-19-project-group-orchestration-design.md)。
