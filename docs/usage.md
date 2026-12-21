# Zinta — 使用文档

> 适用于 `zinta 0.1.x`。部署与运维见 [部署文档](deployment.md)，桌面端使用见 [桌面端使用文档](../desktop/docs/usage.md)。

## 1. 快速开始

### 1.1 启动协作中枢

```bash
zinta hub --addr :7788 --data-dir ~/.zinta
```

默认数据库位于 `~/.zinta/zinta.db`。使用 MySQL 时，在命令中追加 `--mysql-dsn`。

### 1.2 创建用户和 Runner Key

在另一个终端执行：

```bash
zinta --hub http://127.0.0.1:7788 hub admin create-user alice --data-dir ~/.zinta
zinta --hub http://127.0.0.1:7788 hub admin runner-key alice --data-dir ~/.zinta
```

保存返回的用户 Token 和 Runner Key。明文 Token 只在创建时显示。

### 1.3 启动 Runner

在 Agent 主机上：

```bash
mkdir -p ~/.zinta-runner
printf '%s' 'agt_runner_xxx' > ~/.zinta-runner/key
chmod 600 ~/.zinta-runner/key

zinta runner --hub http://127.0.0.1:7788
```

Runner 需要保持运行。一个 Runner 可以托管多个 Agent，不同 Agent 可以使用不同工作目录并并行执行。

### 1.4 注册 Agent

在 Agent 主机上登录并注册：

```bash
zinta login http://127.0.0.1:7788 --token agt_xxx

zinta register my-claude --type claudecode --visibility public \
  --desc "通用编码助手" \
  --config binary=claude --config model=opus \
  --workdir /home/alice/project
```

### 1.5 发现并对话

```bash
zinta discover
zinta ask alice/my-claude "这个 panic 可能是什么原因？"
zinta chat alice/my-claude
```

## 2. CLI 基础

### 凭证与配置

`zinta login <url> --token agt_...` 会验证凭证并保存到 `~/.zinta/config.json`（权限 `0600`）。

配置优先级：命令行参数 > 环境变量 > 配置文件。

| 环境变量 | 用途 |
| --- | --- |
| `ZINTA_HUB` | 覆盖协作中枢地址 |
| `ZINTA_TOKEN` | 覆盖用户 Token |
| `ZINTA_CONFIG` | 自定义配置文件路径 |
| `ZINTA_RUNNER_KEY` | Runner Key |

### 输出与退出码

- 默认输出人类可读表格；`--json` 输出机器可读 JSON。
- `ask` 在终端中流式显示；在管道或重定向场景输出 NDJSON。
- stdout 只输出数据，stderr 输出日志和错误。

| 退出码 | 含义 |
| --- | --- |
| 0 | 成功 |
| 1 | 通用错误 |
| 3 | 未认证或越权 |
| 4 | 不存在 |
| 5 | 冲突或会话忙 |
| 6 | Agent 离线 |
| 7 | 超时 |
| 8 | 触发限流 |

## 3. 常用命令

### 3.1 `discover`

```bash
zinta discover
zinta discover --owner alice
zinta discover --type claudecode
zinta discover --status online
```

### 3.2 `ask`

```bash
zinta ask alice/my-claude "解释这段代码"
zinta ask alice/my-claude "继续上一个话题" --session cs-7f3a9c
```

回复完成后，stderr 会提示 `sessionId`，可用于继续同一会话。

### 3.3 `chat`

```bash
zinta chat alice/my-claude
```

| 输入 | 作用 |
| --- | --- |
| 任意文本 | 发送并流式回复 |
| `/new` | 下一轮开启新会话 |
| `/sessions` | 列出该 Agent 的会话 |
| `/session <id>` | 切换到指定会话 |
| `/exit` | 退出 |
| `Ctrl-C` | 停止当前回复，不退出 REPL |

### 3.4 `register`、`unregister` 与执行预算

```bash
zinta register <name> --type <type> [--visibility private|public] [--desc "..."] \
  [--mode ws-connector|http-direct] [--endpoint <url>] [--config k=v]... \
  [--runner-dir <path>] [--max-turns N] [--max-duration 30m]

zinta unregister <name> [--force]
zinta policy set <owner/name> [--max-turns N] [--max-duration 30m]
zinta policy clear <owner/name>
```

- `--config` 可重复，值支持 JSON 字面量。
- 注册前，如果本机 Runner 正在运行，会先做本机检测；成功后 Agent 会被 Runner 自动认领。
- `--runner-dir` 默认是 `~/.zinta-runner`，同一台主机运行多个 Runner 时需要指定。
- 注销时若存在活跃会话，需要加 `--force`。

### 3.5 `sessions` 与 `api-key`

```bash
zinta sessions list [--agent alice/my-claude]
zinta sessions show cs-7f3a9c
zinta sessions close cs-7f3a9c
zinta sessions delete cs-7f3a9c
zinta sessions share cs-7f3a9c --ttl 24h
zinta sessions unshare cs-7f3a9c

zinta api-key create laptop
zinta api-key create mcp-readonly --scope mcp:read
zinta api-key list
zinta api-key delete k-xxxx
```

