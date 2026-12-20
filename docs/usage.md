# Agent 注册中心 — 使用文档

> 适用版本:`agentctl 0.1.0-dev`。部署与运维见 [deployment.md](deployment.md)。

## 1. 五分钟快速开始

场景:用户 A 把自己的 Claude Code 挂上中心,用户 B 发现后直接对话。

```bash
# ── 管理员(Hub 主机):先启动 Hub(默认使用本地 SQLite)────────
agentctl hub --addr :7788 --data-dir ~/.agent-registry

# 另开终端,一次性初始化用户和 runner key
# ── 管理员(Hub 主机,一次性)──────────────────────────
agentctl --hub http://hub:7788 hub admin create-user alice --data-dir ~/.agent-registry
#   → token: agt_xxx   (交给 alice)
agentctl --hub http://hub:7788 hub admin runner-key alice --data-dir ~/.agent-registry
#   → runner key        (交给 alice 的 agent 宿主机器)

# ── 用户 A:把本机 claude 挂上中心 ─────────────────────
# 1) 存 runner key
mkdir -p ~/.agent-runner && printf '%s' 'agt_runner_xxx' > ~/.agent-runner/key && chmod 600 ~/.agent-runner/key
# 2) 起 runner(纯出站,保持运行)
agentctl runner --hub http://hub:7788
# 3) 登录并注册 agent(另开终端)
agentctl login http://hub:7788 --token agt_xxx
agentctl register my-claude --type claudecode --visibility public \
    --desc "通用编码助手" --config binary=claude --config model=opus
#   → [local check ok: ...]  registered alice/my-claude (id ag-xxx)

# ── 用户 B:发现并对话 ────────────────────────────────
agentctl login http://hub:7788 --token agt_bob_xxx
agentctl discover
agentctl ask alice/my-claude "这个 panic 可能是什么原因?"
agentctl chat alice/my-claude          # 进入多轮 REPL
```

## 2. CLI 通用约定

**凭证与配置**:`agentctl login <hub-url> --token agt_...` 将凭证写入 `~/.agentctl/config.json`(0600)。

配置优先级:**命令行 flag > 环境变量 > 配置文件**。

| 环境变量 | 用途 |
| ---- | ---- |
| `AGENTCTL_HUB` | 覆盖 Hub URL(CI 场景) |
| `AGENTCTL_TOKEN` | 覆盖用户 token |
| `AGENTCTL_CONFIG` | 自定义配置文件路径 |
| `AGENTCTL_RUNNER_KEY` | runner key(runner 命令) |

**输出约定**

- 默认人类可读表格;`--json` 输出机器可读 JSON。
- 对话类命令(`ask`)默认流式渲染;当 stdout 不是终端(管道/重定向)时自动退化为 **NDJSON 逐行**输出,天然适合脚本。
- stdout 只放数据,stderr 放日志与错误提示。

**退出码**(脚本可分支)

| 码 | 含义 | 码 | 含义 |
| ---- | ---- | ---- | ---- |
| 0 | 成功 | 5 | 冲突/会话忙 |
| 1 | 通用错误 | 6 | agent 离线 |
| 3 | 未认证/越权 | 7 | 超时 |
| 4 | 不存在 | 8 | 触发限流 |

## 3. 命令详解

### 3.1 discover — 发现注册的 agent

```bash
agentctl discover                        # 全部可见(public + 自己的)
agentctl discover --owner alice          # 按 owner(支持 me)
agentctl discover --type claudecode      # 按类型
agentctl discover --status online        # 仅在线
```

### 3.2 ask — 单轮提问(流式回复)

```bash
agentctl ask alice/my-claude "解释这段代码"
agentctl ask alice/my-claude "继续上一个话题" --session cs-7f3a9c
```

- 回复完成后 stderr 会提示 `[sessionId=cs-...]`,用于续话。
- 管道场景输出 NDJSON(事件 + `end` 帧),见 §6。

### 3.3 chat — 多轮 REPL

```bash
agentctl chat alice/my-claude
```

REPL 内命令:

| 输入 | 作用 |
| ---- | ---- |
| 任意文本 | 发送并流式回复 |
| `/new` | 下一轮开新会话 |
| `/sessions` | 列出该 agent 的会话(`*` 标记当前) |
| `/session <id>` | 切换到指定会话 |
| `/exit` | 退出 |
| `Ctrl-C` | **中断当前 turn**(不退出 REPL) |

