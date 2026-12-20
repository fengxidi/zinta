# Desktop Workbench Design

## 1. 背景

Agent Registry Desktop 当前已经具备本地/远程双模式、Agent 快捷启动、持久化会话、流式对话、工具调用展示和原生审批代理。本地开发工作流需要补齐隔离 Git Worktree、多个 Coding Agent 并行、原始终端、Diff/Merge 与结果对比。

本设计扩展本地开发工作流，但不把 Agent Registry 改造成 Git 客户端或 IDE。Agent Registry 仍是 Agent 控制面；新增能力只补齐“在隔离工作区里启动、观察、比较并合并多个 Agent 结果”的闭环。

## 2. 目标

首版在 Linux 桌面端提供以下能力：

1. 同时打开多个本地 Git 项目，并在每个项目下管理其 Worktree。
2. 从指定基线创建隔离 Worktree，显示分支、路径、脏状态和变更数量。
3. 在 Worktree 中快捷启动本机 Agent，自动把该 Worktree 作为 Agent 的 `workdir`。
4. 查看 Worktree 的变更文件与统一 Diff，包括已暂存、未暂存和未跟踪文件。
5. 将 Worktree 分支合并回指定目标 Worktree；冲突时保留现场、显示冲突，并允许中止合并。
6. 在桌面端打开真实 PTY 终端，输入原始按键并查看完整终端输出。
7. 选择多个 Agent 对同一提示并行执行，以网格方式同时展示流式回复、思考、工具调用、审批和状态。
8. 从并行结果直接打开对应 Agent 的完整会话，或打开其 Worktree Diff。

## 3. 非目标

- 不实现云端 Worktree、远程文件系统浏览或远程机器终端。
- 不自动提交、推送、创建 PR 或解决冲突。
- 不实现完整代码编辑器、Git Graph、Cherry-pick、Rebase UI。
- 不改变 Hub 的 Agent 注册、会话、Turn 与审批协议。
- 不新增远程 Hub 的文件系统或命令执行 API。
- 首版不实现 macOS/Windows 打包和移动端监控。

## 4. 架构边界

```text
React Desktop UI
  ├─ WorkspaceView ───────────────┐
  ├─ CompareView ── Hub REST/NDJSON ──► 本地或远程 Hub
  ├─ ChatView                     │
  └─ TerminalPane                 │
                                  ▼
Tauri Rust commands（仅本机能力）
  ├─ Git repository / Worktree 管理
  ├─ Diff / Merge / Abort
  ├─ 启动和结束 PTY 子进程
  └─ 把 PTY 输出通过 Tauri event 发回 WebView

Go Sidecar
  ├─ local：Hub + SQLite + MCP + Runner
  └─ remote-runner：本机 Runner 连接远程 Hub
```

选择理由：

- Git、文件系统和 PTY 是明确的桌面本机能力，由 Tauri/Rust 实现可以避免把它们错误地暴露给远程 Hub。
- Agent、会话、流式事件和审批仍全部经由 Hub，保持多用户权限、持久化和跨 Runner 语义一致。
- 远程模式下，工作区和终端操作的是当前桌面机器；要使用这些 Worktree 启动 Agent，仍通过现有“本地 Runner 连接远程 Hub”链路注册，不会冒充远程 Runner 的文件系统。

## 5. 数据模型

所有类型使用 camelCase JSON。

### 5.1 GitWorktree

```ts
interface GitWorktree {
  path: string
  head: string
  branch: string
  isMain: boolean
  isCurrent: boolean
  isDetached: boolean
  dirty: boolean
  changedFiles: number
  ahead?: number
  behind?: number
}
```

### 5.2 GitWorkspace

```ts
interface GitWorkspace {
  repoPath: string
  repoName: string
  currentBranch: string
  currentHead: string
  worktrees: GitWorktree[]
}
```

### 5.3 GitDiffSnapshot

```ts
interface GitDiffFile {
  path: string
  oldPath?: string
  status: string
  indexStatus: string
  worktreeStatus: string
  additions: number
  deletions: number
  binary: boolean
  untracked: boolean
  conflicted: boolean
}

interface GitDiffSnapshot {
  path: string
  branch: string
  head: string
  clean: boolean
  files: GitDiffFile[]
  patch: string
  truncated: boolean
}
```

### 5.4 MergeResult

```ts
interface GitMergeResult {
  ok: boolean
  conflict: boolean
  message: string
  output: string
  conflictFiles: string[]
}
```

