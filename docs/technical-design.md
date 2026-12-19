# Agent 注册中心 — 技术设计文档 v2

> 状态:待评审 v2.2 · 日期:2026-09-15
> v2.3:重新将内嵌 SQLite 作为默认快速部署存储,同时保留 MySQL 8.x 作为可选生产存储;Store 接口与业务语义保持一致
> v2.2:存储引擎由内嵌 SQLite 改为 MySQL 8.x(go-sql-driver/mysql);同步修订 §0/§1/§2(D4)/§3.5/§3.6/§10–§14/§16/§17
> v2.1 增补:§3.6 DDL、§5.4 CLI 命令全景、§7.1 admin 端点/分页/示例/end 帧/错误映射、§7.3 本地控制通道、§8 tool schema、§14–§17(配置/可观测/兼容/限流)、附录 A/B(术语/时序图)
> 原始需求见 [design.md](design.md)。v1 把注册中心设计成本机 daemon,经评审指出**不符需求**:注册跨机器 —— 用户 A 注册开放 Agent,用户 B 发现后经 **CLI 或 MCP** 调用 A 的 Agent。v2 重写。

## 0. 需求(重述)与可靠性依据

**R1 跨机注册**:任何用户可把自己的 Agent(claude code / codex / opencode / openclaw 等,或自托管 HTTP agent)注册到中心;注册信息(名字、类型、描述、可见性)对所有用户可发现。
**R2 CLI 消费**:用户通过 `agentctl` 查看注册中心的 Agent;本地 agent(如 claude code)也可通过 `agentctl` 访问/对话注册 Agent。
**R3 MCP 消费**:注册中心对外暴露 **MCP server**(Streamable HTTP + Bearer),B 用户在自己机器上 `claude mcp add --transport http`,即可在自己的 claude code 会话里把 A 注册的 agent 当工具调用。
**R4 可扩展**:新增一种 agent 支持 = 一个 adapter 包 + 一行 import(§6)。

以下事实在本环境(2026-09-15)实测,非凭记忆:

| 事实                                                                                                                                                                                                             | 验证            |
| ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------- |
| `claude -p --output-format stream-json --verbose`(stream-json 必须配 `--verbose`):`assistant` 事件 `content[].{text,tool_use}` → `result` 事件含 `result`(全文)、`session_id`、`is_error`;`--resume <id>` 续会话 | 实测 + `--help` |
| `claude mcp add --transport http <name> <url> --header "Authorization: Bearer ..."` 存在                                                                                                                         | 实测 `--help`   |
| MCP Go SDK `github.com/modelcontextprotocol/go-sdk v1.8.0`:`mcp.NewServer` / `mcp.AddTool` / `mcp.NewStreamableHTTPHandler(func(*http.Request)*mcp.Server, opts)` / client `Connect→CallTool`                    | 源码确认        |
| `opencode run --format json --session <id> --model p/m` 存在;但本机 opencode 因旧配置键(`providers`,`agents`)拒绝启动 → 归为 adapter `offline`,不阻塞                                                            | 实测            |
| `codex exec --json` 输出 JSONL;`codex exec resume <id>` 续接线程;`thread.started` 含 `thread_id`,`item.completed/agent_message` 含回复文本                                                                                  | 0.165.0 `--help` + 官方文档 |
| Go 1.26.2;内网 proxy 可达:`cobra v1.10.2`、`modelcontextprotocol/go-sdk v1.8.0`、`gorilla/websocket v1.5.3`、`github.com/go-sql-driver/mysql`、`github.com/glebarez/sqlite`(纯 Go SQLite 驱动) | 实测 `go get`   |

## 1. 目标与非目标

**目标**:§0 R1–R4;单二进制三模式(`agentctl hub|runner|cli`)可部署;Hub 默认用内嵌 SQLite 快速启动,也可配置 MySQL 8.x(§14.1);跨机调用走**反向通道**(agent 宿主侧无需开入站端口、无需公网 IP)。

**非目标(v1 明确不做)**

- 组织级 SSO/LDAP;v1 用 API key + 单管理员 bootstrap(§9)。
- Hub 高可用/水平扩展(单 Hub 部署;架构不阻碍未来分片,§12)。
- A2A(跨 agent 直接互调协议)兼容;MCP 已覆盖需求场景。
- 文件/工作区随对话跨机传输(v1 只有文本进出;agent 本地文件操作留在宿主侧)。
- Windows 支持。

## 2. 总体架构

```
            用户 B 机器                                    Hub(中心服务,公网)                  用户 A 机器
 ┌─────────────────────────┐                 ┌───────────────────────────────┐        ┌──────────────────────────┐
 │ claude code ──MCP──┐    │                 │ hub agentctl hub --addr :7788 │        │ runner agentctl runner    │
 │                    ▼    │   HTTPS/JSON+NDJSON│  ├─ api      REST /api/v1     │        │   --hub https://hub:7788  │
 │ agentctl chat/ask ──►───┼────────────────►│  ├─ mcp      /mcp (Streamable) │        │   (本机可: claude,        │
 │   (Bearer token)   ╌╌╄╡ │                 │  ├─ ws       /ws/runner 反向通道│◄╌╌╌╌╌╌╌│    opencode… adapters)    │
 └─────────────────────────┘   B 也可自跑     │  ├─ registry Store(SQLite/MySQL)│  单条WS │   config/密钥全留本机     │
                          agentctl hub(自用) │  ├─ router   turn 调度/超时     │  出站   │   adapter 执行 + 事件回传  │
                                             │  └─ auth/audit                │        └──────────────────────────┘
                                             └───────────────────────────────┘
```

**组件与部署单元**

| 组件         | 运行位置                       | 职责                                                                                                                    |
| ------------ | ------------------------------ | ----------------------------------------------------------------------------------------------------------------------- |
| **hub**      | 一台中心服务器(或某用户自托管) | REST API、MCP server、WS 接入、注册表/会话存储、鉴权、审计、turn 路由与超时兜底                                         |
| **runner**   | Agent 宿主(A)机器              | 持本机凭证连 hub(**纯出站**,无需公网 IP/开端口);接收 turn → 本机 adapter 执行(claude 子进程)→ 事件流回传;心跳与断线重连 |
| **agentctl** | 任意用户机器                   | CLI:注册/发现/对话(REST);同时是 hub/runner 的入口二进制                                                                 |

**关键决策**

- **D1 注册 = "agent 描述(明文,中心存储)+ 宿主凭证 + adapter 配置(密文,仅宿主可解)"三段式。** claude code 这类 agent 没有 server 形态,不可能"自己来注册并接收请求";但其宿主的 `runner` 可以。注册动作经 CLI 完成,agent 本体零改造。openclaw 这类**已有 HTTP server** 的 agent 则注册 `http` 直连记录(§6.5),无 runner、无 WS。
- **D2 反向通道(WS)而非入站回调。** A 暴露入站端口给中心服务调用的网络/安全成本远高于一条出站 WS(同 CI runner、kubectl exec 类模式)。协议细节见 §7:认证后**复用单条 WS**,每个 turn 一个子流;事件语义与 adapter.Event 一一对应(§6.1),hub 侧对 B 呈现的 NDJSON 与 runner 本地执行(自托管场景)**走同一渲染代码**。
- **D3 MCP server 直接挂在 hub 上**(`https://hub/mcp`,Streamable HTTP),B 用 `claude mcp add --transport http registry https://hub:7788/mcp --header "Authorization: Bearer <token>"` 即可。B 的 claude 会话里每个"对 B 可见且 online"的 agent 自动呈现为一个 MCP tool;`chat` tool 带 `sessionId` 入参实现多轮。不强制 B 装 agentctl(§8 详设)。
- **D4 Hub 通过 `Store` 接口持久化:默认使用纯 Go 内嵌 SQLite,零外部依赖即可部署;需要更高并发、既有数据库或集中备份时可通过 `--mysql-dsn` 切换 MySQL 8.x。** 两种 SQL Store 共用领域模型与语义;单测仍可用 `memstore`(§10)。SQLite 只支持本设计的单 Hub 实例,不支持把同一数据库文件挂到多个 Hub 进程。
- **D5 adapter 接口是系统稳定扩展点(§6),但 ChatStream 执行位置在 runner。** hub 对 agent 类型完全无感知——它只路由 `ExecuteTurn` RPC。

## 3. 数据模型

### 3.1 AgentRecord

```jsonc
{
  "id": "ag-k3f9d2",
  "name": "claude-main", // owner 内唯一;跨 owner 可重名(展示为 pony/claude-main)
  "ownerId": "u-pony",
  "type": "claudecode", // ∈ 已知 adapter 名;type 决定由哪种 runner 驱动
  "description": "通用编码助手",
  "visibility": "public", // private(仅 owner) | public(全员可调用,默认)
  "conn": {
    "mode": "ws-connector", // ws-connector | http-direct
    "native": {
      // 仅 owner 可读(见下 encrypted 说明)
      "binary": "claude",
      "model": "opus",
      "workdir": "~/proj",
      "args": [],
      "timeout": "10m",
    },
    "endpoint": "", // http-direct 时必填
  },
  "policy": {
    // hub 侧强制执行的执行预算(T3 "runtime limits" 借鉴):与 adapter 配置无关
    "maxTurnsPerSession": 0, // >0 时该会话最多 N 轮,超出 409 conflict
    "maxDurationSeconds": 0, // >0 时单轮 wall-clock 上限,先于 agent timeout 生效
  },
  "status": "online", // online | offline | disabled —— 由 runner 连接状态驱动
  "runnerId": "rn-7a2b…", // 当前持有该 agent 的 runner 实例 id,offline 时为空
  "createdAt": "...",
  "updatedAt": "...",
  "lastCheck": {
    "at": "...",
    "ok": true,
    "detail": "claude 2.x detected; runner v0.1.0 connected",
  },
}
```

- `conn.native` 存**宿主原生 config**(adapter §6.4-6.8 的字段)。API 上仅 `owner` 可见全量,其他用户见脱敏视图(`type/description/visibility/status` + `capabilities`)。v1 明文存 DB(威胁模型:中心管理员可信,§9),字段标注 `// P1: 宿主公钥信封加密`。
- `type` 注册时静态校验:`Build(type, cfg)` 在 **runner 侧**执行 `Validate+Detect`,失败即 400 —— hub 不 import adapter 包,保持"hub 对 agent 类型无感知"(D5 的另一面)。
- `policy` 是 owner 侧执行预算,由 hub 在 chatrunner 里强制执行(与 adapter 无关,http-direct 同样生效):`maxTurnsPerSession` 达到上限后该 session 的新 turn 返回 409 `conflict`(幂等重放不受影响);`maxDurationSeconds` 与 agent `timeout` 取较小者作为 turn 上下文超时,超时以 `timeout` 收尾。PATCH `/agents/{id}` 的 `policy` 字段整体替换,`{}` 即清零。

### 3.2 User / ApiKey

```
users:     id, name, isAdmin, createdAt            // v1 仅 bootstrap admin + 自助注册 key
api_keys:  id, userId, name, tokenHash, createdAt, lastUsedAt
```

Token 形态 `agt_<32B base62>`,只存哈希;创建时明文**仅展示一次**。

### 3.3 ChatSession(与 v1 语义一致,新增执行归属)

```jsonc
{
  "id": "cs-7f3a9c",
  "agentId": "ag-k3f9d2",
  "userId": "u-bob",
  "nativeSessionId": "b90b…(claude 的 session_id)",
  "status": "active", // active | closed;turn 进行中记在 turns 表
  "title": "调试 scheduler",
  "turns": 3,
  "createdAt": "...",
  "updatedAt": "...",
}
```

会话状态机:`active → (POST /sessions/{id}/close | agent 注销级联) closed`;`DELETE /sessions/{id}` 是独立的破坏性删除(§7.1.9)。`nativeSessionId` 首轮 `result` 事件后由 adapter 回填并持久化(hub 侧),续话透传给 runner —— 这是 §0 实测的 claude `--resume` / opencode `-s` 能力的中心化管理。

### 3.4 Turn + Audit

```
turns: id, sessionId, seq, promptDigest(截断 512B 摘要), status(queued|streaming|done|error|canceled|timeout),
       error, eventsCount, textLen, createdAt, startedAt, finishedAt
turn_events: turnId, seq, type(text|thinking|tool_call|tool_result|approval_request|approval_resolved|result|error|status), text, toolName, toolCallId, toolStatus, sessionId, approval(JSON), createdAt
audit_log: id, at, userId, action(register|unregister|chat|turn_error|mcp_tool_call|...), target, ip, meta
```

每个 `Event` 在镜像给调用方之前先写入 `turn_events`(以 `(turn_id, seq)` 为主键,同 seq 幂等覆盖),因此 turn 与 HTTP 连接解耦:客户端断线后 turn 继续执行,事件可回放,运行中的 turn 也能从任意 `seq` 重新挂接(§7.1.5)。turn 收尾时状态、`eventsCount`/`textLen`、session 的 `turns` 计数与 `nativeSessionId` 在同一事务内完成。

### 3.5 Hub 持久化布局