> turn 与连接解耦:Ctrl-C 通过 `POST /api/v1/turns/{id}/cancel` 取消远端 turn;网络断开不会丢掉 turn,可用 `GET /api/v1/turns/{id}/events` 回放已产生的事件(详见技术设计 §7.1.5)。

### 3.4 register / unregister — 注册与注销(宿主侧)

```bash
agentctl register <name> --type <t> [--visibility private|public] [--desc "..."] \
    [--mode ws-connector|http-direct] [--endpoint <url>] [--config k=v]... \
    [--runner-dir <path>] [--max-turns N] [--max-duration 30m]
agentctl policy set <owner/name> [--max-turns N] [--max-duration 30m]   # hub 强制执行
agentctl policy clear <owner/name>
agentctl unregister <name> [--force]
```

- `--config` 可重复;值支持 JSON 字面量(数组/数字/布尔),如 `--config args='["--flag"]'`、`--config delayMs=5`。
- `--runner-dir` 指定目标 runner 的状态目录(默认 `~/.agent-runner`),用于定位 `control.sock` 做本地预检和触发认领。同一台主机运行多个 runner 时必须指定(见 §9)。
- 注册流程:① 若本机 runner 在运行,经 `control.sock` 做 **Validate+Detect 预检**(失败直接报错,不产生记录);② 创建记录(初始 `offline`);③ 通知本机 runner 立即认领(通常 <1s 变 `online`)。
- runner 未运行时提示 `[runner not running; local detect skipped]`,记录保持 offline,runner 启动后自动认领。
- 注销时若存在活跃会话需 `--force`(级联删除会话与 turn 记录)。

### 3.5 agents / sessions / api-key

```bash
agentctl agents                          # 自己的 agent 全量视图(含 lastCheck、ID)
agentctl sessions list [--agent alice/my-claude]
agentctl sessions show cs-7f3a9c
agentctl sessions close cs-7f3a9c     # 暂停:保留记录,拒绝新消息
agentctl sessions delete cs-7f3a9c    # 删除:连同 turn 与事件,不可恢复(运行中需先停止)
agentctl sessions share cs-7f3a9c --ttl 24h   # 生成只读分享链接(默认 24h,最长 720h)
agentctl sessions unshare cs-7f3a9c           # 撤销链接
agentctl api-key create laptop           # 输出一次性 token
agentctl api-key create mcp-readonly --scope mcp:read   # MCP 只读:mcp:read;可再加 --scope mcp:chat
agentctl api-key list                    # MCP TOOLS 列显示 full / mcp:read / mcp:chat
agentctl api-key delete k-xxxx
```

> `--scope` 只收窄该 key 在 **MCP** 上的工具面：`mcp:read` 允许 `list_agents`/`get_agent`；`mcp:chat` 允许对话、异步派发、执行记录查询和取消。不带 `--scope` 即全量。REST/CLI 仍按 key 原权限工作。

### 3.6 login / logout / version

```bash
agentctl login http://hub:7788 --token agt_xxx   # 验证并保存
agentctl logout
agentctl version
```

## 4. 通过 MCP 组织 Agent 协作

任何支持 Streamable HTTP MCP 工具调用的 Agent，都可以连接 Hub 的 `/mcp` 接口，发现其他 Agent、讨论方案和派发工作。调用方使用自己的凭证，无需安装 `agentctl`；被调用方需要先注册并保持可用。

由本项目的 Runner 执行且适配器受支持时，Claude Code、Codex、OpenCode、Pi、oh-my-pi 和 ACP Agent 会自动接入当前 Hub `/mcp`：Hub 从本轮请求的 Bearer 凭证派生 MCP URL 与 Token，并只在内存和 Runner 控制帧中传给当前 Turn，不写入 Agent 配置或数据库。因此，通过桌面端快捷启动或 `agentctl register` 创建的这类 Agent 无需手工配置即可发现、调用其他 Agent。Pi 没有内置 MCP，Adapter 会在该轮临时加载一个桥接扩展；oh-my-pi 使用 ACP 的客户端 MCP 参数接收同一连接。外部单独启动的 Agent 仍需手工配置。下面以外部 Claude Code 为配置示例：

```bash
claude mcp add --transport http registry https://hub:7788/mcp \
  --header "Authorization: Bearer agt_xxx"
```

接入后可使用以下工具：