### 5.5 TerminalSession

```ts
interface TerminalStartResult {
  id: string
  shell: string
  cwd: string
}
```

终端事件载荷：

```ts
interface TerminalOutputEvent {
  id: string
  data: string
}
```

## 6. Tauri 命令

命令放在独立的 `workspace.rs` 和 `terminal.rs`，由 `lib.rs` 注册。所有 Git 调用使用 `Command::new("git").args([...])`，不经过 shell 拼接。

### 6.1 Worktree 与 Diff

- `git_workspace_open(repoPath)`：校验 Git 仓库，返回 `GitWorkspace`。
- `git_worktree_create(repoPath, branch, base)`：在应用数据目录 `worktrees/<repo-name>/<branch-slug>` 创建 Worktree。分支名先通过 `git check-ref-format --branch` 校验；目标目录必须不存在。
- `git_worktree_remove(path, force)`：删除指定 Worktree，不删除分支；非主 Worktree 才允许删除。
- `git_diff_snapshot(path)`：轻量返回状态、文件统计以及暂存/工作区状态，不生成完整 Patch，确保切换 Worktree 时快速响应。
- `git_combined_diff(path)`：按需生成全部变更 Diff（含未跟踪文件），限制为 2 MiB。
- `git_file_diff(path, filePath, untracked)`：按需返回单个文件 Diff，限制为 2 MiB；前端默认先打开首个变更文件，并缓存最近读取的 Worktree 状态。
- `project_list_directory(worktreePath, relativePath)`：安全读取 Worktree 目录并自然排序，目录优先，单次最多返回 500 项供懒加载。
- `project_read_file(worktreePath, relativePath)`：安全读取文本文件用于预览，单次最多读取 1 MiB，二进制文件不返回内容。
- `git_merge_into(sourcePath, targetPath)`：要求目标 Worktree 干净，使用 `git merge --no-edit <source-branch>`；冲突返回 `conflict=true` 和冲突文件，不自动回滚。
- `git_merge_abort(targetPath)`：执行 `git merge --abort`。

### 6.2 PTY 终端

- `terminal_start(cwd, onOutput, onExit)`：使用 `portable-pty` 创建原生伪终端并启动用户 `$SHELL`（缺省 `/bin/bash`）。设置 `TERM=xterm-256color`、`COLORTERM=truecolor`，工作目录通过 `CommandBuilder::cwd` 设置；输出与退出状态通过命令级 Tauri Channel 返回。
- `terminal_write(id, data)`：向 PTY 主端写入原始字节。
- `terminal_resize(id, cols, rows)`：调用原生 PTY resize 并触发子进程窗口变化。
- `terminal_stop(id)`：结束子进程并清理状态。
- 输出按时间窗口合并后通过 `onOutput` Channel 发送；子进程结束后通过 `onExit` Channel 返回退出码或信号。

应用退出时停止所有终端，避免遗留孤儿进程。

## 7. 安全与边界

1. 所有仓库路径 canonicalize 后必须是目录；Git 命令使用独立参数，不拼接用户输入到 shell。
2. 分支名必须通过 `git check-ref-format --branch`，拒绝 `..`、空格、以 `-` 开头等危险名称。
3. Worktree 创建目录限制在应用数据目录下；移除操作由 UI 明确确认，且主 Worktree 不可删除。
4. Diff 最大 2 MiB，避免大仓库把 WebView 卡死。
5. 合并前强制检查目标 Worktree 干净；冲突不自动提交、不强制覆盖。
6. 终端只能由本地桌面命令启动，不接受远程 Hub 下发；关闭面板或退出应用即结束进程。
7. 不把终端内容、Diff 或本机路径写入 Hub；Agent 的 `workdir` 仍遵循现有 Agent 权限模型。

## 8. 桌面 UI

### 8.1 导航

新增两个一级入口：

- **工作区**：Git Worktree、Diff、合并和终端。
- **并行对比**：多个 Agent 对同一提示并行执行。

对话页保留当前单 Agent 工作流，并增加进入并行对比的入口。

### 8.2 工作区页面

布局为三栏，不重复展示顶部仓库摘要：