```
~/.agent-registry/
├── agentregistry.db # 默认 SQLite 数据库
├── hub.log
└── admin-token      # bootstrap 首次生成,0600
```

业务数据默认存 `<data-dir>/agentregistry.db`(SQLite);配置 `--mysql-dsn` 时改存 MySQL。`--data-dir` 始终承载 admin token 等本机文件。

Runner 本地:`~/.agent-runner/{runner.json(实例id/凭证), runner.log}`。

### 3.6 SQL schema(MySQL DDL;SQLite 使用相同模型)

MySQL DSN 示例:`user:pass@tcp(mysql:3306)/agentregistry?parseTime=true&loc=UTC&charset=utf8mb4&timeout=5s`;连接池 `SetMaxOpenConns(20)/SetMaxIdleConns(10)/SetConnMaxLifetime(5m)`。SQLite 默认启用 WAL、`busy_timeout=5000`、`synchronous=NORMAL` 与 immediate transaction。两者均由 GORM 在启动时 AutoMigrate 同一组模型、重复启动幂等;ID 为 `crypto/rand` 随机 + 类型前缀(`u-`/`k-`/`ag-`/`cs-`/`tn-`)。

```sql
-- MySQL 8.x / InnoDB / utf8mb4;时间列 DATETIME(3),统一按 UTC 读写
CREATE TABLE users (
  id         VARCHAR(32)  NOT NULL,           -- u-<base62>
  name       VARCHAR(64)  NOT NULL,
  is_admin   TINYINT(1)   NOT NULL DEFAULT 0,
  created_at DATETIME(3)  NOT NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uk_users_name (name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE api_keys (
  id           VARCHAR(32)  NOT NULL,         -- k-<base62>
  user_id      VARCHAR(32)  NOT NULL,
  name         VARCHAR(64)  NOT NULL,
  token_hash   CHAR(64)     NOT NULL,         -- sha256(token) hex
  scope        ENUM('user','runner') NOT NULL DEFAULT 'user',
  created_at   DATETIME(3)  NOT NULL,
  last_used_at DATETIME(3)  NULL,             -- 异步批量更新(§9.3)
  PRIMARY KEY (id),
  UNIQUE KEY uk_api_keys_hash (token_hash),
  KEY idx_api_keys_user (user_id),
  CONSTRAINT fk_api_keys_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE agents (
  id          VARCHAR(32)   NOT NULL,         -- ag-<base62>
  name        VARCHAR(63)   NOT NULL,
  owner_id    VARCHAR(32)   NOT NULL,
  type        VARCHAR(32)   NOT NULL,
  description VARCHAR(2048) NOT NULL DEFAULT '',
  visibility  ENUM('private','public') NOT NULL DEFAULT 'private',
  conn_mode   ENUM('ws-connector','http-direct') NOT NULL,
  conn_native JSON          NOT NULL,         -- v1 明文,P1 宿主公钥信封加密
  endpoint    VARCHAR(512)  NOT NULL DEFAULT '',
  status      ENUM('online','offline','disabled') NOT NULL DEFAULT 'offline',
  runner_id   VARCHAR(32)   NULL,             -- 认领中的 runner 实例 id
  last_check  JSON          NULL,             -- {at,ok,detail}
  created_at  DATETIME(3)   NOT NULL,
  updated_at  DATETIME(3)   NOT NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uk_agents_owner_name (owner_id, name),
  KEY idx_agents_list (visibility, status),
  CONSTRAINT fk_agents_owner FOREIGN KEY (owner_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE sessions (
  id                VARCHAR(32)  NOT NULL,    -- cs-<base62>
  agent_id          VARCHAR(32)  NOT NULL,
  user_id           VARCHAR(32)  NOT NULL,
  native_session_id VARCHAR(128) NOT NULL DEFAULT '', -- adapter 回填(§3.3)
  status            ENUM('active','closed') NOT NULL DEFAULT 'active',
  title             VARCHAR(256) NOT NULL DEFAULT '',
  turns             INT          NOT NULL DEFAULT 0,
  created_at        DATETIME(3)  NOT NULL,
  updated_at        DATETIME(3)  NOT NULL,
  PRIMARY KEY (id),
  KEY idx_sessions_list (user_id, agent_id),
  CONSTRAINT fk_sessions_agent FOREIGN KEY (agent_id) REFERENCES agents(id) ON DELETE CASCADE,
  CONSTRAINT fk_sessions_user  FOREIGN KEY (user_id)  REFERENCES users(id)  ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE turns (
  id            VARCHAR(32)  NOT NULL,        -- tn-<base62>
  session_id    VARCHAR(32)  NOT NULL,
  seq           INT          NOT NULL,        -- session 内自增
  prompt_digest VARCHAR(512) NOT NULL,        -- 前 512B 截断摘要
  status        ENUM('queued','streaming','done','error','canceled','timeout') NOT NULL,
  error         VARCHAR(1024) NULL,
  events_count  INT          NOT NULL DEFAULT 0,
  text_len      INT          NOT NULL DEFAULT 0,
  created_at    DATETIME(3)  NOT NULL,
  started_at    DATETIME(3)  NULL,
  finished_at   DATETIME(3)  NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uk_turns_session_seq (session_id, seq),
  CONSTRAINT fk_turns_session FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE turn_events (
  turn_id    VARCHAR(32)  NOT NULL,           -- tn-<base62>
  seq        INT          NOT NULL,           -- turn 内自增,从 1 开始
  type       VARCHAR(32)  NOT NULL,           -- text|thinking|tool_call|tool_result|approval_request|approval_resolved|result|error|status
  text       MEDIUMTEXT   NULL,
  tool_name  VARCHAR(128) NULL,
  tool_call_id VARCHAR(191) NULL,
  tool_status VARCHAR(16)  NULL,               -- running|completed|failed
  session_id VARCHAR(191) NULL,               -- Adapter 已知后回填的 native session id
  approval   MEDIUMTEXT   NULL,               -- approval request/resolved 的 JSON 内容
  created_at DATETIME(3)  NOT NULL,
  PRIMARY KEY (turn_id, seq),
  CONSTRAINT fk_turn_events_turn FOREIGN KEY (turn_id) REFERENCES turns(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE idempotency_keys (
  user_id      VARCHAR(32) NOT NULL,          -- 调用者(u-<base62>)
  agent_id     VARCHAR(32) NOT NULL,          -- ag-<base62>
  key_hash     VARCHAR(64) NOT NULL,          -- sha256(Idempotency-Key) 十六进制
  `key`        VARCHAR(128) NOT NULL,         -- 原值,仅供排障
  turn_id      VARCHAR(32) NOT NULL,          -- 首次请求创建的 turn
  session_id   VARCHAR(32) NOT NULL,
  request_hash VARCHAR(64) NOT NULL,          -- sha256(sessionId + prompt),防同 key 换 prompt
  created_at   DATETIME(3) NOT NULL,
  PRIMARY KEY (user_id, agent_id, key_hash)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 注意:`key` 是 MySQL 保留字,手写 DDL 与 GORM 查询都需反引号/显式列名。

CREATE TABLE audit_log (
  id      BIGINT       NOT NULL AUTO_INCREMENT,
  at      DATETIME(3)  NOT NULL,
  user_id VARCHAR(32)  NULL,
  action  VARCHAR(32)  NOT NULL,              -- 见 §15.3 事件表
  target  VARCHAR(128) NULL,
  ip      VARCHAR(45)  NULL,                  -- 兼容 IPv6
  meta    JSON         NOT NULL,              -- 写入前脱敏(§9.1)
  PRIMARY KEY (id),
  KEY idx_audit_at (at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- MCP 的 OAuth 2.1 授权服务器(§8.2):动态注册的公共客户端、一次性授权码、可吊销令牌。
CREATE TABLE oauth_clients (
  id            VARCHAR(32)  NOT NULL,        -- mcpc-<base62>
  name          VARCHAR(200) NOT NULL,
  redirect_uris JSON         NOT NULL,        -- 注册时登记的精确回调地址
  created_at    DATETIME(3)  NOT NULL,
  PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE oauth_codes (
  hash           CHAR(64)     NOT NULL,       -- sha256(code) 十六进制
  client_id      VARCHAR(32)  NOT NULL,
  user_id        VARCHAR(32)  NOT NULL,
  scope          VARCHAR(128) NOT NULL,       -- mcp:read / mcp:chat 空格分隔
  code_challenge VARCHAR(128) NOT NULL,       -- PKCE S256
  redirect_uri   VARCHAR(512) NOT NULL,
  created_at     DATETIME(3)  NOT NULL,
  expires_at     DATETIME(3)  NOT NULL,       -- 5 分钟
  used_at        DATETIME(3)  NULL,           -- 非空即已兑换,重放返回 invalid_grant
  PRIMARY KEY (hash),
  KEY idx_oauth_codes_client (client_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE oauth_tokens (
  hash       CHAR(64)     NOT NULL,           -- sha256(mcp_at_…) 十六进制
  client_id  VARCHAR(32)  NOT NULL,
  user_id    VARCHAR(32)  NOT NULL,
  scope      VARCHAR(128) NOT NULL,
  created_at DATETIME(3)  NOT NULL,
  expires_at DATETIME(3)  NOT NULL,           -- 30 天
  revoked    BOOLEAN      NOT NULL DEFAULT FALSE,
  PRIMARY KEY (hash),
  KEY idx_oauth_tokens_user (user_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE schema_migrations (
  version    INT         NOT NULL,
  applied_at DATETIME(3) NOT NULL,
  PRIMARY KEY (version)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
```

- **级联语义**:删 user → 其 keys/agents/sessions 级联删除(InnoDB 外键);`DELETE /agents/{id}?force` 同理级联 sessions/turns(§7.1)。
- **外键例外**:`turn_events → turns` 用 `ON DELETE CASCADE`(本表不参与分库分表)。注意 `AutoMigrate` 不创建任何外键:纯 AutoMigrate 引导的库没有级联,业务路径必须自己清理——`DeleteAgent` 已在事务内显式删除该 agent 的 `turn_events`/`turns`/`sessions`。
- **显式列名**:带缩写前缀的字段(`github_id`、`oidc_issuer` 等)必须写 `gorm:"column:..."`,否则 GORM 默认命名会拆成 `git_hub_id`/`o_id_c_issuer`,与本节 DDL 和生成查询不一致(历史库里若残留这类列可手工 `DROP`)。
- **并发与一致性**:InnoDB 行级锁 + 事务;turn 状态机流转用条件更新(如 `UPDATE turns SET status='streaming' WHERE id=? AND status='queued'`)做乐观并发;审计追加高频写入与主流程解耦(独立连接或批量提交);`memstore` 仅测试用(§10)。

## 4. Runner 生命周期

```
runner start ──► dial wss://hub/ws/runner (Bearer runner-key)
   │ 上报: {runnerId, hostname, agents:[{name,type,cfg摘要}] 本机 Detect 结果}
   │        + 对 hub 中 owner=me 且 conn.mode=ws 的 record 做认领(claim)
   ├─ 心跳 30s ping/pong;WS 断开 → 指数退避重连(1s→30s),期间本机 claude 调用请求 hub 侧直接 503 offline
   ├─ 收到 ExecuteTurn{requestId, agentName, prompt, nativeSessionId}
   │    → 本机 adapter.ChatStream(ctx, cfg, req) → 事件逐条 {requestId, event} 上行
   │    → 结束帧 {requestId, kind:"turn_end"};ctx 取消(下行 Cancel 帧或连接断)→ kill 进程组
   └─ 退出:上报 graceful shutdown,hub 置其 agents offline
```

- **runner-key**:注册中心为"一台宿主"发的凭证(`agentctl hub admin runner-key` 生成,或 v1.1 runner 自助注册),与用户 key 同表不同 scope(`scope=runner`),只能访问 `owner=该key用户` 的 agent 的 turn 流,不能查列表/注册 —— 最小权限。
- 一台 runner 驱动多台机器上的多个同/异 type agent(本机有什么 adapter binary 就 claim 什么);**同一 agent 只允许一条有效连接**(后连接顶前连接,前者收 `replaced` 帧),防脑裂。

## 5. 消费路径详解(响应 R2/R3)

### 5.1 用户 B 用 CLI

```
agentctl login https://hub:7788 --token agt_xxx          # 存 ~/.agentctl/credentials
agentctl discover                                         # = GET /agents(全员),table 展示 online/类型/owner
agentctl ask pony/claude-main "这个报错可能原因?"           # POST /agents/{id}/messages → NDJSON 流打印
agentctl chat pony/claude-main                            # REPL:多轮(/sessions 列历史、/new、/exit、Ctrl-C 中断 turn)
agentctl unregister my-agent --force
```

### 5.2 用户 B 用 MCP(在 B 的 claude code 里)

```
claude mcp add --transport http registry https://hub:7788/mcp \
  --header "Authorization: Bearer agt_xxx"
# 于是 B 的 claude 获得工具:
#   registry__list_agents {}                      → 可见 agent 列表(脱敏摘要)
#   registry__chat {agent, prompt, sessionId?}    → 单轮/续轮,文本结果
```