| 工具 | 参数 | 返回 |
| ---- | ---- | ---- |
| `list_agents` | `owner?` `type?` | 可见 agent 摘要列表，含 `selfAgentId` 和当前 Agent 条目的 `self:true`(需要 `mcp:read`) |
| `get_agent` | `agent`(owner/name 或 id) | 单个 agent 元数据；当前 Agent 返回 `self:true`(需要 `mcp:read`) |
| `chat` | `agent`、`prompt`、`sessionId?`、`idempotencyKey?` | 等待完整回复，返回 `{result, sessionId, turnId, status}` |
| `start_chat` | `agent`、`prompt`、`sessionId?`、`idempotencyKey?` | 立即返回 `{turnId, sessionId, status, replayed}` |
| `get_turn` | `turnId` | 当前状态、会话 ID，以及终态的 `result`、`error`、`resultTruncated`（如适用） |
| `get_turn_events` | `turnId`、`after?`、`limit?` | `{turnId, sessionId, status, events, nextAfter, hasMore}` |
| `cancel_turn` | `turnId` | 请求停止，返回 `{turnId, sessionId, status: "canceling"}` |

上述五个对话与执行工具都需要 `mcp:chat`。只有 `mcp:read` 的凭证只能查看 Agent 元数据，不能读取对话。查询或取消执行记录还要求当前用户拥有该会话；公开 Agent 的其他用户无法读取你的记录。

- **也可以不做 header,走 OAuth**:Hub 同时是该 MCP 端点的授权服务器,支持动态注册 + 授权码 + PKCE(S256)。客户端只需配置 `https://hub:7788/mcp`,收到 401 后从 `WWW-Authenticate` 发现 `/.well-known/oauth-protected-resource`,再读 `/.well-known/oauth-authorization-server` 完成注册与授权;浏览器会打开 Hub 的同意页,粘贴一个 API token(`agentctl api-key create`)即完成登录,之后客户端拿到 30 天有效的 `mcp_at_…` 令牌,可用 `POST /oauth/revoke` 吊销。静态 Bearer token 仍然有效,两种方式可并存。

### 对话、讨论和派发工作

可以对调用方 Agent 说：“发现擅长这个项目的 Agent，先讨论实现方案，再分别派发开发和验证工作，最后汇总结果。”调用方负责选择参与者、传递各方意见和决定何时结束讨论。

1. 用 `list_agents` / `get_agent` 了解可见 Agent 的职责和状态。
2. 用 `chat` 讨论方案。向同一个 Agent 追问时，传入它上次返回的 `sessionId`。不同 Agent 使用各自的会话，上下文由调用方主动传递。
3. 用 `start_chat` 派发耗时工作，保存返回的 `turnId` 和 `sessionId`。示例工具调用：

   ```json
   {"name":"start_chat","arguments":{"agent":"alice/my-codex","prompt":"实现已讨论的方案，并报告修改和测试结果","idempotencyKey":"feature-42-implementation"}}
   ```

4. 用 `get_turn` 查询状态。`queued` / `streaming` 表示尚未结束，可以隔几秒继续查询；`done` / `error` / `canceled` / `timeout` 是终态。需要查看阶段输出时调用 `get_turn_events`。
5. 执行结束后可以把结果交给另一个 Agent 评审，也可以带原 `sessionId` 继续 `chat` 或 `start_chat`。同一会话一次只运行一轮。

`idempotencyKey` 最长 128 字节。网络重试同一条消息时复用这个值，可以取回原执行 ID；新工作使用新值。相同 key 配不同 prompt 或显式指定不同会话会返回冲突。

### 获取进度与停止工作

`get_turn_events` 是立即返回的快照。`after` 默认 0，表示从头读取；`limit` 默认 100，最多 500。把返回的 `nextAfter` 用作下一次的 `after`。`hasMore=true` 表示还有当前已产生的事件；即使它为 false，只要状态还未结束，之后仍可能产生新事件。达到终态且读完全部页面后才能停止读取。

`get_turn` 的结果摘要最多 64 KiB，截断时明确返回 `resultTruncated=true`；完整输出保留在事件中，可用 `get_turn_events` 分页取得。事件分页按条数限制，单条事件可能包含较长的完整结果。

调用方断开 MCP 或取消等待，不会停止已提交的工作；需要主动调用 `cancel_turn`，然后用 `get_turn` 确认终态。Hub 重启会保留已存储的输出，并将中断的执行标记失败，不会自动恢复进程。当前采用调用方主动查询，任务完成不会自动唤醒已停止运行的客户端。