1. 左侧两级列表：项目列表显示所有已打开仓库并可切换/移除，顶部提供收起、添加项目和刷新当前项目；下方 Worktree 列表显示当前项目的主/隔离标识、分支、脏状态、路径，支持新建和删除。收起后保留窄轨用于重新展开。
2. 中间对话区：显示当前 Worktree 信息与操作，默认承载 Agent 对话；可选择 Agent、会话和模型，也可切换为真实 PTY 终端。
3. 右侧可调整面板：
   - 顶部 Git 上下文：分支、HEAD、ahead/behind；
   - “项目变更”：文件树显示暂存/未暂存/未跟踪/冲突状态，支持全部 Diff 与单文件 Diff、双栏行号、前后文件切换和自动换行；
   - “项目目录”：懒加载 Worktree 文件树，显示 Git 状态，点击文件预览内容，并可切换到对应 Diff；
   - 面板左边缘可拖动调整宽度，支持双击或按钮收起，宽度与开关状态持久化。

新建 Worktree 使用轻量弹窗，字段为分支名和基线（默认当前分支/HEAD）。删除和合并使用现有自定义确认弹窗。

### 8.3 并行对比页面

1. 选择两个或更多在线 Agent。
2. 输入同一提示并启动；每个 Agent 建立自己的新 Session，并行发起流式请求。
3. 网格中每个卡片独立显示：
   - Agent 名称、状态、耗时；
   - 思考与工具操作折叠组；
   - 流式正文；
   - 本卡片内的审批，不占用其他卡片；
   - 停止按钮。
4. 完成后支持：
   - 在对话页打开该 Agent 的会话；
   - 若 Agent 配置了本地 `workdir`，直接打开该目录的 Worktree Diff。

### 8.4 终端体验

- 采用终端视图（xterm.js），显示 ANSI 颜色、光标和原始交互。
- 选择 Worktree 后自动把终端工作目录切到该路径。
- 支持点击后键盘输入、复制、清屏和关闭。
- 关闭终端或切换页面时结束当前 PTY。

## 9. 与 Agent 快捷启动的衔接

工作区中的“在此启动 Agent”打开现有 Quick Start 对话框，并预填当前 Worktree 路径。创建 Agent 时沿用现有规则：

- 自动生成或手工填写 Runner Key；
- 使用现有 Agent 类型检测；
- 审批策略沿用 `ask`、`ai`、`never`；
- 创建后自动 reconcile 并进入对话。

不新增另一套 Agent 注册路径。

## 10. 验收标准

1. 在任意本地 Git 仓库中可列出主 Worktree 和其他 Worktree。
2. 可创建新分支 Worktree，列表立即显示且不污染原工作目录。
3. 可在 Worktree 内快捷启动 Agent，创建后的 `conn.native.workdir` 指向该路径。
4. 修改文件后 Diff 页面显示文件统计、未跟踪文件和统一 Diff。
5. 合并到干净的主 Worktree 成功；目标有未提交改动时拒绝；冲突时显示冲突文件并可中止。
6. 终端可执行交互命令并看到原始输出，关闭后进程结束。
7. 可选择多个 Agent 并行发送同一提示，各卡片独立流式更新并可分别停止。
8. 并行卡片中的审批只在对应卡片出现并真正回传给对应 Turn。
9. 不新增或泄露 Hub 权限；远程 Hub 不接收本机路径和终端数据。
10. TypeScript 单测、前端构建、Rust 单测与 `cargo check` 通过。

## 11. 后续演进

- 同一任务一键为多个 Agent 自动创建临时 Worktree 和临时 Agent。
- 并排 Diff、跨分支文件级选择合并。
- 自动生成 PR 描述与提交计划，但提交和推送始终要求用户确认。
- macOS/Windows 的 PTY 与路径适配。

## 9. 工作区打开性能

工作区页面采用“保活 + 缓存 + 后台刷新”策略，避免每次切页都重新加载：

1. 工作区首次打开才挂载；之后切换到其他页面时保留组件状态，仅通过 display 隐藏，重新进入立即展示。
2. 项目和 Worktree 信息有 30 秒模块级缓存；再进入时先显示缓存，不等待 Git 进程返回。
3. 已缓存项目只优先刷新当前活动项目；其他项目在切换或显式刷新时才刷新。
4. Rust 侧的 Git Diff、目录读取和文件读取命令通过 blocking 线程执行，不占用 Tauri 主线程。
5. 打开 Worktree 时先展示已有 Diff 快照，再在后台更新，避免网络/文件系统等待阻塞界面。

该策略同时保留选中的 Worktree、右侧面板宽度、展开状态、滚动位置和终端会话。