MCP 层与 REST 层共用同一鉴权/限流/审计中间件;`chat` tool 的 `sessionId` 透传 hub 会话,多轮天然成立。v1.1 预留 **resources 原语**(agent 卡片作为 `registry://agents/{id}` resource)+ `prompts` 映射,列入 §12。

### 5.3 本地 agent 经 CLI 访问注册中心(原始需求句)

claude code(B 侧)在会话中 exec `agentctl ask --json pony/xxx` 亦可 —— 与 5.2 等价的两条实现;MCP 是推荐路径(结构化、免子进程),CLI 是兜底(脚本/CI)。两条路径在协议层同构,设计文档不区分实现。

### 5.4 CLI 命令全景与输出约定

```
agentctl [--hub URL] [--json] [--debug] <command>

# 凭证与发现(B 视角)
login <hubUrl> --token agt_xxx     # 校验并写 ~/.agentctl/config.json(0600)
logout
discover [--owner pony] [--type claudecode] [--status online] [--all]
ask <owner/name> <prompt...> [--session cs-…]          # 单轮,流式打印
chat <owner/name> [--session cs-…]                     # REPL:/new /sessions /exit,Ctrl-C 中断
sessions list | show <id> | close <id>

# 注册与生命周期(A 视角)
register <name> --type <t> [--visibility public|private] [--desc …] [--config k=v]…
unregister <name> [--force]
agents [--owner me]                # owner 视角:conn 全量 + lastCheck 详情

# 凭证管理
api-key create <name> | list | delete <id>

# 服务角色(§14)
hub [--addr :7788] [--data-dir …] [--tls-cert … --tls-key …]
hub admin create-user <name>       # 读 data-dir 的 admin-token,经 REST 调用(§7.1)
hub admin runner-key <user>        # 为新用户签发 runner key
runner --hub <url> --key-file <path>
```

**通用约定**

- 默认输出人类可读 table(状态着色);`--json` 输出机器可读。`ask` 默认流式渲染 text 事件,stdout 非 TTY 时自动退化为 NDJSON 逐行(管道友好)。
- stdout 只放数据,stderr 放日志与错误(`agentctl: <code>: <message>`)。
- 退出码:`0` 成功;`1` 通用错误;`2` 用法错误;`3` 未认证;`4` 不存在;`5` 冲突(busy/409);`6` agent 离线;`7` 超时;`8` 限流。
- 本地配置 `~/.agentctl/config.json`(0600):`{"hub":"https://…","token":"agt_…"}`;v1 单 hub。优先级 **flag > 环境变量(`AGENTCTL_HUB`/`AGENTCTL_TOKEN`)> 配置文件**。

## 6. Adapter 接口(系统稳定扩展点,响应 R4)

### 6.1 接口定义

接口命名仿 `database/sql`:`Driver`(实现)/`Register`/`Open`,避免 `adapter.Adapter` 这类 stutter;流式返回用 Go 1.23+ 的 `iter.Seq`(pull 语义,天然处理 ctx 取消与背压,比 channel 少一个 goroutine 与所有权约定)。

```go
// internal/adapter/adapter.go —— 仅在 runner 进程被实例化;hub 不 import 本包
type Driver interface {
    // Name identifies the agent type, e.g. "claudecode".
    Name() string
    // Detect reports whether the agent can run on this host, e.g. its binary is
    // on PATH. It must return within ~5s.
    Detect(ctx context.Context, cfg Config) (DetectInfo, error)
    // Validate checks cfg statically; it is called on registration.
    Validate(cfg Config) error
    // ChatStream starts a turn. The returned sequence yields events in order and
    // always ends with exactly one Result or Error event. Cancelling ctx must
    // terminate the underlying work promptly; the iterator stops yielding then.
    ChatStream(ctx context.Context, cfg Config, req ChatRequest) (iter.Seq[Event], error)
    // Capabilities declares what the agent supports; see §6.3.
    Capabilities() Capabilities
}

// Config is an opaque, driver-interpreted registration payload.
type Config struct{ Raw map[string]any }

// Event is one streaming item of a chat turn.
type Event struct {
    Type      EventKind `json:"type"`
    Text      string    `json:"text"`                    // text:delta; result:full answer; error:message
    ToolName  string    `json:"toolName,omitempty"`      // tool_call
    ToolCallID string   `json:"toolCallId,omitempty"`    // correlates tool_call and tool_result
    ToolStatus string   `json:"toolStatus,omitempty"`    // running | completed | failed
    SessionID string    `json:"sessionId,omitempty"`     // native session id when known
    Approval  *Approval `json:"approval,omitempty"`      // approval_request / approval_resolved
}

type EventKind string // "text" | "thinking" | "tool_call" | "tool_result" | "approval_request" | "approval_resolved" | "result" | "error" | "status"

type ChatRequest struct {
    Prompt          string
    NativeSessionID string // empty = new session; else continue
    Approve         func(context.Context, Approval) (ApprovalDecision, error)
}

type Capabilities struct {
    Streaming bool // emits text deltas
    Sessions  bool // supports multi-turn continuation
}
```

### 6.2 工厂注册(扩展的全部仪式)

```go
// internal/adapter/registry.go —— 仿 database/sql 的 driver 注册
var factories = map[string]Factory{}
type Factory func(cfg Config) (Driver, error)
func Register(typeName string, f Factory)      // called from init; panics on duplicate
func Open(typeName string, cfg Config) (Driver, error) // ErrUnknownType for unregistered

// cmd/agentctl/main.go —— 新增类型时唯一要改的行:
import (
    _ "agentregistry/internal/adapter/mock"
    _ "agentregistry/internal/adapter/claudecode"
    _ "agentregistry/internal/adapter/codex"
    _ "agentregistry/internal/adapter/opencode"
    _ "agentregistry/internal/adapter/pi"
    _ "agentregistry/internal/adapter/omp"
    _ "agentregistry/internal/adapter/http"
)
```

这是 Go 惯用法(`database/sql` driver 模式)。选择它而非 Go plugin(.so):plugin 与 toolchain/OS 强耦合、部署脆弱,违背"加一个文件"的目标。

### 6.3 能力差异的消费规则(接口不假装对齐)

- `Sessions=false`:CLI `chat` 的 `--resume`、MCP `chat` 的 `sessionId` 入参 → 明确报错/提示,不静默丢上下文。
- `Streaming=false`:REPL 只打 result;上层事件循环统一处理,不为某 agent 写分支。

### 6.4 claudecode adapter(字段均经 §0 实测)

- config:`binary`(默认 `claude`)、`model`、`workdir`、`args`、`timeout`(默认 10m)。
- 命令:`<binary> -p --output-format stream-json --verbose [--model m] [--resume native] <args>... <prompt>`。
- 解析:`assistant.content[].text`→`text`;`tool_use`→`tool_call`;`result`→Result(Text=`result`,SessionID=`session_id`,`is_error`→Error);`system/*` 忽略。
- prompt >128KB 走 stdin 管道(避免 E2BIG)。
- **权限限制**:headless 下工具调用遇权限询问会挂起/失败;v1 **不自动注入** `--dangerously-skip-permissions`(安全决策,文档写明由宿主在 `args` 自担)。

### 6.5 http adapter(自托管 agent:openclaw 等)

- config:`baseUrl`(必填)、`apiKey`、`model`、`chatPath`(默认 `/v1/chat/completions`,OpenAI 兼容)。
- 注册记录 `conn.mode=http-direct`:**无 runner**,hub 直接 HTTP 调用 A 暴露的端点(此路径要求该端点可达 —— 这是"开放的 Agent"的另一种合理形态)。
- Detect=GET `/health`;ChatStream=POST stream:true 并转 SSE chunk→Event;`Sessions` 视端点是否支持(不支持则 capabilities 声明 false)。
- v1 交付:实现 + httptest 单测;真实 openclaw 联调不列验收。

### 6.6 opencode adapter

- 命令:`<binary> run --format json [--session native] [--model m] <prompt>`;事件字段映射写成纯函数 + golden 样本单测,**待本机配置修复后实测确认**(环境已知问题,§0)。

### 6.7 codex adapter

- config:`binary`(默认 `codex`)、`model`、`workdir`、`args`、`timeout`(默认 10m)。
- 新会话命令:`<binary> exec --json [--model m] <args>... -`;续轮命令:`<binary> exec resume --json [--model m] <args>... <native> -`。末尾 `-` 表示 Prompt 统一从 stdin 读取,避免前导 `-` 被误解析及超长参数限制。
- 解析:`thread.started.thread_id` 保存为 native session id;`item.completed` 的 `agent_message.text` → `text`;`item.started` 的命令执行、MCP 工具、联网搜索与文件变更 → `tool_call`;`turn.failed` / `error` → Error。进程成功退出后发送带完整回复和线程 ID 的 Result。
- 不自动修改 Codex 的权限、沙箱、用户配置或 Git 仓库检查;需要 `--skip-git-repo-check` 等参数时由宿主通过 `args` 显式配置并承担安全责任。

### 6.8 acp adapter(任意 ACP 兼容 agent)

- ACP(Agent Client Protocol)是编辑器(Zed 等)与编码 agent 之间的通用协议:JSON-RPC 2.0,**每个消息一行**,走子进程 stdin/stdout。实现一个 adapter 即可接入所有 ACP 兼容 agent(gemini `--experimental-acp`、`opencode acp`、claude-code-acp 等),无需为每个 agent 写解析器 —— 对应 T3 的 ACP 集成。
- config:`binary`(必填)、`args`、`workdir`、`permission`(`allow` 默认 / `deny`)、`timeout`(默认 10m)。
- 握手:`initialize`(声明 client 不支持 fs/terminal 能力)→ `session/new {cwd, mcpServers:[]}`;续轮优先 `session/load`,agent 不支持时回退为新会话并把新 id 写回 session。
- 解析:`session/update` 的 `agent_message_chunk.content.text` → `text`;`tool_call` → `tool_call`;`session/prompt` 响应 `stopReason` 结束本轮并回完整文本。
- 权限:`session/request_permission` 由 hub 侧按 `permission` 配置自动选择 allow/reject 选项(headless 场景无人工仲裁);`fs/*`、`terminal/*` 一律回 `-32601`,不提供文件系统与终端能力。
- 取消:ctx 取消时先发 `session/cancel` 通知,进程忽略则杀整个进程组。

### 6.9 mock adapter(内置)

回显 + 模拟延迟分块 + 自造 native session id。用途:全链路 e2e、开箱 demo、adapter 参照实现。

### 6.10 新 agent 接入手册(README 将原文收录)

> 支持一个新的 headless CLI agent(aider、goose、openclaw-CLI…):① 新建 `internal/adapter/<name>/`,实现 5 个方法,核心工作只有"命令拼装 + 输出→Event 纯函数解析器";② golden 样本单测;③ 本地 `agentctl hub`(自用)+ `agentctl runner` + `agentctl chat self/<name>` 冒烟;④ 提 PR:一个新包 + main.go 一行 import。**其余系统组件零改动**。

## 7. 协议

### 7.1 REST(对外,前缀 `/api/v1`;鉴权 Bearer)

| Method           | Path                                                                           | 语义                                                           |
| ---------------- | ------------------------------------------------------------------------------ | -------------------------------------------------------------- |
| GET              | `/healthz`                                                                     | 免鉴权存活                                                     |
| GET              | `/api/v1/meta`                                                                 | 免鉴权能力文档(版本 + capabilities,§7.1.8)                     |
| POST             | `/agents`                                                                      | 注册(见 §7.3 注册流) → 201 record                              |
| GET              | `/agents?owner=&type=&status=`                                                 | 全员可见 public;响应为**脱敏视图**                             |
| GET/PATCH/DELETE | `/agents/{id}`                                                                 | owner 才可写;PATCH 支持 name/description/visibility/conn.native/policy;DELETE 有 active session → 409(`?force` 级联关闭) |
| POST             | `/agents/{id}/check`                                                           | owner/runner 触发实时健康检查                                  |
| POST             | `/agents/{id}/messages`                                                        | 一次性提问 → **200 NDJSON**(`Event` 逐行 + 结束帧);幂等见 §7.1.6 |
| POST             | `/sessions` / GET `/sessions` / GET `/sessions/{id}`                           | 会话管理                                                       |
| POST             | `/sessions/{id}/close`                                                         | 暂停会话:保留记录、拒绝新 turn(§7.1.9)                        |
| DELETE           | `/sessions/{id}`                                                               | 删除会话及其 turn/事件;运行中 409 busy(§7.1.9)                |
| POST             | `/sessions/{id}/messages`                                                      | 续轮 → NDJSON;同 session 并发 turn → 409 busy;幂等见 §7.1.6    |
| GET              | `/sessions/{id}/turns`                                                         | 会话内 turn 列表(新→旧,分页,§7.1.1)                          |
| PUT/DELETE       | `/sessions/{id}/share`                                                         | 生成/撤销只读分享链接(§7.1.7)                                  |
| GET              | `/turns/{id}`                                                                  | 单条 turn 记录(owner)                                          |
| GET              | `/turns/{id}/events?after=&limit=`                                             | 事件回放/实时续传 → NDJSON + end 帧(§7.1.5)                    |
| POST             | `/turns/{id}/cancel`                                                           | 取消运行中的 turn → 202(§7.1.5)                                |
| POST             | `/api-keys` / DELETE `/api-keys/{id}`                                          | 用户自助管理凭证                                               |
| GET              | `/.well-known/oauth-authorization-server` / `/.well-known/oauth-protected-resource` | 免鉴权 OAuth 发现文档(§8.2)                                    |
| POST             | `/oauth/register`                                                              | 动态注册公共 MCP 客户端(RFC 7591)                              |
| GET/POST         | `/oauth/authorize`、`/oauth/approve`                                           | PKCE 授权(带 API token 直接 302,否则同意页)                   |
| POST             | `/oauth/token`、`/oauth/revoke`                                                | 授权码换令牌 / 吊销令牌(RFC 7009)                              |