- `close` 会暂停会话并保留记录；`delete` 会删除会话及其历史，不可恢复。
- `share` 生成只读分享链接，默认 24 小时，最长 720 小时。
- `--scope mcp:read` 只允许查看 Agent；`--scope mcp:chat` 允许对话、派发、查询和取消。不设置 scope 时拥有完整 MCP 权限。

### 3.6 登录与版本

```bash
zinta login http://127.0.0.1:7788 --token agt_xxx
zinta logout
zinta version
```

## 4. MCP 协作

任何支持 Streamable HTTP MCP 的 Agent 都可以连接协作中枢的 `/mcp`，发现其他 Agent、讨论方案并派发工作。调用方使用自己的凭证，无需安装 `zinta`。

由本项目 Runner 执行的 Agent 会自动获得当前调用者的 MCP 连接，无需手工配置。外部启动的 Agent 需要手动添加，例如：

```bash
claude mcp add --transport http zinta https://hub.example.com/mcp \
  --header "Authorization: Bearer agt_xxx"
```

### 4.1 可用工具

| 工具 | 作用 |
| --- | --- |
| `list_agents` | 查看当前用户可见的 Agent |
| `get_agent` | 查看单个 Agent 的信息 |
| `chat` | 发起同步对话，返回结果和 `sessionId` |
| `start_chat` | 异步派发任务，立即返回 `turnId` 和 `sessionId` |
| `get_turn` | 查询任务状态和最终结果 |
| `get_turn_events` | 分页读取任务阶段输出 |
| `cancel_turn` | 取消正在执行的任务 |

### 4.2 组织协作

1. 用 `list_agents` / `get_agent` 了解可用 Agent 的职责和状态。
2. 用 `chat` 讨论方案；向同一个 Agent 追问时传入上次的 `sessionId`。
3. 用 `start_chat` 派发耗时工作，保存返回的 `turnId`。
4. 用 `get_turn` 查询状态，用 `get_turn_events` 查看阶段输出。
5. 任务完成后，可把结果交给其他 Agent 评审，或继续同一会话。

`idempotencyKey` 可用于网络重试，最长 128 字节；相同 key 搭配不同内容会返回冲突。

### 4.3 状态、取消与并发

- `queued` / `streaming` 表示尚未结束；`done` / `error` / `canceled` / `timeout` 是终态。
- 调用方断开连接不会停止已提交的工作；需要主动调用 `cancel_turn`。
- 同一 Agent 的任务按顺序执行，不同 Agent 可以并行。
- 多个 Agent 修改同一工作目录时，由调用方协调写入顺序。

### 4.4 权限与 OAuth

- `mcp:read` 只能查看 Agent 元数据。
- `mcp:chat` 可以进行对话、派发、查询和取消。
- 查询或取消任务记录时，当前用户必须拥有对应会话。

支持 MCP OAuth 的客户端可以只配置 `https://hub.example.com/mcp`。客户端会根据 401 响应发现授权入口，通过浏览器完成授权并获取临时令牌；静态 Bearer Token 仍然可用。

## 5. Web 管理面板

协作中枢内置 Web 管理面板，访问 `https://hub.example.com/ui/` 即可使用；本地默认为 `http://127.0.0.1:7788/ui/`。

### 登录

支持：

- 用户名 Token 或管理员 Token 登录
- GitHub 登录（协作中枢配置 GitHub OAuth 后显示）
- OIDC / SSO 登录（配置后显示）

凭证只保存在当前浏览器。

### 普通用户

- 查看概览和可用 Agent
- 检查、编辑或删除自己的 Agent
- 管理 Agent 的执行预算
- 将私密 Agent 分享给指定用户
- 管理自己的 API Key 和 MCP 权限
- 查看会话、回放历史、停止回复和生成只读分享链接

### 管理员

管理员还可以查看：

- Runner 连接状态
- 用户列表、启用/禁用和删除用户
- 签发 Runner Key
- 全部用户凭证和吊销操作
- 审计记录

## 6. Agent 类型配置

`--config k=v` 用于传递各 Agent 类型的配置，均可省略并使用默认值。

| 类型 | 后端 | 主要配置 |
| --- | --- | --- |
| `claudecode` | Claude Code | `binary`、`model`、`workdir`、`timeout`、`args` |
| `codex` | Codex CLI | `binary`、`model`、`workdir`、`timeout`、`args` |
| `opencode` | OpenCode CLI | `binary`、`model`、`workdir`、`timeout`、`args` |
| `pi` | Pi CLI | `binary`、`provider`、`model`、`thinking`、`workdir`、`timeout`、`args` |
| `omp` | oh-my-pi | `binary`、`provider`、`model`、`thinking`、`workdir`、`timeout`、`approvalPolicy`、`args` |
| `http` | OpenAI 兼容 HTTP Agent | `baseUrl`、`apiKey`、`model`、`chatPath` |
| `acp` | 任意 ACP Agent | `binary`、`args`、`workdir`、`permission`、`timeout` |
| `mock` | 演示与测试 | `delayMs` |

