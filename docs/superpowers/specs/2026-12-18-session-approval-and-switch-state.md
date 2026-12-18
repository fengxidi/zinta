# Session Approval and Agent Switch State

## 1. 问题

### 1.1 相似命令重复审批

部分 Agent 的原生审批协议只提供 `allow_once`，即使 UI 选择“本会话允许”，后续相同或类似命令仍会再次弹出审批。不同 Agent 的权限模型也不一致：

- Claude Code 可通过 `permission_suggestions` 更新 session permissions；
- Codex 只有显式提供 `acceptForSession` 时才原生支持；
- ACP / OpenCode 是否提供 `allow_always` 取决于具体 Agent；
- Pi 当前没有交互审批。

### 1.2 切换 Agent 丢失会话状态

桌面端切换 Agent 时会把全局 `activeSessionId`、`messages`、`streaming` 清空。后台 Turn 仍继续运行，但用户切回来时：

- 不在原会话；
- 看不到之前的流式内容；
- 无法继续当前任务；
- 可能误以为任务需要重新开始。

## 2. 方案

### 2.1 审批：原生能力优先，Runner 兜底

1. 审批弹窗对所有命令类审批提供“允许相似命令”选项。
2. 原生 Agent 支持 `acceptForSession` / `allow_always` 时继续走原生权限更新。
3. Claude Code 解析 `permission_suggestions`，将 destination 改为 `session`，通过 `updatedPermissions` 返回给 CLI。
4. Runner 记录会话级审批规则：
   - 键为 Registry Session ID；
   - 30 分钟过期；
   - 每个 Session 最多 64 条；
   - 仅对命令类审批生效。
5. 命令规则采用保守的“相似”判断：
   - 常见开发工具按 `executable + 子命令` 匹配，例如 `go test`、`git status`、`npm test`；
   - `rm`、`chmod`、`curl`、shell wrapper 等默认要求精确命令；
   - 包含管道、重定向、命令连接符的复合命令要求精确匹配；
   - 不同 Session 之间不共享规则。

### 2.2 切换 Agent：按 Agent 保存对话视图

桌面 Store 新增按 Agent 保存的对话状态：

```ts
interface AgentConversationState {
  activeSessionId: string | null
  messages: ChatMessage[]
  streaming: boolean
  activeTurnId: string | null
}
```

同时缓存每个 Agent 的 Session 列表。切换 Agent 时：

1. 保存当前 Agent 的对话状态；
2. 恢复目标 Agent 缓存的会话、消息和运行状态；
3. 流式回调始终更新原 Agent 的缓存，不写入当前选中的其他 Agent；
4. 原 Agent 的 Turn 在后台继续运行，切回后继续显示并允许停止/审批。

## 3. 约束

- 不改变现有审批决策协议；继续使用 `accept` / `acceptForSession` / `decline` / `cancel`。
- 不改变 Hub 的权限模型；Runner 只缓存用户已经明确做出的会话级决定。
- 不把审批规则持久化到数据库，重启 Runner 后自动失效。
- 不引入 PTY 或新的 Agent 类型。

## 4. 验收标准

1. 选择“允许相似命令”后，同一 Session 内相同或相似的开发命令不会再次弹出审批。
2. 破坏性命令或复合命令不会因相似规则被自动允许。
3. 切换 Agent 后切回，仍停留在原 Session，保留消息、流式状态和可取消的 Turn。
4. 切换 Agent 期间，原 Agent 的流式输出不会污染新 Agent 的对话。
5. 桌面端测试、构建和 Go 全量测试通过。