**admin 端点(admin-token Bearer,不经用户 key)**:`POST /admin/users`(建用户,响应含一次性 key,§9)、`POST /admin/runner-keys`(签发 runner key,§4)、`GET /admin/runners`(runner 连接与运行时指标,§7.2.4)、`GET /admin/metrics`(hub 级指标,§15.2)、`GET /admin/audit`(审计查询,§15.3)。

#### 7.1.1 列表分页

列表端点(`GET /agents`、`GET /sessions`、`GET /admin/audit`)统一:`limit`(默认 50,最大 200)、`cursor`(不透明游标,服务端编码 `created_at + id`);响应 `{"items":[…],"nextCursor":"…"}`,`nextCursor` 为空表示已到底。v1 不做总数统计(避免全表 COUNT)。

#### 7.1.2 关键请求/响应示例

**注册**(owner 视角)
```jsonc
POST /api/v1/agents                // Bearer <user token>
{
  "name": "my-claude", "type": "claudecode",
  "visibility": "public", "description": "编码助手",
  "conn": { "mode": "ws-connector",
            "native": { "binary": "claude", "model": "opus", "workdir": "~/proj" } }
}
→ 201
{ "id": "ag-k3f9d2", "status": "offline", "runnerId": null, "createdAt": "…" }
```
> 注:注册响应 `status` 恒为 `offline`(尚无 runner 认领);本机 runner 收到 `reconcile`(§7.3)后随即转 `online`(通常 <1s)。

**对话(NDJSON 流)**
```jsonc
POST /api/v1/agents/ag-k3f9d2/messages
{ "prompt": "mem 泄漏怎么排查?" }
→ 200 Content-Type: application/x-ndjson     // 每行一个 JSON 对象
{ "type": "status", "text": "queued" }
{ "type": "text",   "text": "先抓 pprof…" }
{ "type": "tool_call", "toolName": "Bash" }
{ "type": "tool_result", "toolCallId": "tc-1", "toolStatus": "completed", "text": "PASS" }
{ "type": "thinking", "text": "先检查调用点，再修改配置。" }
{ "type": "approval_request", "approval": {"id":"ap-…","kind":"command","command":"pytest -q","cwd":"/repo"} }
{ "type": "approval_resolved", "approval": {"id":"ap-…","decision":"accept","scope":"once"} }
{ "type": "result", "text": "先抓 pprof…(完整回答)", "sessionId": "b90b…" }
{ "type": "end", "turnId": "tn-8c1e", "sessionId": "cs-7f3a9c", "status": "done" }
```

#### 7.1.3 传输帧与 end 帧(NDJSON 协议)

- 流内每行是 `Event`(§6.1)或 **end 帧**;end 帧是传输层帧,不进 `EventKind`。
- 事件帧由 hub 统一赋值 `turnId` 与 `seq`(turn 内自增),调用方可据此判断断点位置。
- `{"type":"end","turnId","sessionId","status","error"?}`,`status ∈ done|error|canceled|timeout`;每个消息端点响应**恰好一条** end 帧收尾。
- HTTP 状态在流开始前确定:参数/鉴权错误在流前以普通 JSON 错误返回(4xx);turn 中途失败无法改状态码,以 `status=error` 的 end 帧表达。
- 续话:凭 `sessionId` 调 `POST /sessions/{id}/messages`;首次调用 `POST /agents/{id}/messages` 省略会话时由服务端建会话,`sessionId` 随 end 帧返回。
- 断开不终止执行:客户端断线只停止镜像,turn 继续跑到终点并可回放(§7.1.5)。消息端点的响应头带 `X-Turn-Id`/`X-Session-Id`。

#### 7.1.5 断线、重放与取消(durable turn)

- **turn 与 HTTP 请求解耦**:hub 以独立超时上下文执行 turn(agent `timeout` 优先,默认 10m),调用方断开不影响执行。
- `GET /turns/{id}/events?after=&limit=`:owner 可回放已结束的 turn,也可在 turn 运行中从任意 `seq` 续传——运行中的 turn 从内存事件日志实时推送,结束后的从 `turn_events` 读取;响应仍是 NDJSON,末尾跟一条 end 帧。`len(events)==limit` 表示可能还有下一页,用最后一条 `seq` 作为 `after` 继续。
- `POST /turns/{id}/cancel`:owner 取消运行中的 turn,返回 202,turn 以 `canceled` 收尾并回写(事件日志保留);对已结束的 turn 返回 409 `conflict`。CLI 交互模式的 Ctrl-C 走此接口,而不是静默断流。
- **进程重启收尾**:hub 启动时把上一个进程遗留的 `queued|streaming` turn 统一置为 `error`(error 文本 `interrupted by hub restart`),否则它们既无 runner 也可能无连接,回放时永远非终态。
- 保留策略:`turn_events` 随 turn/session/agent 级联删除;按保留期清理见 §12.3。

#### 7.1.7 只读分享链接(transcript share)

- `PUT /sessions/{id}/share {ttlSeconds}`(owner)生成 **expiring read-only link**,返回 `{"token","expiresAt","path"}`;默认 24h,最小 1m,最大 720h;重复调用即轮换 token(旧链接立即失效)。`DELETE /sessions/{id}/share` 撤销。
- 公开端点**不要求 Bearer**:`GET /api/v1/shared/sessions/{token}` 返回会话摘要 + agent 名(owner/name)与类型 + turn 列表(prompt 摘要、状态、错误、事件计数);`GET /api/v1/shared/sessions/{token}/turns/{id}/events` 以 NDJSON 回放该 turn 的持久化事件(仅终态 turn 追加 end 帧,运行中的 turn 由调用方带 `after` 轮询)。
- 脱敏边界:分享视图只暴露会话/轮次/文本,**永不**包含 `conn`(adapter 配置)、`nativeSessionId`、`shareToken` 本身或用户凭证;链接过期返回 410 `gone`,撤销后 404。
- 用途:把"我的 agent 干了什么"发给同事看,不需要给对方发 token;与 MCP/REST 的 live chat 无关,不产生副作用。

#### 7.1.6 幂等(Idempotency-Key)

- 两个消息端点接受 `Idempotency-Key` 请求头(大小写敏感,≤128B)。作用域是 `(调用者, agent)`:同一 scope 内同 key 的重复请求**不会**新建 turn。
- 首次请求在创建 turn 的同一事务里写 `idempotency_keys`(`request_hash = sha256(sessionId + prompt)`);重复请求:
  - turn 仍在运行 → 直接附加到实时事件流(等价 §7.1.5 的续传);
  - turn 已结束 → 从 `turn_events` 回放,响应头带 `X-Idempotent-Replay: true`;
  - prompt 与 `request_hash` 不一致 → 409 `conflict`(同 key 换请求视为客户端 bug)。
- 并发竞争由主键唯一性解决:插入冲突时读取已存在记录并回放,不需要分布式锁。
- 语义边界:重放的是**原始 turn 的完整输出**,不是"再执行一次";因此若 agent 有副作用,重试也不会重复触发。turn 只允许一个并发请求,幂等与 `409 busy` 不冲突(重试不持锁)。

#### 7.1.9 会话生命周期:暂停与删除

- **暂停 = `POST /sessions/{id}/close`**(owner):`status` 置 `closed`,会话与其 turn/事件仍可读、仍出现在会话列表(默认折叠);对已暂停会话续轮返回 409 `session_closed`。CLI 为 `agentctl sessions close`,Web 会话列表的 ⏸ 按钮走此接口。
- **删除 = `DELETE /sessions/{id}`**(owner,破坏性):同一事务内按 `turn_events → turns → sessions` 顺序删除(SQL Store 不依赖外键,手工级联;MemStore 同语义)。删除后 `GET /sessions/{id}`、`GET /turns/{id}` 及其事件回放均为 404;审计写 `session_deleted`(meta 带 agent id)。
- **运行中拒删**:hub 的 `chatrunner` 进程内 busy 表是单副本 hub 的权威判据,有 turn 运行时返回 409 `busy`,提示先调 `POST /turns/{id}/cancel` 停止再删,避免转录写到一半被清掉。
- **兼容性**:旧的 `DELETE /sessions/{id}` 语义从"关闭"改为"删除",关闭迁移到 `POST /sessions/{id}/close`;管理台与 CLI 已同步(`sessions close` = 暂停,新增 `sessions delete`)。

#### 7.1.4 错误响应与状态映射

错误统一 `{"error":{"code","message"}}`;code:`unauthorized|forbidden|not_found|conflict|agent_offline|runner_gone|session_closed|busy|bad_request|adapter_error|timeout|internal|too_many_requests|payload_too_large`。

| code | HTTP | 触发场景 |
| ---- | ---- | ---- |
| `unauthorized` | 401 | 缺/无效 token;admin 端点用非 admin token |
| `forbidden` | 403 | 越权(private agent 非 owner;non-admin 调 admin) |
| `not_found` | 404 | agent/session/turn/key 不存在 |
| `bad_request` | 400 | 字段校验失败(§9.1);超配额 |
| `method_not_allowed` | 405 | 未配置 CORS 时的 OPTIONS(§9.2) |
| `conflict` | 409 | 删有 active session 的 agent(无 `force`);同 session 并发 turn |
| `session_closed` | 409 | 向 closed session 发消息 |
| `payload_too_large` | 413 | 请求体 > 4 MB(§9.1) |
| `busy` | 429 | agent 队列满(§7.2.2);`Retry-After` 带建议秒数 |
| `too_many_requests` | 429 | 限流命中(§17) |
| `agent_offline` | 503 | agent 无 runner 连接(含 runner 未运行) |
| `runner_gone` | 503 | turn 执行中 runner 断连 |
| `timeout` | 504 | turn 超时(agent `timeout` 或 hub deadline) |
| `adapter_error` | 502 | runner 侧 adapter 执行失败(上游进程非零退出等) |
| `internal` | 500 | 兜底;仅在无更精确 code 时使用 |
| `gone` | 410 | 分享链接已过期(§7.1.7) |

#### 7.1.8 能力协商(`GET /meta`)

版本号只回答"是哪个二进制",不回答"能用什么"。`GET /api/v1/meta` 免鉴权返回:

```json
{
  "version": "0.1.0-dev",
  "protocolVersion": 2,
  "capabilities": {
    "turnEvents": true, "idempotency": true, "cancellation": true,
    "sessionShare": true, "agentPolicy": true, "approvals": true, "oauth": false
  }
}
```

- **客户端取舍**:CLI/控制台/MCP 消费者先读 `capabilities`,字段为 false 就不调用对应端点(而不是靠版本猜测);`oauth` 随配置的登录提供方动态变化。
- **runner 侧**:`welcome` 帧同时携带 `serverVersion`、`protocolVersion` 与同一份 `caps`;runner 发现 hub 协议号更高时记录"升级 runner"告警,但仍按已知能力工作。协议号比较只做**告警**不做拒绝——新增字段必须向后兼容,真正的行为差异一律由 capabilities 表达。
- **二进制版本唯一来源**:`protocol.Version`(ldflags 注入),`/healthz?verbose=1`、`/meta`、MCP server 的 version 字段与 `agentctl version` 共用。

### 7.2 WS 反向通道(`/ws/runner`,Bearer runner-key)

JSON 帧,`type` 区分;双方均含 `requestId`(下行发起用 `turnId`,上行事件回带):

| 方向 | 帧                                                                                     | 说明                                   |
| ---- | -------------------------------------------------------------------------------------- | -------------------------------------- |
| R→H  | `hello{runnerId, hostname, adapters:[{name,version,caps}], claims:[{agentName,type}]}` | 拨通即上报本机能力与要认领的 agent     |
| H→R  | `welcome{assignedAgents:[...]}`                                                        | hub 完成记录↔runner 绑定,status→online |
| H→R  | `execute{requestId, agentName, prompt, nativeSessionId, deadlineAt}`                   | 一个 turn                              |
| R→H  | `event{requestId, event:Event}`                                                        | 逐条上行(hub 原样转发 B 的 NDJSON 流)  |
| R→H  | `end{requestId, kind:"turn_end"}` / `end{requestId, kind:"error", message}`            | turn 终态                              |
| H→R  | `approval_decision{requestId, approvalId, approvalDecision, approvalScope}`             | 将用户审批决定送回阻塞中的原生 Agent   |
| H→R  | `cancel{requestId}`                                                                    | B 断开/超时/Ctrl-C                     |
| R→H  | `heartbeat{}` ↔ H→R `heartbeat{serverNow}`                                             | 30s;两次未 pong → 判 offline           |
| H→R  | `replaced{}`                                                                           | 同 agent 新连接顶替旧连接              |