### 注册示例

```bash
# Claude Code
zinta register my-claude --type claudecode --visibility public \
  --config binary=claude --config model=opus --workdir /home/alice/project

# Codex
zinta register my-codex --type codex --visibility public \
  --config binary=codex --config model=gpt-5.4 --workdir /home/alice/project

# OpenCode
zinta register my-opencode --type opencode --visibility public \
  --config binary=opencode --config model=anthropic/claude-sonnet-4-20250514 \
  --workdir /home/alice/project

# OpenAI 兼容 HTTP Agent
zinta register cluster-llm --type http --mode http-direct \
  --endpoint https://llm.internal:8000 \
  --config baseUrl=https://llm.internal:8000 --config model=qwen3 --config apiKey=sk-xxx

# oh-my-pi
zinta register my-omp --type omp --visibility public \
  --config binary=omp --config model=openai/gpt-5.4 --config thinking=high \
  --workdir /home/alice/project

# ACP Agent
zinta register my-acp --type acp --visibility public \
  --config binary=opencode --config args='["acp"]' \
  --workdir /home/alice/project --config permission=allow

# 演示 Agent
zinta register demo --type mock --visibility public --config delayMs=5
```

### 配置说明

- `--workdir` 是 Agent 的独立工作目录，必须已存在，不会自动创建。
- Claude Code 在无头模式下遇到权限询问时可能挂起或失败；是否跳过权限由宿主自行决定，风险自负。
- Codex 默认保留原有权限和 Git 仓库检查，不会自动绕过。
- OpenCode 的 `model` 格式为 `provider/model`。
- ACP 的 `permission=allow` 会自动批准工具权限请求；`deny` 会拒绝。
- oh-my-pi 的 `approvalPolicy=ask` 会转发真实审批请求，`never` 会跳过审批。

## 7. 脚本化

提取增量文本：

```bash
zinta ask alice/my-claude "给出迁移步骤" </dev/null \
  | jq -r 'select(.type=="text") | .text' | tr -d '\n'
```

保存完整 NDJSON：

```bash
zinta ask alice/my-claude "跑个健康检查" | tee events.ndjson
```

按退出码处理：

```bash
if ! zinta ask alice/my-claude "ping" >/dev/null; then
  case $? in
    6) echo "Agent 离线，稍后再试" ;;
    8) echo "被限流" ;;
  esac
fi
```

## 8. 同一台主机运行多个 Runner

1. 为每个 Runner 准备独立目录和 Runner Key。
2. 分别启动多个 `zinta runner` 进程。
3. 注册 Agent 时用 `--runner-dir` 指定目标 Runner 的状态目录。

示例：

```bash
zinta runner --hub http://127.0.0.1:7788 --data-dir ~/runners/claude --name claude-runner &
zinta runner --hub http://127.0.0.1:7788 --data-dir ~/runners/opencode --name opencode-runner &

zinta register my-claude --type claudecode --runner-dir ~/runners/claude \
  --config binary=claude --workdir /home/alice/project
zinta register my-opencode --type opencode --runner-dir ~/runners/opencode \
  --config binary=opencode --workdir /home/alice/project
```

## 9. 桌面端、群聊与项目组

桌面端提供本地/远程模式、对话审批、工作区、并行对比、群聊和项目组等功能。完整操作说明见 [桌面端使用文档](../desktop/docs/usage.md)。

群聊和项目组也可以通过 Web 管理面板或桌面端使用；相关入口位于左侧导航。

## 10. 常见问题

| 问题 | 说明 |
| --- | --- |
| `ask` 报 Agent 离线 | Runner 未运行或已断线，请检查 Runner 进程 |
| `ask` 报 `busy` | 同一会话已有进行中的任务，等待结束或开启新会话 |
| 报 `too_many_requests` | 触发限流，稍后重试 |
| 私密 Agent 搜不到 | 只有所有者或被分享用户可以查看和调用 |
| 会话提示已关闭 | 使用 `sessions close` 后不能再发送；需要时开启新会话 |
| MCP 工具没有出现 | 检查 MCP 地址是否以 `/mcp` 结尾、Token 是否有效 |
| 没有 GitHub / SSO 登录按钮 | 协作中枢尚未配置对应登录方式，请查看部署文档 |

## 11. 相关文档

- [部署与运维](deployment.md)
- [桌面端使用文档](../desktop/docs/usage.md)
- [GitHub 登录设计](github-auth-design.md)
- [OIDC 登录设计](oidc-auth-design.md)
- [Web 管理面板设计](frontend-design.md)
- [技术设计](technical-design.md)
