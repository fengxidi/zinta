# Agent 注册中心 — Web 管理界面 设计方案

> 状态:已实现(v1,2026-09-16) · 关联:设计文档 §12.3、[technical-design.md](technical-design.md)、[usage.md](usage.md)
> 实现备注:技术选型由"零构建纯静态"调整为 **Vue3 + Vite**(用户确认);构建产物输出至 `internal/hubui/static/` 并由 Go embed(产物提交进仓库,`go build` 开箱即用)。

## 1. 目标与非目标

**目标**

- 浏览器可用的管理面板:Agent 状态、Runner 连接、运行指标、审计流水、用户与凭证管理。
- **零新增运行时依赖**:静态资源内嵌进 agentctl 二进制,hub 挂载 `/ui`;不引入 Node/npm 构建链。
- 复用现有 REST API(`/api/v1/*`),后端仅新增一个静态文件路由,不改任何现有接口。

**非目标(v1 明确不做)**

- 浏览器内对话试用(CLI `ask/chat` 与 MCP 已覆盖;列入 §8 备选)。
- Cookie 会话体系:GitHub/OIDC 登录复用 Bearer token 机制(见 [github-auth-design.md](github-auth-design.md) / [oidc-auth-design.md](oidc-auth-design.md)),不引入服务端 session。
- 前端框架与构建体系(React/Vite 等)。
- 移动端适配(桌面浏览器优先,基础响应式即可)。

## 2. 技术方案

| 项 | 决策 | 理由 |
| --- | --- | --- |
| 前端形态 | **Vue3 + Vite**(用户选定),无 UI 组件库;产物 ~95 KB(gzip ~36 KB) | 组件化开发;内网 npm 镜像可安装依赖 |
| 资源位置 | 源码 `web/`,构建产物输出到 `internal/hubui/static/` 后由 Go embed | `//go:embed` 仅支持包内路径;产物提交后 go build 无需 Node |
| 挂载 | `GET /ui` → 302 `/ui/`;`GET /ui/*` 静态文件(**免鉴权**) | 页面本身不含敏感数据,数据全部经带 token 的 API 获取 |
| 认证 | 三种方式并存:token 直录 / GitHub OAuth / OIDC(按 `GET /api/v1/auth/providers` 自适应渲染);凭证存 `localStorage`,所有请求带 `Authorization: Bearer` | 复用现有鉴权;同源部署无 CORS 问题 |
| 角色 | admin token 显示"用户管理"页签;普通 user token 自动隐藏;403 时 toast 提示 | `/api/v1/admin/*` 仅 admin token 可用 |
| 路由 | 前端 hash 路由(`#/agents` 等),无框架 | 单页 + 视图切换,足够 |
| 刷新 | 手动刷新按钮 + 概览页 10s 轮询 | v1 简单优先 |

## 3. 页面设计(信息架构)

布局:左侧导航 + 顶栏(Hub 地址、连接状态、退出)。

| # | 页面 | 内容 | 数据来源 | 权限 |
| --- | --- | --- | --- | --- |
| 1 | 登录 | token 直录,或 GitHub/OIDC 按钮(providers 自适应),验证后进入 | `GET /agents?limit=1`、`GET /auth/providers` | 公开 |
| 2 | 概览 | 指标卡片(runners online / agents online / turns 总/失败/进行中)+ agent 状态分布 | `/admin/metrics`(admin);降级:由 `/agents` 聚合 | 全 |
| 3 | Agents | 表格:名称、类型、状态、可见性、owner、lastCheck;过滤(status/type/owner);操作:健康检查、删除(失败时提示仅 owner 可操作) | `GET /agents`、`POST /agents/{id}/check`、`DELETE /agents/{id}` | 全(read) |
| 4 | Runners | 连接列表:runnerId、hostname、连接时长、turn 数/失败数、流量、认领 agents | `/admin/runners` | admin |
| 5 | 审计 | 分页流水:时间、用户、动作、目标、IP、meta | `/admin/audit` | admin |
| 6 | 用户 | 创建用户(弹窗展示一次性 token + 复制);按用户名签发 runner key | `POST /admin/users`、`POST /admin/runner-keys` | admin |
| 7 | 凭证 | 当前用户 API key:列表/创建(一次性 token)/删除 | `/api-keys` | 登录用户 |

状态色规范:online=绿、offline=灰、disabled/error=红;一次性 token 用高亮框 + 复制按钮 + "仅显示一次"提示。

## 4. API 映射(全部复用现有端点)

| 页面 | 端点 |
| --- | --- |
| 登录验证 | `GET /api/v1/agents?limit=1` |
| 登录方式探测 | `GET /api/v1/auth/providers`(免鉴权,返回启用的 provider 与显示名) |
| 外部登录 | `GET /api/v1/auth/{github,oidc}/login`、`.../callback`、`POST /api/v1/auth/exchange` |
| 概览 | `GET /api/v1/admin/metrics`(admin)/ `GET /api/v1/agents`(聚合降级) |
| Agents | `GET /api/v1/agents`、`POST /api/v1/agents/{id}/check`、`DELETE /api/v1/agents/{id}?force=1` |
| Runners | `GET /api/v1/admin/runners` |
| 审计 | `GET /api/v1/admin/audit?limit=&cursor=` |
| 用户 | `POST /api/v1/admin/users`、`POST /api/v1/admin/runner-keys` |
| 凭证 | `GET/POST /api/v1/api-keys`、`DELETE /api/v1/api-keys/{id}` |