背压：Hub 限制每个 Agent 的在途请求数；Runner 按 Agent 串行执行，不同 Agent 可以并行，从而支持同一 Runner 上 A 调用 B。执行帧到达时先登记取消，再启动 goroutine 等待该 Agent 的执行位置。排队等待响应取消和 deadline，已取消工作不启动 adapter；连接断开会取消该连接的活动和排队工作。同一会话仍由 Hub 限制为一次一轮。

health check:`POST /agents/{id}/check`(§7.1)的实时探测复用本通道:H→R `check{requestId, agentName}` → runner 执行 adapter Detect → R→H `check_result{requestId, ok, detail}`;hub 回填 `last_check` 与 status。

#### 7.2.1 连接状态机

```
runner 进程启动
     │
     ▼
┌─────────┐  dial 成功  ┌──────────┐  welcome 含 assignedAgents
│Dialing  │───────────►│Connected │──────────────────────────────┐
└────┬────┘             └────┬─────┘                              │
     │ dial 失败              │ 收到 replaced / WS 断 / 心跳超时    ▼
     │ (指数退避)              ▼                              ┌─────────┐
     └───────────────► ┌──────────┐    指数退避后重连         │Claiming │
                       │Disconnected│◄────────────────────────└────┬────┘
                       └──────────┘                                │ claim 完成
                                                                  ▼
                                                            ┌─────────┐
                                                            │ Online  │
                                                            └────┬────┘
                                                                 │ 收到 replaced / WS 断
                                                                 ▼
                                                           Disconnected
```

- **Dialing**:初始连接阶段;指数退避重连(`1s → 2s → 4s → ... → 30s cap`,带 20% 抖动防惊群)。
- **Connected**:已发送 `hello`,等待 `welcome`;若 5s 内未收到 `welcome`,断开重连。
- **Claiming**:hub 校验 `claims`(agent 存在、owner 匹配、type 匹配)并通过 → `welcome`;任一 claim 失败,hub 在 `welcome` 中标注 `failedClaims`,runner 不进入 Online 并记录日志。
- **Online**:稳定工作状态;runner 可接收 `execute` 帧并响应。
- **Disconnected**:WS 断开或收到 `replaced`;自动进入 Dialing 重连。

#### 7.2.2 帧约束

| 参数              | 默认值            | 说明                                                                   |
| ----------------- | ----------------- | ---------------------------------------------------------------------- |
| 最大帧大小        | 4 MB              | 覆盖 prompt 内联、大段事件文本;超限 → hub 断连并记录 `frame_too_large` |
| 写超时(单帧)      | 10s               | 写满则断连,避免慢消费方拖死 hub goroutine                              |
| 读超时(空闲)      | 60s               | 两次心跳间最多容忍 1 次漏 ping;超过 60s 无帧到达 → hub 断连            |
| 并发 execute 队列 | 8 turns / agent   | 超过 → hub 拒绝新 turn,返回 `busy` 给 B(`session_busy` 错误码)         |
| 事件缓冲(channel) | 256 events / turn | runner→hub 上行 buffer;溢出时 runner 日志告警但不丢弃(改为阻塞)        |

#### 7.2.3 重连协议细节

1. runner 侧 WS 关闭(无论原因)→ 进入 `Disconnected` → 按退避调度重连。
2. 重连时重新发送 `hello`,`claims` 与上次相同(本机 config 未变)或根据本地 state 更新(若用户在此期间 `register`/`unregister` 过)。
3. hub 侧检测同一 `runnerId` 重连:**复用已有 runner record**,不创建新实例;断线期间的 turn 请求已因 503 offline 返回给 B,不补发。
4. hub 侧检测同一 agent 的新 runnerId(如宿主换了机器):**顶替旧 runner**,旧连接收到 `replaced` 帧后主动断开,新 runner claim 成功进入 Online。
5. hub 侧 WS listener 重启(进程重启)→ 所有 runner 断开;runner 侧退避重连,在 hub 启动就绪后自动恢复。

#### 7.2.4 连接可观测性

每个 runner 连接在 hub 侧维护运行时指标(内存 map,不持久化):

```go
type RunnerMetrics struct {
    ConnectedAt     time.Time
    LastMessageAt   time.Time
    TurnsExecuted   int64
    TurnsFailed     int64
    EventsRelayed   int64
    BytesUp         int64
    BytesDown       int64
    Reconnects      int64
    ClaimedAgents   []string
}
```

通过 `/api/v1/admin/runners`(admin-only)或 `/healthz?verbose`(debug 模式)暴露,用于运维排障与 §15 指标聚合。

### 7.3 注册流(A 首次挂 claude 上中心)

```
A: agentctl login <hub> --token …            # 用户 key(注册写入用)
A: agentctl runner --hub <hub> --key-file …  # runner-key(通道用),连上即 Online
A: agentctl register my-claude --type claudecode --visibility public --desc "编码助手"
   ① CLI → control.sock op=check:runner 侧 adapter.Open+Validate+Detect,失败即在本地报错(不产生 hub 记录)
   ② CLI → POST /agents(用户 token,conn.native=cfg)→ 201 status=offline
   ③ CLI → control.sock op=reconcile → runner 拉取 owner=me 记录 → claim → status=online(通常 <1s)
```

**本地控制通道**:runner 启动即监听 unix socket(默认 `~/.agent-runner/control.sock`,0600,JSON 行协议),供本机 CLI 做"执行前置校验"与"立即对账"(Windows 为非目标,§1):

| op | 请求 | 响应 |
| ---- | ---- | ---- |
| `check` | `{"op":"check","type":"claudecode","config":{…}}` | `{"ok":true,"detect":{"version":"2.x","detail":"…"}}` 或 `{"ok":false,"error":"…"}` |
| `reconcile` | `{"op":"reconcile"}` | `{"ok":true}`(触发立即对账认领,§4) |
| `status` | `{"op":"status"}` | `{"runnerId":"rn-…","hub":"wss://…","connected":true,"claims":["my-claude"]}` |

**对账(claim)规则(§4 的实现侧)**

- runner 的认领集合 = hub 上 `ownerId=me 且 conn.mode=ws-connector` 的记录,可用 `--claim-filter <regex>` 按 name 过滤(多宿主用户);本机无对应 adapter 或 Detect 落空的记录保持 offline,runner 记 INFO 日志,不算错误。
- 认领冲突(多台 runner 抢同一记录)按 §7.2.3-4 的"后到顶替"语义处理,同一时刻至多一条活跃连接。
- socket 不存在(runner 未运行):CLI 打警告 `runner not running; local detect skipped` 并继续 ②(hub 侧仅做 JSON schema 基础校验,§9.1);Validate/Detect 延迟到 runner 启动对账时执行,失败则记录 `last_check.ok=false` 供 owner 排查。

## 8. MCP Server(挂 hub)

```go
s := mcp.NewServer(&mcp.Implementation{Name: "agent-registry", Version: ver}, nil)
mcp.AddTool(s, &mcp.Tool{Name: "list_agents", ...}, listAgents)   // 输出脱敏摘要,只读
mcp.AddTool(s, &mcp.Tool{Name: "get_agent",   ...}, getAgent)     // 单个 agent 元数据,只读
mcp.AddTool(s, &mcp.Tool{Name: "chat",        ...}, chatTool)     // {agent, prompt, sessionId?}
mcp.AddTool(s, &mcp.Tool{Name: "start_chat",  ...}, startChat)    // 异步提交并返回执行 ID
mcp.AddTool(s, &mcp.Tool{Name: "get_turn",    ...}, getTurn)      // 状态和终态结果
mcp.AddTool(s, &mcp.Tool{Name: "get_turn_events", ...}, getTurnEvents) // 事件快照和游标
mcp.AddTool(s, &mcp.Tool{Name: "cancel_turn", ...}, cancelTurn)   // 请求取消
h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil)
mux.Handle("/mcp", authMiddleware(h))     // 与 REST 同一 Bearer 中间件
```

**tool 定义(输入/输出 JSON Schema 摘要)**

```jsonc
// list_agents —— 输入
{ "type": "object", "properties": {
    "owner": { "type": "string", "description": "按 owner 过滤(可选)" },
    "type":  { "type": "string", "description": "按 adapter 类型过滤(可选)" }
  }, "additionalProperties": false }
// list_agents —— 输出(text content 内 JSON)
{ "selfAgentId": "ag-k3f9d2", "agents": [
    { "id": "ag-k3f9d2", "name": "pony/claude-main", "type": "claudecode",
      "status": "online", "description": "通用编码助手", "self": true } ] }

// get_agent —— 输入
{ "type": "object", "properties": {
    "agent": { "type": "string", "description": "owner/name 或 agent id" }
  }, "required": ["agent"], "additionalProperties": false }
// get_agent —— 输出
{ "id": "ag-k3f9d2", "name": "pony/claude-main", "type": "claudecode",
  "status": "online", "visibility": "public", "description": "通用编码助手",
  "self": true, "lastCheck": { "at": "...", "ok": true, "detail": "" } }

// chat —— 输入
{ "type": "object", "properties": {
    "agent":     { "type": "string", "description": "owner/name 或 agent id" },
    "prompt":    { "type": "string", "description": "用户消息" },
    "sessionId": { "type": "string", "description": "续话时带上一轮返回的 sessionId(可选)" },
    "idempotencyKey": { "type": "string", "description": "重试同一消息时复用的 key，最长 128 字节(可选)" }
  }, "required": ["agent", "prompt"], "additionalProperties": false }
// chat —— 输出
{ "result": "完整回答文本", "sessionId": "cs-7f3a9c", "turnId": "tn-8c1e", "status": "done" }
```

- `chat` 是**阻塞调用**：等待整 turn 结束（受 agent `timeout` 约束，默认 10m）。执行使用脱离请求生命周期的上下文，MCP 断开或取消等待不会停止执行；主动停止使用 `cancel_turn`。
- `start_chat` 使用相同输入、校验、限流和执行策略，提交后立即返回 `{turnId, sessionId, status, replayed}`。`idempotencyKey` 复用已有执行；prompt 或显式 sessionId 不匹配时报冲突。
- `get_turn {turnId}` 返回 `{turnId, sessionId, status, result?, resultTruncated?, error?}`。活动执行立即返回状态；终态从持久化事件提取最后一个 result，缺少或为空时拼接 text。结果限制为 64 KiB UTF-8 前缀，并明确标注截断。
- `get_turn_events {turnId, after?, limit?}` 返回 `{turnId, sessionId, status, events, nextAfter, hasMore}`。`after` 是非负事件序号，默认 0；`limit` 默认 100，最大 500。底层存储单次查询最多 200 条，MCP 层组合页面并多读一条判断 `hasMore`。先读执行状态再读事件，避免报告终态却遗漏并发写入的最后事件。未终结且 `hasMore=false` 时，调用方仍需稍后查询。
- `cancel_turn {turnId}` 返回 `{turnId, sessionId, status:"canceling"}`；最终状态通过 `get_turn` 确认。终态执行不可取消。所有执行查询和取消要求会话属于当前用户。
- 输出规模控制:`list_agents` 文本输出控制在 2 KB 内(agent 数 >20 时只回前 20 个 + `"truncated":true`),全量用 `discover`(§5.4)。

- tool 输出聚合 result 事件文本(一次 tool call 一问一答,符合 MCP 语义;流式增量不进 MCP)。
- `chat` / `start_chat` 通过结构化 `sessionId` 返回会话标识；后续向同一 Agent 传入该 ID 保留上下文。调用方负责传递不同 Agent 之间的讨论内容。异步完成采用主动查询，不提供客户端后台唤醒。
- 每 agent 展开为独立 tool(`pony__claude-main`)是更"Claude 原生"的体验,但 tool 数随注册量无界 → v1 用通用 tool + `list_agents` 引导;展开列 §12。

#### 8.1 工具范围(API key scope)

- user key 可带 `scopes`(`api_keys.scopes` JSON 列;REST `POST /api/v1/api-keys` 的 `scopes` 字段、CLI `agentctl api-key create --scope`):
  - `mcp:read`:`list_agents`、`get_agent`;
  - `mcp:chat`：`chat`、`start_chat`、`get_turn`、`get_turn_events`、`cancel_turn`。对话内容读取属于此范围，元数据只读 key 不获得对话访问权。
- 空 `scopes` = **全量**(兼容旧 key;runner key 永不获得 MCP tool)。只签发 `mcp:read` 即为"只读 key":它能看注册表,但不能替调用者向任何 agent 发消息。
- 每次 MCP 请求由 `authUser` 把 key 的 scope 落到 ctx(`auth.MCPAccess`),tool handler 入口校验:缺 scope 直接返回 permission denied(不再往下触达 chatrunner)。管理 token 视为全量。
- 设计意图对齐 T3 Code 的 tool access level:**限制的是被注入后能调用的动作面**,不是网络权限;真正的边界仍是 token 本身,所以只读 key 也应在泄露时吊销。
- 未在 MCP `tools/list` 层做过滤（客户端能看到全部七个 tool，越权调用返回错误）；按 scope 动态裁剪 tools/list 列入 §12。
- 注意:scope 只约束 MCP;REST(`POST /agents/{id}/messages` 等)仍按 key 原权限工作,因为 Web 控制台没有独立会话体系。若要多层防护,应另发只读 runner/user 体系(§12)。