同一 Runner 上的不同 Agent 可以并行执行，同一个 Agent 的调用仍串行排队。排队期间取消或超时的工作不会启动。Agent 之间应避免形成同步循环等待（例如 A 等 B、B 又等 A）；这类循环会受执行超时限制。若多个 Agent 修改同一工作目录，由调用方协调文件写入顺序。

## 5. Web 管理面板(浏览器)

Hub 内置管理面板(Vue3,静态资源已嵌入 agentctl 二进制),浏览器访问 `https://hub.example.com/ui/` 即可(本地冒烟: `http://127.0.0.1:7788/ui/`)。

- **登录**:三种方式并存——① 「使用 SSO 登录」(hub 配置 OIDC/Keycloak 后显示,按钮名为 `--oidc-name`);② 「使用 GitHub 登录」(配置后显示);③ 输入 token(用户 key `agt_…` 或 hub 的 admin token)。OIDC/GitHub 首次登录自动建号。凭证仅保存在本浏览器 localStorage。
- **普通用户**:概览(可见范围统计 + Hub 版本)、Agents(查看/检查/删除自己的 agent;owner 可编辑配置与执行策略(每会话最大轮数、单轮最长时长);private agent 可「分享」给指定用户)、凭证(自助管理 API key,创建时可勾选 `mcp:read` / `mcp:chat` 限定 MCP 权限)。
- **对话页**:切换会话时自动回放持久化的历史 turns 与事件;运行中可点「停止」取消;顶栏「分享」可生成带有效期的只读会话链接(`/ui/#/shared?token=ss_…`,打开者无需登录,到期自动失效);每次发送带幂等键,重试不会产生重复 turn。
- **admin token**:额外获得 Runners(连接时长/流量/认领列表)、审计(流水查询与过滤)、用户(用户列表、创建用户、禁用/启用、删除(级联)、签发 runner key;一次性 token 复制)、以及凭证页的「全部用户凭证」总览(按用户过滤/吊销任意 key;**不返回也不可回显 token**)。

面板与 CLI/MCP 共用同一套 REST API 与鉴权:页面本身不含数据,所有数据请求都需有效 token;前端源码在 `web/`(开发 `make web-dev`,构建 `make web-build`,产物由 Go embed 提交进仓库)。

## 6. Agent 类型配置参考

`--config k=v` 传给对应驱动,均可省略(取默认值):

> 上述原生 Agent 只要经由本项目 Runner 执行，每一轮都会自动注入当前调用者的 Hub MCP 连接，无需修改各自已有的 MCP 配置；详见 §4。

| 类型 | 说明 | 配置项 |
| ---- | ---- | ---- |
| `claudecode` | Claude Code(headless stream-json) | `binary`(默认 claude)、`model`、`workdir`、`timeout`(默认 10m)、`args`(数组) |
| `codex` | Codex CLI(非交互 JSONL) | `binary`(默认 codex)、`model`、`workdir`、`timeout`(默认 10m)、`args`(数组,≤32) |
| `opencode` | opencode CLI(JSON 事件流) | `binary`(默认 opencode)、`model`(格式 provider/model)、`workdir`、`timeout`(默认 10m)、`args`(数组,≤32) |
| `pi` | Pi CLI(JSON 事件流) | `binary`(默认 pi)、`provider`、`model`、`thinking`、`workdir`、`timeout`(默认 10m)、`args`(数组,≤32) |
| `omp` | oh-my-pi(ACP 服务，`omp acp`) | `binary`(默认 omp)、`provider`、`model`、`thinking`、`workdir`、`timeout`(默认 10m)、`approvalPolicy`(`ask` 默认 / `never`)、`args`(数组,≤32；群聊禁用) |
| `http` | 自托管 HTTP agent(OpenAI 兼容,`--mode http-direct`) | `baseUrl`(必填,默认取 `--endpoint`)、`apiKey`、`model`、`chatPath`(默认 `/v1/chat/completions`) |
| `acp` | 任意 ACP(Agent Client Protocol)兼容 agent | `binary`(必填)、`args`(数组,≤32)、`workdir`、`permission`(`allow` 默认 / `deny`)、`timeout`(默认 10m) |
| `mock` | 内置回显(演示/测试) | `delayMs`(分块延迟,默认 15) |

示例:

```bash
# Claude Code(推荐显式指定模型与工作目录)
agentctl register my-claude --type claudecode --visibility public \
    --config binary=claude --config model=opus --workdir /home/alice/proj

# Codex CLI
agentctl register my-codex --type codex --visibility public \
    --config binary=codex --config model=gpt-5.4 --workdir /home/alice/proj \
    --max-turns 20 --max-duration 30m   # 可选:hub 侧执行预算

# opencode CLI
agentctl register my-opencode --type opencode --visibility public \
    --config binary=opencode --config model=anthropic/claude-sonnet-4-20250514 \
    --workdir /home/alice/proj

# 自托管 HTTP agent(直连,无 runner)
agentctl register cluster-llm --type http --mode http-direct \
    --endpoint https://llm.internal:8000 \
    --config baseUrl=https://llm.internal:8000 --config model=qwen3 --config apiKey=sk-xxx

# oh-my-pi（通过原生 ACP 入口，支持真实审批与会话续接）
agentctl register my-omp --type omp --visibility public \
    --config binary=omp --config model=openai/gpt-5.4 \
    --config thinking=high --workdir /home/alice/proj

# ACP 兼容 agent(以 opencode 的 ACP 模式为例)
agentctl register my-acp --type acp --visibility public \
    --config binary=opencode --config args='["acp"]' --workdir /home/alice/proj \
    --config permission=allow   # allow: 自动批准工具权限请求;deny: 一律拒绝

# 演示用 mock
agentctl register demo --type mock --visibility public --config delayMs=5
```

> `claudecode` 在 headless 下遇到工具权限询问会挂起/失败;是否注入 `--dangerously-skip-permissions`
> 由宿主自行决定:`--config args='["--dangerously-skip-permissions"]'`(安全责任自负)。
> `codex` 使用 `exec --json` 非交互模式,续轮使用 `exec resume <thread-id>`;Prompt 通过 stdin 传入。
> Codex 默认权限与 Git 仓库检查保持不变,适配器不会自动绕过;确有需要时由宿主通过 `args` 自行配置(安全责任自负)。
> `opencode` 使用 `run --format json` 非交互模式;`model` 格式为 `provider/model`(如 `anthropic/claude-sonnet-4-20250514`)。
> `acp` 通过子进程 stdin/stdout 说 ACP(JSON-RPC,每行一条消息):`permission=allow` 时自动批准 agent 的工具权限请求(headless 无人工仲裁,风险由宿主承担);adapter 不提供文件系统与终端能力,agent 请求会被拒绝。
> `omp` 通过 `omp acp` 接入：`approvalPolicy=ask` 映射为 `--approval-mode always-ask` 并转发真实的 `session/request_permission`，`never` 映射为 `yolo`，不支持 AI 协助审批。当前实现不读取或改写 OMP 本机 `mcp.json`，Registry MCP 通过 ACP 客户端参数逐轮注入。
> `--workdir` 是每个 Agent 独立的工作目录，适用于 `claudecode`、`codex`、`opencode`、`pi`、`omp` 和 `acp`；显式参数会覆盖旧的 `--config workdir=...` 写法。目录必须已存在，不会自动创建。同一个 Runner 可以为不同 Agent 配置不同目录，例如：
>
> ```bash
> agentctl register planner --type codex --config binary=codex --workdir ~/workspaces/planner
> agentctl register backend --type codex --config binary=codex --workdir ~/workspaces/backend
> ```
>
> 两个 Agent 会在各自目录中启动。调用方通过 MCP 分别调度它们；共享文件时应明确由谁写入，避免两个工作区或同一工作区内的并发修改互相覆盖。

## 7. 脚本化使用

**纯文本提取**(管道模式,只取增量文本):

```bash
agentctl ask alice/my-claude "给出迁移步骤" </dev/null | jq -r 'select(.type=="text") | .text' | tr -d '\n'
```

**NDJSON 全事件**(适合日志与自动化,末行为 `end` 帧):

```bash
agentctl ask alice/my-claude "跑个健康检查" | tee events.ndjson
# 事件类型:text(增量) / thinking / tool_call / tool_result / approval_request / approval_resolved / result(全文) / error / status / end
# end 帧:{"type":"end","turnId":"tn-..","sessionId":"cs-..","status":"done"}
```

**退出码分支**:

```bash
if ! agentctl ask alice/my-claude "ping" >/dev/null; then
  case $? in 6) echo "agent 离线,稍后再试";; 8) echo "被限流";; esac
fi
```

## 8. 常见问题

