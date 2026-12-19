# 每轮文件变更与 Checkpoint 设计

日期：2026-12-19
状态：已实现首版

## 1. 目标

在桌面端工作区中，为每个 Agent Turn 提供独立的文件变更摘要，并支持把本轮修改回滚到 Turn 开始前的工作区状态。

需要解决：

- 不能把整个仓库当前 dirty 文件误认为某一轮 Agent 的修改；
- 多轮修改同一文件时，需要能区分各轮；
- 文件变更卡片需要显示文件数、增删行数、可点击文件列表；
- 需要提供“撤销本轮”能力，且不能影响 Turn 开始前已经存在的工作区修改；
- 所有内置 Agent 都应复用同一套 UI 和 checkpoint 语义。

## 2. 数据流

```text
发送消息前
  ├─ 捕获 Git diff 基线（用于检测本轮变化）
  ├─ 调用 git_checkpoint_capture
  │    └─ 记录当前 dirty/untracked 文件快照
  └─ 保存 checkpointId

Turn 执行
  └─ Agent 修改工作区文件

Turn 完成后
  ├─ 重新读取 Git diff
  ├─ 与发送前基线比较，得到本轮 changed files
  ├─ 通过当前 assistant message 的 turnId 关联变更
  └─ 保存 TurnChange（文件列表、+/-、checkpointId、worktreePath）

UI
  ├─ 在对应 assistant message 底部渲染 TurnChangeCard
  ├─ 点击文件打开右侧 Diff 并定位
  └─ 点击“撤销本轮”调用 git_checkpoint_restore
```

## 3. 数据模型

```ts
interface TurnChange {
  turnId: string
  checkpointId?: string
  worktreePath?: string
  files: GitDiffFile[]
}
```

`TurnChange` 按 `turnId` 保存。当前实现同时写入 `localStorage`，使应用重新打开后仍能在对应历史消息下恢复卡片；checkpoint 内容保存在应用数据目录的 `checkpoints/` 下。

## 4. Checkpoint 语义

checkpoint 不是简单反向 patch，而是记录 Turn 开始前的基线状态：

1. 读取 `git status --porcelain=v1 -z --untracked-files=all`；
2. 对所有 dirty/untracked 文件保存：
   - 相对路径；
   - 是否存在；
   - 文件内容的 base64 快照；
3. 对 rename 记录旧路径不存在、新路径当前内容；
4. checkpoint 记录绑定 `worktreePath`，并拒绝绝对路径和越界路径。

恢复时按本轮 changed files 逐个处理：

- baseline 中存在：写回快照内容，或按 baseline 删除；
- baseline 中不存在：
  - Git 已跟踪文件：`git checkout HEAD -- <path>`；
  - 新文件：删除。

这样既不会覆盖 Turn 开始前已有的工作区修改，也能处理新文件、删除、修改和重命名场景。

## 5. 冲突与安全

- 如果同一 Worktree 的其它 Turn 也修改了相同文件，当前 Turn 的撤销会被拒绝，提示先撤销后续轮次。
- 所有路径都必须位于 checkpoint 的 Worktree 内。
- Git 命令使用参数数组，不拼接 shell。
- checkpoint 写入失败不阻塞发送消息，但该 Turn 不提供撤销按钮。
- 恢复后重新读取 Git diff，刷新右侧变更面板。

## 6. Tauri 命令

- `git_checkpoint_capture(worktreePath, checkpointId)`：捕获 Turn 前基线。
- `git_checkpoint_restore(checkpointId, paths)`：恢复指定文件到 checkpoint 基线。

命令注册在 `desktop/src-tauri/src/lib.rs`，实现位于 `desktop/src-tauri/src/checkpoint.rs`。

## 7. UI 行为

`TurnChangeCard` 位于对应 assistant message 正文下方：

- 显示 `N 个文件变更`；
- 显示总 `+/-`；
- 文件行显示路径与增删行数；
- 点击“查看变更”打开当前 Worktree 的变更面板；
- 点击文件直接定位到该文件 Diff；
- 有 checkpoint 时显示“撤销本轮”。

非工作区对话不渲染该卡片；工作区对话通过 `WorkspaceView` 传入 `turnChanges` 和撤销回调。

### 7.1 工作区变更审查

输入框上方的“工作区变更”卡片提供逐文件和批量审查：

- 单文件“应用”：接受该文件的当前修改，文件保留在工作区，但从待审查列表移除；
- 单文件“拒绝”：使用该文件最早关联 Turn 的 checkpoint 恢复基线，并从待审查列表移除；
- “应用全部”：接受当前列表中的全部文件，保留工作区修改，清空待审查列表；
- “拒绝全部”：按每个文件最早关联的 checkpoint 分组恢复，清空待审查列表；
- 所有文件都应用或拒绝后，工作区变更卡片自动消失；
- 已应用的文件仍属于普通 Git 工作区变更，可在右侧变更面板继续查看、提交或丢弃。