#### 8.2 MCP 的 OAuth 2.1(PKCE)

MCP 规范要求 HTTP 传输支持 OAuth;T3 Code 的 `/mcp` 就是"服务端即授权服务器 + PKCE 公共客户端"的形态,这里对齐同样的行为,同时保留静态 Bearer key(§8.1)兼容:

- **发现**:`GET /.well-known/oauth-authorization-server`(RFC 8414)给出 `authorization_endpoint`/`token_endpoint`/`registration_endpoint`、`code_challenge_methods_supported:["S256"]`、`scopes_supported`;`GET /.well-known/oauth-protected-resource`(RFC 9728)把 `resource` 指向 `<hub>/mcp`。未鉴权访问 `/mcp` 的 401 带 `WWW-Authenticate: Bearer resource_metadata="…"`,客户端无需预配置即可自举。
- **动态注册**:`POST /oauth/register`(RFC 7591)创建公共客户端(无 secret,`token_endpoint_auth_method=none`)。`redirect_uris` 必须 https,或 http 回环地址(`127.0.0.1`/`::1`/`localhost`),不允许 fragment。
- **授权**:`GET /oauth/authorize` 校验 `client_id`、精确匹配的 `redirect_uri`、`response_type=code`、`code_challenge_method=S256` 与 43..128 字符的 base64url SHA-256 challenge。身份来自 `Authorization: Bearer <user key>`(或 `?access_token=`,两条路径都要求 user-scope key,runner key 一律拒绝)。没有 header/参数时返回一个极简同意页,表单 POST 到 `/oauth/approve`,由用户粘贴 API token —— hub 不保存浏览器会话,所以不引入 cookie 登录。通过后 302 回 `redirect_uri?code=…&state=…`(code 5 分钟有效)。
- **兑换**:`POST /oauth/token` 接收 form(或 JSON)的 `grant_type=authorization_code`、`code`、`client_id`、`redirect_uri`、`code_verifier`;服务端重算 S256 校验后原子消费授权码(单条 `UPDATE … WHERE used_at IS NULL`,并发兑换只有一个成功),返回 `{access_token:"mcp_at_…", token_type:"Bearer", expires_in:2592000, scope}`。错误一律 `invalid_grant`/`invalid_request`,不泄露细节。
- **使用**:`mcp_at_…` 走与 API key 相同的 `authUser`,但凭证 scope 记为 `mcp`:只能打 `/mcp`,**不能**调用 REST(403)。MCP tool 权限仍由 token 的 `scope` 决定(`mcp:read`/`mcp:chat`),落到 `auth.MCPAccess` 后与 §8.1 同一套校验。
- **吊销**:`POST /oauth/revoke`(RFC 7009)按 token 值把 `revoked` 置真,未知 token 也回 200;令牌本身只存 sha256。
- **审计**:`oauth_client_registered`、`oauth_token_issued` 写入 `audit_log`;同意页 token 校验失败记 `auth_fail`。
- 限制:授权码/令牌都是不透明随机串(32 字节 base64url),不做 JWT;单 hub 部署下由 SQL Store 唯一键保证一次性;多副本部署需要把限流/连接态一起外移(§12)。

#### 8.3 Agent 执行时自动注入 MCP

> 本节是现有设计 §8 之上的增量实现，不改变 `list_agents` / `chat` 等工具和 Bearer scope 的语义。

为了让由本项目 Runner 执行的 Agent 开箱即可发现、调用其他 Agent，Hub 对每一轮对话做**请求级 MCP 注入**：

1. REST 与 MCP 请求进入 `authUser` 后，从当前 `Authorization: Bearer <token>` 与对外 base URL 构造 `protocol.MCPBinding{URL:"<base>/mcp", Token:"<token>"}`。
2. binding 经 `chatrunner.Request.MCP`、Runner WebSocket `execute` 帧（`mcpUrl` / `mcpToken` / `mcpAgentId`）传入 `adapter.ChatRequest.MCP`；`chatrunner` 把当前目标 Agent 的 ID 写成 `AgentID`，它只属于当前 Turn，不进入 Agent `conn.native`、数据库或持久化会话。
3. 适配器把它作为**额外的**原生 MCP Server（固定名称 `agent-registry`）注入本轮进程：
   - Claude Code：`--mcp-config=<JSON>`，header 使用 `${AGENT_REGISTRY_MCP_TOKEN}`，明文 Token 仅在子进程环境。
   - Codex：`-c mcp_servers.agent-registry.url=...` 与 `bearer_token_env_var=AGENT_REGISTRY_MCP_TOKEN`。
   - OpenCode：合并 `OPENCODE_CONFIG_CONTENT`；交互审批模式（ACP）通过 `session/new` 的 `mcpServers` 注入。
   - ACP：`session/new` / `session/load` 的 `mcpServers` 使用 `{type:"http", name, url, headers:[...]}`。
   - Pi：无内置 MCP，使用每轮 `0600` 临时扩展桥接 Streamable HTTP；Token 走环境变量，Turn 结束清理文件。
   - oh-my-pi：使用 `omp acp`，在 `session/new` / `session/load` 的 `mcpServers` 中注入 Registry HTTP Server；当前不读取或改写 OMP 本机 `mcp.json`。
4. Adapter 在 Registry MCP 请求中附带 `X-Agent-Registry-Agent-ID: <AgentID>`。Hub 的 `list_agents` 用该 ID 返回顶层 `selfAgentId` 并在对应条目上设置 `self:true`，`get_agent` 也对自身返回 `self:true`；该头只用于识别，不参与授权，scope 仍由 Bearer Token 决定。
5. 嵌套 MCP 调用继续转发当前请求的 binding，并对下游 Agent 重新写入其自身 ID，因此 A 委派 B、B 再发现 C 时 B 能识别自己，调用仍保持同一用户身份和 scope；Hub 不提升权限。REST 对话、MCP 对话、本地 Hub 与远程 Hub 复用同一链路。
6. 直接连接 Hub、但不是由本项目 Runner 启动的外部 Agent 不受此注入影响，仍需按 §8 手工配置。

安全性：`MCPToken` 只存在请求上下文、Runner 帧与子进程环境中，不写日志/数据库；它等同于本次请求携带的 Bearer 凭证，Turn 结束即丢弃。

## 9. 安全模型

- **信任根**:中心管理员可信(部署者即用户)。Bootstrap:首启生成 admin token;`agentctl hub admin create-user --name bob` 发 key;runner-key 挂用户下发放。无自助注册入口(P1:邀请制)。
- **鉴权**:全端点 Bearer(token 哈希比对);`visibility=private` 仅 owner;MCP 同样走用户 token —— B 的 claude 能调什么 = B 的视角,越权即 403。
- **跨机执行信任(本设计最大的新风险面)**:B 的 prompt 在 A 的机器上执行、A 的 agent 可能有工具/文件系统权限。**v1 立场:public agent 的 owner 是"自愿公开算力/会话"语义**,与"公开 SSH 账号"同级;缓释:审计(turn 摘要+计数)、rate limit(每用户每分钟 N turn,可配)、超时强杀、`--visibility private` 默认建议、工作目录圈定(`workdir` 约定)。P1:宿主对 prompt 内容做关键词/正则策略(`allowlist`,存 config,runner 本地执行 —— 中心不背审内容责任)。
- **传输**:生产要求 TLS(hub `--tls-cert/--tls-key`);明文 http 仅限 demo/内网,runner dial 失败时给出明确提示。Hub 日志掩码 config 中 `apiKey/token` 键。
- **注入面**:adapter config 的 `binary/args` 由**宿主自己**提供,exec 用 `exec.Command` 显式 argv(不经 shell)拼接,无远端注入路径。

### 9.1 输入校验与过滤

**威胁**:恶意或错误的输入可能导致服务异常、资源耗尽或注入攻击。

| 字段              | 校验规则                                                                             | 失败处理                                                                   |
| ----------------- | ------------------------------------------------------------------------------------ | -------------------------------------------------------------------------- | ---------------------------- |
| `prompt`          | UTF-8 有效;长度 ≤ 1 MB(覆盖大段代码粘贴);禁止 NUL 字节                               | 400 `bad_request`                                                          |
| `name`            | `^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`(DNS-1123 label);长度 1-63                     | 400 `bad_request`                                                          |
| `description`     | UTF-8;长度 ≤ 2 KB;HTML 转义后存储(防 XSS)                                            | 400 `bad_request`                                                          |
| `visibility`      | 枚举: `private` \| `public`;默认 `private`(最小暴露原则)                             | 400 `bad_request`                                                          |
| `conn.native`     | 由 runner 侧 adapter `Validate()` 校验;hub 仅做 JSON schema 基础校验(类型、必填字段) | 400 `bad_request`                                                          |
| `binary` / `args` | 禁止 shell 元字符(`;`, `                                                             | `, `&`, `$`, `` ` ``);`binary` 必须在 PATH 或绝对路径;`args` 数组长度 ≤ 32 | 400 `bad_request`(runner 侧) |
| `timeout`         | 正则 `^\d+[smh]$`;范围 1s-1h;默认 10m                                                | 400 `bad_request`                                                          |

**深度防御**:

- Hub 侧:所有 JSON 请求体限制 4 MB(`http.MaxBytesReader`);超限 → 413 `payload_too_large`。
- Runner 侧：adapter 启动子进程前校验 Agent 自己的 `workdir` 存在且为目录；若不存在则报错，不自动创建（防路径穿越）。`workdir` 属于 Agent 注册配置，而不是 Runner 全局配置，因此同一 Runner 上的不同 Agent 可分别工作在不同仓库/目录。
- 日志脱敏:`prompt` 截断至 200 字符后记录;`apiKey`、`token` 字段替换为 `***`;`conn.native` 整体不落审计日志,仅记录 `agentId` 与 `type`。

### 9.2 HTTP 安全头与 CORS

Hub 作为 HTTP server,对所有响应注入安全头(防御纵深,即使 v1 无浏览器前端):

```go
func securityHeaders(next http.Handler) http.Handler {
    return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        w.Header().Set("X-Content-Type-Options", "nosniff")
        w.Header().Set("X-Frame-Options", "DENY")
        w.Header().Set("X-XSS-Protection", "0") // 现代浏览器已弃用,显式关闭
        w.Header().Set("Referrer-Policy", "no-referrer")
        w.Header().Set("Cache-Control", "no-store") // API 响应不缓存
        if r.TLS != nil {
            w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
        }
        next.ServeHTTP(w, r)
    })
}
```

**CORS**(Cross-Origin Resource Sharing):

- v1 **默认关闭 CORS**(无浏览器前端;CLI 与 MCP client 均为同源或无 Origin 头)。
- 若未来支持 Web UI,通过 `--cors-origins` 白名单配置(如 `https://dashboard.example.com`);不允许 `*` 通配符(安全风险)。
- 预检请求(`OPTIONS`)若未配置 CORS → 405 `method_not_allowed`。

### 9.3 凭证生命周期管理

| 凭证类型     | 生成                                                          | 存储                                                  | 轮换                       | 撤销                    |
| ------------ | ------------------------------------------------------------- | ----------------------------------------------------- | -------------------------- | ----------------------- |
| Admin token  | 首启自动生成(32B 随机,base62)                                 | `~/.agent-registry/admin-token`(0600)                      | 手动:删除文件重启          | 删除文件重启            |
| User API key | `agentctl hub admin create-user` 或 `agentctl api-key create` | DB:仅 `tokenHash`(bcrypt/sha256);明文仅创建时返回一次 | 手动:delete 旧 + create 新 | `DELETE /api-keys/{id}` |
| Runner key   | `agentctl hub admin runner-key`                               | DB:同 user key;`scope=runner`                         | 同 user key                | 同 user key             |

**最佳实践**:

- 密钥长度:32 字节(256 bit),base62 编码后约 43 字符;前缀 `agt_` 便于日志识别与 grep。
- 哈希算法:v1 用 `sha256`(性能足够,无彩虹表风险);若未来开放自助注册(高并发),升级为 `bcrypt`(cost=12)。
- 审计:每次 token 使用记录 `lastUsedAt`(DB 更新,异步批量写,避免每请求写盘);异常模式(单 token 1 分钟内 >100 次)→ 日志告警。

### 9.4 跨机执行的信任边界与缓释

**核心风险**:B 的 prompt 在 A 的机器上执行,A 的 agent(claude code)可能有文件读写、shell 执行、网络访问权限。恶意 B 可构造 prompt 诱导 A 的 agent 执行危险操作(如 `rm -rf /`)。

**v1 信任模型**:

- **Owner 自愿公开**:A 将 agent 设为 `public` 即表示"自愿暴露算力/会话",类似开放 SSH 账号或 JupyterHub。
- **B 的 prompt 不可信**:runner 侧 adapter 不对 prompt 做语义分析(v1 不做内容审查),信任 A 的 agent 自身的沙箱(claude code 的 `--dangerously-skip-permissions` 默认关闭)。
- **审计与限流**:事后追溯(turn 摘要、计数、IP)、事中限流(防滥用,见 §17)、超时强杀(防 hang 住拖死资源)。

**P1 增强(宿主侧策略引擎)**:

```go
// runner 本地 config:~/.agent-runner/policy.yaml
policy:
  allowPatterns:
    - "^请帮我.*"
    - "^分析.*错误"
  denyPatterns:
    - "rm -rf"
    - "sudo "
    - "curl.*|.*sh"
  maxPromptLength: 100000  # 100 KB
  requireKeywords: []      # 如必须包含 "project-x" 才允许
```

Runner 在调用 adapter 前执行策略匹配(Go 正则,预编译);命中 `denyPatterns` → 拒绝并返回 `policy_denied` 错误给 hub,hub 转发给 B。策略文件 owner-only(0600),runner 启动时加载,变更需重启(或 SIGHUP 热加载,P2)。

## 10. 代码结构与风格

布局遵循标准 Go 项目约定:二进制入口在 `cmd/<name>/`,所有非对外库代码放 `internal/`(本项目不是被 import 的库,`internal` 让编译器强制边界;`adapter` 接口若将来要开放给第三方扩展,再提升为 `pkg/`)。

```
agent-registry/
├── go.mod                     # module agentregistry; go 1.26
├── cmd/agentctl/main.go       # 薄入口:装配 flag→hub / runner / CLI 三种角色
├── internal/
│   ├── adapter/               # §6 接口 + driver 注册表(仅 runner import)
│   │   ├── mock/  claudecode/  opencode/  http/
│   ├── protocol/              # 跨进程 DTO、Event、错误码、WS 帧(零依赖)
│   ├── store/                 # Store 接口 + mysql.go(含内嵌迁移) + memstore.go(测试替身)
│   ├── auth/                  # token 生成/哈希/scope
│   ├── hubapi/                # HTTP handlers + 中间件(auth/log/recover)+ NDJSON writer
│   ├── hubws/                 # runner 通道:帧编解码、连接表、认领
│   ├── hubmcp/                # MCP server(list_agents / chat tool)
│   ├── chatrunner/            # turn 调度:session 锁、超时、native id 回填
│   ├── client/                # REST/NDJSON Go client(CLI 与测试共用)
│   └── cli/                   # cobra 命令树,每个子命令一文件
└── README.md                  # 快速开始 + 部署 + §6.10 扩展手册
```

**风格**(Go 标准实践,不掺个人习惯):

- 工具链即规范:`gofmt`/`go vet` 强制,CI 跑 `golangci-lint` 默认集(staticcheck/errcheck/gosimple/ineffassign/unused),不手写风格分支。
- 命名:不 stutter(`adapter.Driver`、`hubapi.NewServer`、`protocol.Event`);缩写全大写(`SessionID`、`AgentID`);getter 无 `Get` 前缀;接口按行为命名、由**消费方定义**(`hubapi` 只声明它需要的 `chatTurn` 小接口)。
- 注释:每个导出符号以 GoDoc 惯例开头(`// Event is one streaming item…`),英文;段落/包级注释解释"为什么"而非"做什么";`//nolint` 必须带理由。
- 错误:`errors.New` 定义哨兵(`ErrNotFound`、`ErrConflict`、`ErrUnknownType`),`fmt.Errorf("...: %w")` 包装,`errors.Is/As` 判断;HTTP/WS 层做一次 error→状态映射(`hubapi/errors.go`),不在业务层拼字符串状态码。
- context:`ctx` 作首参且只透传,不存进 struct;所有 I/O 与 exec 受 ctx 控制;取消必须终止子进程组(`exec.CommandContext` + `Setpgid` 杀 `−pgid`)。
- 并发:store 以事务与条件更新保证一致性(InnoDB 行锁),进程内状态用 `sync` 原语且最小化锁面;turn 流式用 `iter.Seq` 而非裸 channel(见 §6.1);goroutine 生命周期由 ctx 界定,禁止无主 goroutine。
- 日志:`log/slog` 结构化字段,`--debug`→`LevelDebug`;库层不打日志,只返回 error(调用方决定呈现)。
- 测试:标准 `testing` + 表驱动 + `t.Parallel()`;golden 文件测解析器(`testdata/`);`memstore` 做测试替身,SQLite 集成测试默认运行,MySQL 集成测试由 `AGENTREGISTRY_TEST_MYSQL_DSN` 门控;e2e 在 `internal/` 内以 `package e2e_test` 形式起进程内 hub/runner;断言辅助手写小 helper,不引 testify(保持依赖最小)。
- 依赖:仅 cobra、gorilla/websocket、modelcontextprotocol/go-sdk、go-sql-driver/mysql;`go.mod` 不出现间接膨胀,提交前 `go mod tidy`。

## 11. 测试与验收

**单元**:adapter 解析器(实测 NDJSON golden)、store(memstore;SQLite 文件/内存集成测试默认运行;MySQL 集成测试 `AGENTREGISTRY_TEST_MYSQL_DSN` 可选)、auth、ws 帧编解码、router 超时/取消路径。
**e2e**(CI 可跑,全 mock,无真实模型):hub+runner 拉起 → A 注册 mock → B `discover/ask/chat` 多轮 → MCP client(`mcp.NewClient`+`CallTool`)对话 → 断线(杀 runner)→ offline 呈现 → 重连恢复 → 注销级联。
**手工冒烟**:本机 hub(自用)+ claudecode runner,`agentctl chat` 真对话续话;`claude mcp add` 在真实 claude 会话里调 `registry__chat`。
**性能预算**:单 hub ≥50 并发 runner、100 并发 turn;NDJSON 首 token 延迟 ≈ 真实 claude 首包时间(+<20ms 转发开销)。

## 12. 演进路线(已决/待决)

### 12.1 已决事项(v1 范围)

| 项                   | 决定                                                                             | 理由                                    |
| -------------------- | -------------------------------------------------------------------------------- | --------------------------------------- |
| 单二进制 vs 多二进制 | 单二进制 `agentctl`(子命令 hub/runner/cli);可选 symlink `agenthub`/`agentrunner` | 部署简单;Go buildmode 一致;减少版本漂移 |
| 默认端口             | 7788(hub,可配 `--addr`)                                                          | 未冲突;易记                             |
| 存储引擎             | SQLite(默认,纯 Go 驱动) / MySQL 8.x(可选,go-sql-driver/mysql)                  | 默认零运维快速部署;MySQL 提供集中备份、监控与更高并发上限 |
| 协议格式             | REST:JSON;WS:JSON 帧;NDJSON 流                                                   | 通用;易调试;工具生态好                  |
| Adapter 扩展机制     | Go package + init() 注册(仿 database/sql)                                        | 类型安全;零运行时开销;比 plugin 稳定    |
| 鉴权方式             | Bearer token(API key + runner key)                                               | 简单;够用;无 SSO 复杂度                 |
| 日志框架             | log/slog(标准库)                                                                 | 结构化;无第三方依赖;性能足够            |

### 12.2 待决事项(已规划,未启动)

| 项                        | 优先级 | 预计版本 | 备注                                                                |
| ------------------------- | ------ | -------- | ------------------------------------------------------------------- |
| 对话全文持久化            | P2     | v2       | 带保留策略(TTL/条数/容量);当前 turn 摘要足够排障                    |
| MCP per-agent tool 展开   | P3     | v2       | 量大时配 `--mcp-expand-top N`;当前两通用 tool 足够                  |
| 宿主侧 prompt 策略引擎    | P1     | v1.1     | 见 §9.4;正则 allowlist/denylist;runner 本地执行                     |
| config 信封加密(宿主公钥) | P1     | v1.1     | 威胁模型:中心不可信时才必需;当前明文存 DB(admin 可信)               |
| Hub 集群/联邦             | P4     | v3       | Store 接口已隔离;当前单实例足够;MySQL 可先做主从/云 RDS,SQLite 仅用于单 Hub 部署,分片再评估 |
| 组织/命名空间             | P2     | v2       | 当前 `<owner>/<name>` 展示约定;无需改表;v2 引入 `orgId` 外键        |
| Windows 支持              | P4     | 待定     | 需求驱动;adapter exec 需 `CreateProcess` 替代 `Setpgid`             |
| 自助注册(邀请制)          | P3     | v2       | 当前 admin 手动发 key;v2 引入邀请码 + 邮箱验证                      |
| OAuth2/OIDC 集成          | P4     | v3       | **GitHub 登录与通用 OIDC(Keycloak)已交付(v0.1,见 [github-auth-design.md](github-auth-design.md) / [oidc-auth-design.md](oidc-auth-design.md))**;JWKS 验签等特性列入待决 |
| Agent 版本管理            | P3     | v2       | 当前 adapter 无版本概念;v2 引入 `adapterVersion` 字段用于兼容性检查 |
| 多语言 SDK                | P4     | v3       | 当前仅 Go client;v3 考虑 Python/TypeScript SDK 封装 REST/WS         |

### 12.3 技术债与已知限制

| 项                      | 影响                                  | 缓解                                   | 计划                      |
| ----------------------- | ------------------------------------- | -------------------------------------- | ------------------------- |
| opencode adapter 已适配 | 事件格式已验证(step_finish/tool_use/text/error);parseLine + Validate 测试覆盖 | 已去除 experimental 标注;文档已更新 | — |
| 事件全文已持久化(交付)  | `turn_events` 随 turn 增长,无保留期   | 回放/续传/断线恢复已可用;级联删除     | v2 增加保留期/TTL 与按 agent 开关 |
| 单点 Hub                | 无高可用;宕机即全停                   | 单机足够小规模(50 runner);DB 用 mysqldump/主从备份 | v3 引入集群               |
| Web UI(已交付)         | v0.1 起内置 /ui 管理面板(Vue3 嵌入二进制,见 [frontend-design.md](frontend-design.md)) | 覆盖 agents/runners/审计/用户/凭证管理 | 已交付                    |
| 无指标聚合              | 仅运行时内存指标;无历史趋势           | `/healthz?verbose` 足够调试            | v2 引入 Prometheus export |

## 13. 里程碑

### 13.1 M1 内核闭环(预计 2 周)

**目标**:跨机对话可用;mock adapter 全链路跑通;e2e 测试绿。

**交付物**:

- protocol:DTO、Event、错误码、WS 帧定义
- store:SQLite / MySQL 两套 SQL 实现(共享 GORM 查询逻辑与 AutoMigrate 模型) + memstore 测试替身
- auth:token 生成/哈希/scope 校验
- hubapi:REST handlers(注册/发现/对话/会话管理) + 中间件(auth/log/recover)
- hubws:runner 通道(帧编解码、连接表、claim 逻辑)
- runner:WS client(重连、心跳、事件回传)
- adapter:mock driver(回显 + 模拟延迟)
- cli:register/list/ask/chat 子命令
- e2e:全 mock 测试(hub+runner+CLI+MCP client)

**验收标准**:

1. A 机器启动 runner + 注册 mock agent → hub 显示 online
2. B 机器 `agentctl ask A/mock "hello"` → 收到回显事件流
3. B 机器 `agentctl chat A/mock` → 多轮对话正常(含 session resume)
4. 杀 runner → hub 显示 offline → 重启 runner → 自动恢复 online
5. CI 跑 e2e 测试全绿(< 30s)

### 13.2 M2 真 agent + MCP(预计 2 周)

**目标**:claude code 真实可用;MCP 集成 claude code;audit/rate-limit 上线。

**交付物**:

- adapter:claudecode driver(stream-json 解析、session resume、权限提示)
- hubmcp:MCP server(list_agents/chat tool)+ Bearer 鉴权
- chatrunner:turn 调度优化(session 锁、超时、native id 回填)
- audit:turn 摘要 + 计数 + IP 记录
- ratelimit:每用户每分钟 N turn(可配)
- cli:chat REPL 增强(/sessions、/resume、/exit、Ctrl-C 中断)
- docs:README 部署指引 + 快速开始

**验收标准**:

1. A 机器 `agentctl register my-claude --type claudecode` → 真实 claude 子进程被驱动
2. B 机器 `agentctl chat A/my-claude` → 多轮对话正常(claude 真实响应)
3. B 在自己 claude code 里 `claude mcp add registry https://.../mcp` → 调 `registry__chat` 成功
4. 审计日志可见(turn 摘要、计数)
5. rate limit 生效(超限 → 429 too_many_requests)
6. 手工冒烟通过(本机 hub + claudecode runner)

### 13.3 M3 收口 + 扩展(预计 1 周)

**目标**:opencode/http adapter;TLS 文档化;discover 体验;性能验证。

**交付物**:

- adapter:opencode driver(JSON 事件流解析已验证) + http driver(直连模式)
- hubapi:TLS 支持(`--tls-cert/--tls-key`) + 文档
- cli:discover 增强(过滤、排序、表格美化)
- perf:压测脚本(50 runner、100 并发 turn) + 首包延迟报告
- docs:§6.10 扩展手册 + FAQ + troubleshooting