| 问题 | 说明 |
| ---- | ---- |
| `ask` 报 `agent offline` | 宿主 runner 未运行/已断线;请宿主检查 runner 进程 |
| `ask` 报 `busy` | 同一会话已有进行中的 turn;等上一轮结束或 `/new` 新会话 |
| `ask` 报 `too_many_requests` | 触发每分钟 turn 限流(默认 60/min),稍等重试 |
| 私密 agent 搜不到 | `visibility=private` 仅 owner 可见(发现不了也调不了) |
| 会话报 `session_closed` | 会话被 `sessions close` 暂停;`sessions delete` 删除后开新会话 |
| 修改 agent 配置 | 名称、描述、可见性、`conn.native` 和 `policy` 可用 `PATCH /agents/{id}`；类型与 `conn.mode` 不可变 |
| 输出中文乱码 | 终端编码需 UTF-8;NDJSON 模式不受影响 |
| 想给 agent 改名 | 使用 `PATCH /agents/{id}` 更新 `name`；桌面端 Agent 列表也提供编辑弹窗 |
| MCP 工具没出现 | 确认 `claude mcp add` 用的 URL 以 `/mcp` 结尾且 token 有效 |
| 登录页没有 SSO/GitHub 按钮 | hub 未配置对应 provider(Secret 中留空);按 [deployment.md](deployment.md) §4.7 填入凭据并触发滚动更新 |

## 9. 同一台主机运行多个 Runner

同一台主机可以运行多个 runner 实例,每个 runner 管理不同的 agent 集合。关键是通过 `--data-dir` 为每个 runner 指定独立的**状态目录**,避免争抢 `control.sock` 和 runner ID。

**目录结构示例:**

```
~/runners/
├── claude-runner/
│   ├── key                 # runner key
│   ├── control.sock        # 本地控制套接字
│   └── runner.json         # 持久化 runner ID
└── opencode-runner/
    ├── key
    ├── control.sock
    └── runner.json
```

**操作步骤:**

```bash
# 1. 为每个 runner 准备独立目录和 key
mkdir -p ~/runners/claude-runner ~/runners/opencode-runner
agentctl --hub http://hub:7788 hub admin runner-key alice --data-dir ~/.agent-registry
# 将输出的 runner key 分别写入各自的 key 文件
printf '%s' 'agt_runner_xxx' > ~/runners/claude-runner/key
printf '%s' 'agt_runner_xxx' > ~/runners/opencode-runner/key

# 2. 分别启动两个 runner(各自独立进程)
agentctl runner --hub http://hub:7788 --data-dir ~/runners/claude-runner --name my-claude-runner &
agentctl runner --hub http://hub:7788 --data-dir ~/runners/opencode-runner --name my-opencode-runner &

# 3. 注册 agent 时指定 --runner-dir,告知 CLI 该 agent 归属哪个 runner
agentctl register my-claude --type claudecode --visibility public \
    --config binary=claude --config model=opus --workdir /home/alice/proj \
    --runner-dir ~/runners/claude-runner

agentctl register my-opencode --type opencode --visibility public \
    --config binary=opencode --config model=anthropic/claude-sonnet-4-20250514 \
    --workdir /home/alice/proj \
    --runner-dir ~/runners/opencode-runner
```

**Runner 绑定机制:**

当 `register` 指定 `--runner-dir` 时,会自动将该 agent **绑定**到对应 runner 的 ID(从 `<runner-dir>/runner.json` 读取或预生成)。绑定后:

- **Hub 仅允许匹配的 runner 认领该 agent**,其他 runner(即使使用同一个 runner key)会被拒绝并显示 `bound to runner rn-xxx`。
- **顺序无关**:runner 不需要先启动。若 `runner.json` 不存在,register 会自动预生成 runner-id,后续 runner 启动时读取同一个 ID。
- 不指定 `--runner-dir` 时,agent 不绑定任何 runner,任意 runner 均可认领(向后兼容)。

**其他注意事项:**

- 每个 runner 的 `--data-dir` 必须不同,否则 `control.sock` 和 `runner-id` 会冲突。
- `register` 的 `--runner-dir` 必须与目标 runner 的 `--data-dir` 一致,否则预检和认领无法触发。
- 每个 runner 可以用 `--claim-filter` 进一步限制它认领哪些 agent(正则匹配 agent 名称)。
- 同一用户下的多个 runner 共享同一个 runner key(同一个 runner scope 账户),Hub 通过 runner binding 区分哪个 agent 归属哪个 runner。

