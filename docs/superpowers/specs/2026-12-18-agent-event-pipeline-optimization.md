# Agent Event Pipeline Optimization

## 1. 背景

当前桌面端和 Hub 的 Agent 输入输出链路已经覆盖 Claude Code、Codex、OpenCode、Pi 和 ACP，但 native session ID 的采集存在一个边界问题：

- 多数 Adapter 只在最终的 `result` 事件里携带 native session ID。
- `chatrunner` 也只在 `result` 事件里更新 `nativeID`。
- 如果 Turn 在输出过程中报错、被取消或进程提前退出，已经创建的 native session ID 会丢失。
- 下一轮请求只能重新创建会话，导致上下文无法继续，也会增加一次 Agent 启动开销。

## 2. 本次优化范围

本次只优化现有 Adapter 的事件处理，不新增 Agent 类型，不引入 PTY，不改变 Hub/Runner 协议，不改变数据库结构。

优化内容：

1. 当 Adapter 已知 native session ID 时，在该 Turn 的所有后续事件上携带 `sessionId`。
2. `chatrunner` 从任意事件采集 native session ID，而不只从 `result` 采集。
3. Adapter 的错误退出路径携带最后一个已知 session ID。
4. 覆盖 Claude Code、Codex、OpenCode、Pi、ACP 五类现有 Adapter，并补充回归测试。

## 3. 数据流

优化前：

```text
Agent 事件（通常不含 sessionId）
  -> result 事件（携带 sessionId）
  -> chatrunner 记录 nativeID
```

优化后：

```text
Agent 事件（首个已知 sessionId 开始携带）
  -> chatrunner 持续记录最新 nativeID
  -> result / error / cancel 结束时保存 nativeID
  -> 下一轮使用同一 native session 继续对话
```

## 4. 行为约束

- `sessionId` 为空时保持兼容，不要求所有 Adapter 在首个事件前就知道会话 ID。
- 若后续事件提供新的非空 session ID，以最新值为准。
- `result` 和 `error` 仍然是 Turn 的终态事件；本次不改变事件数量、顺序和 UI 折叠逻辑。
- 取消时仍由 Runner 结束 Turn，但如果取消前已经收到 session ID，会保存该 ID。

## 5. 验收标准

- Claude Code 的 assistant/tool 事件在已知 session ID 后携带 `sessionId`。
- Codex 在 `thread/start` 或 `thread/resume` 后，后续事件和错误事件携带 `sessionId`。
- OpenCode、Pi、ACP 的流式事件和终态错误携带已知 session ID。
- `chatrunner` 在收到 `status`、`text`、`tool_call` 等非终态事件时也能保存 native session ID。
- Turn 因错误或取消结束时，Session 仍保留已发现的 native session ID。
- 现有 Adapter、Runner、ChatRunner 测试全部通过。