**验收标准**:

1. opencode adapter 实测通过(JSON 事件格式已验证,测试覆盖)
2. http adapter 联调通过(openclaw 或 mock HTTP server)
3. TLS 启用后,runner dial wss:// 正常;明文 http 仅 demo 模式
4. 压测通过:50 runner 并发、100 turn 并发、首包延迟 < 真实 claude 首包 + 50ms
5. discover 输出美观(表格对齐、颜色、状态图标)

**最终验收 demo(对齐原始需求)**:

1. A 机器:`agentctl runner --hub http://…` + `agentctl register my-claude --type claudecode --visibility public`
2. B 机器:`agentctl discover` 看到 A 的 agent;`agentctl chat …/my-claude` 多轮对话(A 机器可见 claude 子进程被驱动)
3. B 在自己 claude code 里 `claude mcp add --transport http registry https://…/mcp --header "Authorization: Bearer agt_xxx"`,提问时 B 的 claude 自动调用 `registry__chat` 访问 A 的 agent
4. 扩展验证:mock→claudecode→opencode 三次接入均只动 adapter 包 + 一行 import

## 14. 配置清单(实现侧速查)

### 14.1 hub

| Flag | 默认 | 说明 |
| ---- | ---- | ---- |
| `--addr` | `:7788` | 监听地址 |
| `--sqlite-path` | `<data-dir>/agentregistry.db` | SQLite 数据库路径;默认存储,与 `--mysql-dsn` 互斥 |
| `--mysql-dsn` | 空 | 可选 MySQL DSN:`user:pass@tcp(host:3306)/agentregistry?parseTime=true&loc=UTC&charset=utf8mb4` |
| `--data-dir` | `~/.agent-registry` | 本机文件目录:SQLite 默认位置、日志、admin token(§3.5) |
| `--tls-cert` / `--tls-key` | 空 | 成对提供即启用 TLS(生产必须,§9) |
| `--rate-limit` | `60/min` | 每用户 turn 限流(§17) |
| `--max-agents-per-user` | `50` | 注册配额(§17) |
| `--turn-queue` | `8` | 每 agent 并发/排队上限(§7.2.2) |
| `--log-format` | `text` | `text`/`json`(§15.1) |
| `--debug` | `false` | Debug 日志 + `/healthz?verbose` 详情 |

### 14.2 runner

| Flag | 默认 | 说明 |
| ---- | ---- | ---- |
| `--hub` | (必填) | `https://hub:7788`(https 自动升级为 wss) |
| `--key-file` | `~/.agent-runner/key` | runner-key 文件(0600,§4) |
| `--name` | hostname | runner 展示名(`hello` 帧) |
| `--claim-filter` | 空(全量) | 按 agent name 正则过滤认领(§7.3) |
| `--sock` | `~/.agent-runner/control.sock` | 本地控制通道(§7.3) |

### 14.3 优先级与敏感项

- 全组件配置优先级:**flag > 环境变量 > 配置文件**;`AGENTCTL_HUB` / `AGENTCTL_TOKEN` 供 CI 免落盘使用。
- 敏感文件一律 0600:hub 的 `admin-token`、CLI 的 `~/.agentctl/config.json`、runner 的 `key`。
- 日志中 `apiKey`/`token`/`*secret*` 键掩码为 `***`(§9.1),`--debug` 亦不打印明文凭证。

## 15. 可观测性(§7.2.4 指标聚合的落地)

### 15.1 日志规范

- 全组件用 `log/slog`(§10);固定字段:`ts, level, msg, component, requestId, turnId, agentId, userId, err`。
- 级别语义:`ERROR` 需人工介入(DB 损坏、TLS 失败);`WARN` 可自愈(断连重试、被顶替、限流触发);`INFO` 生命周期(注册/认领/turn 终态);`DEBUG` 帧级明细(仅 `--debug`)。
- 脱敏按 §9.1 三原则执行;prompt 截断 200 字符;`conn.native` 不出日志。

### 15.2 指标

- **hub 级**(内存计数器,`GET /api/v1/admin/metrics`,admin-only):

```go
type HubMetrics struct {
    UptimeSeconds  int64
    RunnersOnline  int64
    AgentsOnline   int64
    TurnsTotal     int64
    TurnsFailed    int64
    TurnsActive    int64
    ActiveSessions int64
    LastErrorAt    time.Time
}
```

- **runner 级**:§7.2.4 `RunnerMetrics`,经 `/api/v1/admin/runners` 聚合展示。
- `/healthz`:常驻极简 `{"ok":true}`(免鉴权,不泄内部状态);`?verbose` 仅在 `--debug` 模式返回版本与计数详情。

### 15.3 审计事件表(写入 `audit_log`,§3.6)

| action | 触发 | meta(脱敏后) |
| ---- | ---- | ---- |
| `register` / `unregister` | agent 写操作 | name,type,visibility |
| `chat` | 每次 turn 发起 | agentId,sessionId |
| `mcp_tool_call` | MCP tool 调用 | tool,agentId |
| `turn_error` | turn 终态 error/timeout | code |
| `auth_fail` | 401/403 | path,reason |
| `key_created` / `key_deleted` | 凭证管理 | keyId,name |
| `oauth_client_registered` | MCP 客户端动态注册(§8.2) | name,redirectUris(数量) |
| `oauth_token_issued` | 授权码换 MCP 访问令牌 | scope |

查询:`GET /api/v1/admin/audit`(admin,分页同 §7.1.1)。

## 16. 版本兼容与升级

### 16.1 版本三元组

| 版本 | 载体 | 现行 |
| ---- | ---- | ---- |
| 二进制版本 | `agentctl --version`;`/healthz` 返回 | 0.x(semver) |
| WS 协议版本 | `hello`/`welcome` 帧字段 `protocolVersion`(int) | 2（增加双向审批控制帧） |
| REST API 版本 | URL 前缀 | `/api/v1` |

### 16.2 兼容规则

- hub 校验 runner 的 `protocolVersion`:不等即拒绝连接,错误信息给"升级 runner"指引;协议演进时 hub 至少同时接受新旧两个版本一个发布周期。
- `/api/v1` 承诺**只增不改**:新增字段/端点视为兼容;语义变更走 `/api/v2` 并行。
- DB:hub 启动时按相同模型执行幂等 AutoMigrate;不支持降级,回退需恢复相应 SQLite 文件或 MySQL 备份。

### 16.3 升级与回滚流程

1. **备份**:SQLite 使用 `sqlite3 <db> ".backup backup.db"`(或停 Hub 后复制 `--data-dir`);MySQL 使用 `mysqldump --single-transaction agentregistry > backup.sql`(或云 RDS 快照)。
2. **升级 hub**:停进程 → 换二进制 → 启动(自动迁移)→ 核对 `/healthz` 版本。
3. **升级 runner**:逐台停 → 换二进制 → 启动(自动重连,§7.2.3-5);旧 runner 在协议兼容窗口内可继续工作。
4. **回滚**:停新 hub → 恢复备份文件 → 换回旧二进制;期间 runner 处于 `Disconnected` 退避重连,自动恢复。

## 17. 限流与配额(§9.4 缓释的落地)

### 17.1 维度与默认值

| 维度 | 默认 | 执行点 | 超限响应 |
| ---- | ---- | ---- | ---- |
| 每用户 turn 速率 | 60/min,突发 10 | hub 内存令牌桶(userId) | 429 `too_many_requests` + `Retry-After` |
| 每 agent 并发+队列 | 8(§7.2.2) | chatrunner | 429 `busy` |
| 每用户注册 agent 数 | 50 | 注册校验(§9.1) | 400 `bad_request` |
| 未认证请求速率 | 30/min/IP | auth 中间件(防爆破) | 429;IP 取 `RemoteAddr`(反向代理场景 P1) |

### 17.2 实现约束

- 单实例内存计数即可(重启清零可接受);限流状态无持久化与跨实例共享需求,不再引入 Redis 组件;未来多实例部署时抽 `Limiter` 接口换共享计数实现。
- 令牌桶按需惰性补充(记录上次补充时间),不跑定时器;每 key 一条互斥计数,key 数上限 10k(LRU 淘汰)防内存膨胀。
- 命中写审计(`chat`/`auth_fail` + `meta.reason=rate_limited`)并 WARN 日志;与 §9.3 的异常模式告警联动。

## 18. 桌面端本地工作区与并行对比

桌面端新增的 Orca-inspired 本地工作流由 Tauri/Rust 管理本机 Git 与 PTY，不扩展远程 Hub 的文件系统或命令执行 API。

### 18.1 边界

- Hub 仍是 Agent、Session、Turn、审批和权限的唯一权威。
- 工作区页面可在本机 `localStorage` 中维护多个项目路径并显示项目列表；每个项目独立缓存 Worktree 与选中工作区。`desktop/src-tauri/src/workspace.rs` 负责 Git Worktree、状态、文件级 Diff、项目目录懒加载、文件预览、Merge 和冲突检测；所有 Git 命令使用参数数组，不经过 shell 拼接，文件访问路径必须 canonicalize 并限制在 Worktree 内。
- `desktop/src-tauri/src/terminal.rs` 使用 `portable-pty` 创建原生伪终端，通过命令级 Tauri Channel 批量发送输出和退出状态，并同步真实 resize；关闭面板或退出应用会结束子进程。
- React 新增“工作区”和“并行对比”页面。工作区可通过 Quick Start 预填 `workdir`；并行对比通过现有 Hub REST/NDJSON 同时创建多个独立会话。
- Worktree 创建目录限制在应用数据目录 `worktrees/<repo>/<branch-slug>` 下；分支名必须通过 `git check-ref-format`；目标有未提交改动时禁止合并；冲突不会自动覆盖或提交。
- Diff 上限为 2 MiB；本地路径、Diff 和终端内容不发送到 Hub。

### 18.2 验收重点

- 创建 Worktree 不污染主工作区，可将其路径作为 Agent `conn.native.workdir`。
- Diff 快照只读取状态和文件统计，完整/单文件 Patch 按需加载并缓存；支持全部 Diff 与单文件 Diff、行号、自动换行和 5000 行渲染上限；项目目录按目录懒加载并显示 Git 状态；合并冲突可显示并中止。
- 并行对比中每个 Agent 使用独立 Session，审批只在对应卡片出现并回传对应 Turn。
- 远程模式下本地工作区能力仍只作用于桌面机器，不绕过 Hub 权限。

详细设计见 `docs/superpowers/specs/2026-12-18-orca-inspired-desktop-workbench.md`。

## 附录 A 术语表

| 术语 | 定义 |
| ---- | ---- |
| **Hub** | 中心服务:注册表 + REST/MCP/WS 接入 + turn 路由(§2) |
| **Runner** | agent 宿主侧进程:出站连 hub、执行 turn、回传事件(§4) |
| **Adapter** | 一种 agent 类型的驱动实现(§6),如 claudecode / opencode / http |
| **Agent** | 注册记录:一个可被调用的远端 agent(§3.1) |
| **Turn** | 一次"提问 → 完整回答"的执行单元(§3.4) |
| **Session** | 多轮上下文载体,native session id 由 adapter 回填(§3.3) |
| **Claim / 认领** | runner 与 agent 记录绑定、使其 online 的动作(§7.3) |
| **反向通道** | runner→hub 的单条出站 WS,承载全部 turn 流量(§7.2) |
| **NDJSON** | newline-delimited JSON,对话流传输格式(§7.1.3) |
| **Streamable HTTP** | MCP 传输规范;B 侧 `claude mcp add --transport http`(§8) |

## 附录 B 关键时序图

**B.1 注册(A 挂 claude 到中心)**

```mermaid
sequenceDiagram
    participant CLI as agentctl CLI
    participant R as runner(本机)
    participant H as hub
    CLI->>R: check(type, cfg) via control.sock
    R-->>CLI: ok + detect 详情
    CLI->>H: POST /agents (Bearer user token)
    H-->>CLI: 201 status=offline
    CLI->>R: reconcile
    R->>H: hello{claims:[my-claude]} over WS
    H-->>R: welcome{assigned:[my-claude]}
```

**B.2 跨机对话(B 经 MCP 调 A 的 claude)**

```mermaid
sequenceDiagram
    participant B as claude code(B)
    participant H as hub
    participant R as runner(A)
    participant C as claude 子进程(A)
    B->>H: MCP chat{agent, prompt}
    H->>R: execute{turnId, prompt} over WS
    R->>C: claude -p --output-format stream-json
    C-->>R: stream-json 事件
    R-->>H: event xN + end
    H-->>B: tool result(result 文本 + sessionId)
```

**B.3 断线恢复**

```mermaid
sequenceDiagram
    participant R as runner(A)
    participant H as hub
    R->>H: dial + hello
    H-->>R: welcome
    Note over R,H: WS 断开(网络/进程)
    Note over H: 判 offline;B 侧请求得 503
    R->>H: 退避 1s..30s 重连 + hello(同 runnerId)
    H-->>R: welcome(复用 runner record)
```