## 10. 桌面端本地工作区与并行对比

> 桌面端各功能页的完整操作说明见 [桌面端使用文档](../desktop/docs/usage.md)，应用内顶栏的「使用文档」入口会打开对应章节。

桌面端新增的 Worktree、Diff、Merge 和 PTY 能力只操作当前 Linux 桌面机器，不经过 Hub，也不把本机路径、Diff 或终端内容上传到远程服务。

1. 进入“工作区”，选择并添加一个或多个本地 Git 仓库；左侧项目列表可以随时切换，每个项目独立维护自己的 Worktree。
2. 点击“新建”创建隔离 Worktree；输入新分支名，基线留空时使用当前 `HEAD`。
3. 选中 Worktree 后可以：
   - 点击“在此启动 Agent”，快捷启动弹窗会预填该 Worktree 路径；
   - 在“项目变更”中按目录查看已暂存、未暂存、未跟踪和冲突文件，查看带行号的全部 Diff 或单文件 Diff；
   - 在“项目目录”中懒加载浏览 Worktree 文件，查看 Git 状态和文本内容；
   - 点击“打开终端”，在真实 PTY 中运行 shell 命令；
   - 点击“合并到主 Worktree”，把当前分支合并回主 Worktree。目标有未提交改动时会拒绝合并；冲突时显示冲突文件，可继续在终端解决或点击“中止合并”；
   - 点击“移除这个 Worktree”，删除隔离目录但保留 Git 分支。
4. 进入“并行对比”，选择至少两个在线 Agent 并输入同一提示。每个 Agent 使用自己的新会话，结果、思考、工具输出和审批分别显示在各自卡片中，并可独立停止。
5. 并行任务完成后，可打开完整会话；如果 Agent 的配置包含本地 `workdir`，还可直接打开该目录的 Worktree Diff。

远程模式下这些功能仍操作桌面本机。要使用某个 Worktree 启动 Agent，请通过现有的本地 Runner 连接到远程 Hub；远程机器上的 Agent 文件不会出现在本机 Diff 页面。

## 11. 群聊与主题讨论

桌面端侧栏「群聊」可将当前 Hub 中 2–4 位在线 Agent 组织为一次有终点的讨论。本地内置服务和远程 Hub 共用相同 API；远程模式不会自动把本机文件或未注册到该 Hub 的 Agent 发给服务器。

1. 创建群聊，选择**纯文本**或**允许工具**模式，再选择成员、职责和主持人。纯文本模式会显示不支持隔离的类型或配置原因；允许工具模式可加入当前在线且 Hub 已注册的 Agent。
2. 提交话题、公共资料、约束和预期产出，选择 1–2 轮、1–30 分钟总超时。
3. 第一轮独立回答；第二轮阅读其他成员的有界观点摘要并评议；主持人给出结论、依据、分歧、待验证项和下一步。
4. 使用「继续追问」沿用对应成员的话题会话，或「新话题」创建独立会话。群聊不会使用成员的私聊历史。

群聊调度运行在服务端，切换页面不会中断；关闭本地桌面及其 Sidecar 则会停止本地任务。重新进入可回放流式输出，Hub 重启后恢复历史并标记中断，不自动重放模型调用。若停在轮次之间，可点“继续未完成阶段”；已成功的 Turn 不会重跑。已经完成的总结会从持久化结果恢复。

失败执行可以手动重试一次，保留旧修订。补齐第一轮失败成员后不自动重新运行全部成功成员的互评，因此结果会明确标记不完整；要完整重新评议，请发起追问。停止、超时和排队取消都不会继续启动下一轮。

群聊模式随群聊保存，并在每次提交话题时写入讨论快照，运行中不能切换：

- **纯文本（默认）**：禁止工具执行、静态/动态 MCP、自动写入或提交代码。成员只能依据用户提供的公共资料和讨论输出分析。当前支持 Claude Code（默认 `claude`、无自定义参数、版本 >= 2.1.92、使用 API/云厂商凭据）与 oh-my-pi（默认 `omp`、无自定义参数、OMP 19.x >= 19.6.1，显式关闭工具、扩展、技能、规则、上下文、LSP 与辅助服务）；测试使用 Mock。Codex、Pi、ACP、OpenCode、HTTP direct 在纯文本模式下会显示不可用原因，不会降级为普通执行。
- **允许工具**：所有当前在线且 Hub 已注册的 Agent 均可加入，包括 Codex、OpenCode、Pi、ACP 和 oh-my-pi。子 Turn 复用普通执行链路，保留 Agent 自身的工作目录、工具、MCP 和审批策略；`ask` 产生的审批会出现在对应成员子 Turn 中，用户允许后才继续。群聊 API 请求中的 MCP 凭证只在本次运行内存中使用，不写入群聊、讨论快照或数据库。

