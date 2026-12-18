# Runner Session Process Reuse (Phase 1: Codex app-server)

## 1. 目标

在不修改 Hub/Runner 协议、不新增 Agent 类型、不引入 PTY 的前提下，让 Runner 在连续 Turn 之间复用已经启动的 Codex `app-server` 进程，降低每轮启动开销并保持会话连续性。

## 2. 背景

当前 Runner 每次执行 Turn 都调用 `adapter.Open` 和 `ChatStream`，Codex 会启动一个新的 `codex app-server` 进程，完成 `initialize`、`thread/resume` 和 `turn/start` 后再退出。

Orca 的做法是保持会话级 Agent 进程，连续 Turn 直接复用同一进程。对于 Codex，当前项目已经使用相同的 `app-server` JSON-RPC 协议，因此只需要调整进程生命周期，不需要重写协议。

## 3. 范围

### 本次实现

1. Runner 为每个本地 Agent 缓存 Adapter Driver 实例。
2. Codex Driver 为每个 Agent 保留一个 warm `app-server` 会话。
3. 当连续 Turn 的 native session ID、Agent 配置和 MCP binding 匹配时，复用该进程。
4. 以下情况关闭旧进程并按 native session ID 恢复或创建新进程：
   - native session ID 变化；
   - Agent 配置或 MCP binding 变化；
   - 进程异常退出；
   - Turn 被取消；
   - Runner 退出或 Agent 被移除/更新。
5. 不改变 Hub 的 Session/Turn 数据模型，也不改变 Desktop API。

### 非目标

- 不实现多个 warm 进程的 LRU 池；每个 Agent 最多保留一个 warm 会话，避免资源泄漏。
- 不改造 Claude、OpenCode、Pi、ACP 的长连接；它们复用后续同一套 Runner Driver 生命周期。
- 不引入 PTY 或终端 transcript 解析。

## 4. 架构

```text
Hub
  └─ Runner
       ├─ agentGates[agent]：同一 Agent 的 Turn 串行
       ├─ driverCache[agent]：复用 Driver 实例
       └─ Codex Driver
            └─ warmSession
                 ├─ codex app-server 子进程
                 ├─ JSON-RPC client
                 ├─ thread ID
                 └─ MCP/config signature
```

连续 Turn：

```text
Turn 1: 启动 app-server -> initialize -> thread/start -> turn/start -> result
Turn 2: 复用同一 app-server -> turn/start -> result
Turn 3: 进程退出 -> 新进程 -> thread/resume -> turn/start -> result
```

## 5. 生命周期规则

- **复用条件**：同一个 Driver、同一个 native session ID、同一个 Agent 配置签名、同一个 MCP binding。
- **新会话**：`NativeSessionID == ""` 时关闭该 Agent 的旧 warm 会话，启动新进程并建立新 thread。
- **取消**：Turn context 取消时关闭 warm 进程；下一轮使用已保存的 native session ID 恢复。
- **异常退出**：下一次 Turn 检测到进程已退出，自动启动新进程并 `thread/resume`。
- **Agent 移除/配置变化**：Runner 刷新 claims 或再次打开 Driver 时关闭旧 Driver。
- **空闲回收**：warm 进程连续 5 分钟没有新 Turn 时自动关闭，避免长期占用资源。
- **Runner 退出**：关闭所有缓存的 Driver 和其 warm 进程。

## 6. 安全与资源边界

- 每个 Agent 最多一个 warm 进程。
- MCP token 不写入日志、不写入进程参数明文；继续通过环境变量传递。
- 进程仍使用独立 process group，取消和退出时清理整个子进程树。
- 不在 Hub 侧保存进程句柄；远程控制面仍只看到 Session/Turn 事件。

## 7. 验收标准

1. 同一 Codex Agent 的连续两轮 Turn 只启动一次 `codex app-server`。
2. 第二轮直接向同一进程发送 `turn/start`，不再重复 `initialize`/`thread/resume`。
3. 切换 native session ID 或修改配置时旧进程被关闭。
4. Turn 取消或进程异常退出后，下一轮可以重新启动并恢复会话。
5. Runner 退出时不会遗留 Codex 子进程。
6. 现有 Adapter、Runner、ChatRunner、Store 测试全部通过。