## 5. 后端改动点(最小)

1. 新增包 `internal/hubui`:`//go:embed static` + `http.FileServer` + `/ui` 重定向。
2. `hubapi.Server.Handler()` 挂载 `/ui/` 与 `GET /ui`(免鉴权;安全头中间件自动生效)。
3. 不改任何现有 API / 数据模型。

## 6. 文件布局

```
web/                          # Vue3 源码(开发: make web-dev / 构建: make web-build)
├── package.json              # vue + vite + @vitejs/plugin-vue
├── vite.config.js            # outDir → ../internal/hubui/static;dev 代理 /api
└── src/
    ├── main.js  App.vue      # 布局 + hash 路由 + admin 探测 + toast
    ├── api.js                # fetch 封装(token/401/错误归一化)
    ├── utils.js              # 时间/字节/状态格式化
    ├── style.css             # 浅色管理风格(无 UI 库)
    └── views/                # Login/Overview/Agents/Runners/Audit/Users/Keys
internal/hubui/
├── hubui.go                  # //go:embed static + /ui 静态服务(StripPrefix)
└── static/                   # 构建产物(提交进仓库,go build 开箱即用)
```

## 7. 验收标准

1. `make ci` 全绿;`go test` 新增 `/ui` 静态服务断言(e2e:GET `/ui/` 200 + HTML;GET `/ui` 302)。
2. 浏览器实测(本机 hub + MySQL 冒烟环境):登录 → 概览(admin 显示完整指标)→ Agents 列表与过滤 → 健康检查操作 → 审计分页 → 创建用户(拿到一次性 token)。
3. 普通 user token:导航不显示 Runners/审计/用户;访问报错时 toast 提示而非白屏。
4. 二进制体积增量 < 100 KB;`/ui` 免鉴权仅返回静态文件,数据接口鉴权不受影响。

## 8. 里程碑

- **M1(已完成 2026-09-16)**:Vue3 工程 + hubui embed 静态路由 + 登录 + 概览 + Agents + Runners + 审计 + 用户 + 凭证 + e2e 断言(TestUIServed)。
- **后续扩展(已完成 2026-09-17)**:GitHub OAuth 与通用 OIDC(Keycloak)登录接入(见 [github-auth-design.md](github-auth-design.md) / [oidc-auth-design.md](oidc-auth-design.md))。
- **M2(已完成)**:概览轮询、对话页(流式渲染 `POST /agents/{id}/messages`)。
- **M3(已完成 2026-12-16)**:与后端 F1–F6 能力同步,见 §9。

## 9. 对话与 MCP 能力同步(2026-12-16)

后端 F1–F6(durable turns、幂等键、capabilities、agent 执行策略、会话只读分享、MCP OAuth/scopes、ACP adapter)完成后,Web 控制台补齐:

| 功能 | 前端位置 | 端点 |
| --- | --- | --- |
| 会话历史回放 | Chat 页切换会话时按 `seq` 回放 turns 与事件;运行中 turn 自动 attach;超过分页上限时用 `after` 续读 | `GET /api/v1/sessions/{id}/turns`、`GET /api/v1/turns/{id}/events` |
| 停止运行中的 turn | 输入区「停止」按钮;turnId 来自响应头 `X-Turn-Id` 或事件 `turnId` | `POST /api/v1/turns/{id}/cancel` |
| 幂等发送 | 每次发送生成 UUID 作为 `Idempotency-Key` | `POST .../messages` 请求头 |
| 会话分享 | Chat 顶栏「分享」弹窗:有效期(1h/24h/7d/30d)、生成/复制/撤销;会话列表显示 🔗 | `PUT/DELETE /api/v1/sessions/{id}/share` |
| 会话暂停/删除 | 会话列表 ⏸ = 暂停(记录保留、拒绝新消息,灰显 +「已暂停」徽章),× = 删除(二次确认);「显示已暂停 (n)」开关;暂停会话的输入框禁用 | `POST /api/v1/sessions/{id}/close`、`DELETE /api/v1/sessions/{id}` |
| 公开只读页 | `#/shared?token=ss_...` 独立渲染(无需登录),按 turn 回放只读转录;复用对话消息样式 | `GET /api/v1/shared/sessions/{token}` 及其 `/turns/{id}/events` |
| 执行策略 | Agents 页 owner 操作「策略」弹窗(每会话最大轮数、单轮最长秒数);配置列显示策略摘要 | `PATCH /api/v1/agents/{id}` 带 `{policy}` |
| MCP scopes | 凭证页创建 key 时勾选 `mcp:read` / `mcp:chat`;列表展示 scopes,空 = 完整权限 | `POST /api/v1/api-keys` 带 `{scopes}` |
| Hub 版本 | 概览页读取能力文档显示 `Hub {version} · protocol v{n}` | `GET /api/v1/meta`(免鉴权) |

新增 `web/src/markdown.js`(Chat 与 Shared 共用的 marked + highlight 配置)与 `web/src/views/Shared.vue`;`api.js` 新增 `streamMessage(..., { idempotencyKey, onStart })`、`replayTurnEvents`、`listSessionTurns`、`cancelTurn`、`shareSession`、`unshareSession`、`fetchMeta`、`fetchSharedSession`、`replaySharedTurnEvents`。构建产物仍提交进 `internal/hubui/static/`。