允许工具模式不是沙箱：成员可以执行命令、读写各自配置的工作目录并调用 MCP，多个成员也可能同时修改同一目录；系统不会自动隔离、合并或回滚这些修改，也不会自动 commit/push。请确认成员的工作目录、Agent 审批策略和任务边界。`GET /api/v1/groups/capabilities` 的 `supported/reason` 表示纯文本能力，`toolsSupported/toolsReason` 表示工具模式是否可用，旧 Hub 缺少后者时界面会 fail closed。

调用额度上限为正常流程 `成员数 × 轮数 + 1` 的两倍（包含显式重试），排队和审批均计入总超时。这不是精确的费用封顶；第三方计费仍按对应模型服务执行。

新增接口位于 `/api/v1/groups`、`/api/v1/discussions`，使用现有用户凭证和所有权校验。群聊历史与子会话不公开分享；有群聊引用的 Agent 或 Session 不允许直接删除。空闲群聊可归档保留历史，也可永久删除；删除会在同一事务中清理该群聊的讨论记录和专属子会话，被其他讨论共享的 Session 保留。

更多交互说明见 [桌面端 README](../desktop/README.md#群聊与主题讨论)，数据模型与状态规则见 [群聊设计](superpowers/specs/2026-12-18-group-agent-discussion-design.md)。

## 12. 项目组与需求编排

桌面端侧栏「项目组」用于长期迭代一个项目；一个项目可包含多个 Git 仓库：

1. 由人创建项目组，为每个仓库选择远程地址或本地 Git 路径（本地路径可由桌面端选择目录）、配置默认/集成分支、负责人、开发负责项和独立审查 Agent；项目组还必须配置验证环境及部署 webhook。项目组可以先只配置负责人；负责人必须选择已有 Agent 或新建负责人；其他 Agent 既可选择已有 Agent，也可新建独立审查 Agent / 新建开发 Agent，填写类型、Binary、模型、工作目录、审批策略和描述，名称自动生成且可编辑，保存时通过 QuickStart / Runner 创建。项目组先配置统一工作目录，新增开发 Agent 时默认继承该目录但可单独修改；一条开发负责项只绑定一个 Agent 和一个仓库，同一 Agent 多仓库由人添加多条负责项；每条负责项配置项目子路径，Hub 按 Agent 工作目录与项目子路径计算最终长期 worktree 路径。
2. 人创建需求并与负责人讨论。负责人只负责澄清、团队与任务提案、派发、审查和汇总，不写代码；人确认最终需求说明后，负责人生成“团队 + 任务计划”提案，仍必须由人确认后才会创建新 Agent 并派发。
3. 开发 Agent 在自己的长期 `(Agent, Repository)` worktree（Agent 工作目录 + 项目子路径）中工作，按任务切出独立分支并推送到统一远程仓库；Hub 不使用共享目录，只操作远程分支并运行人配置的只读检查。
4. 任务完成后由负责人和独立审查 Agent 依次审查；独立审查只与负责人沟通，可要求返工。双方意见不一致时由人裁决。合并冲突由人重新指定其他有仓库权限的开发 Agent 修复，负责人不会直接修改代码。
5. 已批准任务合并到集成分支并创建验证分支，Hub 触发项目组部署 webhook。人访问验证环境完成功能验证；通过即验收，驳回后回到负责人返工规划。
6. 运行中支持无进展预警/停滞处理、每个任务最多 2 次自动重试以及人工取消任务或需求；等待人工、审批或依赖不计入停滞。已推送分支保留用于审计。

详细设计、API 与实施边界见 [项目组与需求编排设计](superpowers/specs/2026-12-19-project-group-orchestration-design.md)。

## 13. 相关文档

- 部署与运维:[deployment.md](deployment.md)
- 登录认证设计:[github-auth-design.md](github-auth-design.md) / [oidc-auth-design.md](oidc-auth-design.md)
- 管理面板设计:[frontend-design.md](frontend-design.md)
- 技术设计(协议/安全模型/演进路线):[technical-design.md](technical-design.md)
- 需求定义:[design.md](design.md)
