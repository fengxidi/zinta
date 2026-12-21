# GitHub 登录接入 设计方案

> 状态:已实现(2026-09-16) · 已确认决策:D1 准入不限制(任意 GitHub 用户自动建号);D2 一次性 code 交换
> 关联:[technical-design.md](technical-design.md) §12.2(OAuth2/OIDC 待决项)、[usage.md](usage.md) §5(面板登录)

## 1. 目标与范围

- 登录面板(`/ui`)新增 **GitHub OAuth 登录**;**完整保留现有 token 登录**(用户 key / admin token 输入框不变,CLI/MCP 不受影响)。
- 登录成功即获得对应**系统用户身份**:可注册 agent、在面板自助创建 API key;admin 能力仍仅属 admin token(不参与 OAuth)。
- **准入策略(已确认):不限制**——任意 GitHub 用户首次登录自动建号;组织/团队白名单列入待决(§9)。
- 纯公网 GitHub(github.com);GitHub Enterprise Server 列入待决。

## 2. 端到端流程(一次性 code 换 token,不落 URL)

```
浏览器                    Hub                                  GitHub
  │ 点击「使用 GitHub 登录」│                                     │
  │ ─────────────────────►│ GET /api/v1/auth/github/login       │
  │                        │ 生成一次性 state(内存,10min)      │
  │ ◄─302─ authorize?client_id&redirect_uri&scope&state ─────────│
  │ ─────────── 用户授权 ──────────────────────────────────────►│
  │ ◄─302─ /api/v1/auth/github/callback?code&state ──────────────│
  │ ─────────────────────►│ ① 校验 state(一次性消费)          │
  │                        │ ② code→access_token(client_secret)│
  │                        │ ③ GET /user(+(配置 org 时)/user/orgs)
  │                        │ ④ 准入已确认为不限制(org 白名单列入待决)                 │
  │                        │ ⑤ 按 github_id 映射/创建本地用户    │
  │                        │ ⑥ 签发一次性登录 code(60s,内存)    │
  │ ◄─302─ /ui/#/oauth?code=<一次性> ──────────────────────────│
  │ 前端 POST /api/v1/auth/exchange {code}                     │
  │ ─────────────────────►│ 消费 code → 签发系统 token(agt_)   │
  │ ◄──────── {token, user} ──────────────────────────────────│
  │ 存 localStorage → 进入面板(token 登录同一机制)              │
```

**关键点**:正式 token 从不出现在 URL/浏览器历史;URL 里的是一次性、60 秒过期的交换 code。

## 3. 关键决策(已确认)

| # | 决策 | 结论 |
| --- | --- | --- |
| D1 | 登录准入 | **不限制**:任意 GitHub 用户可登录并自动建号(org 白名单列入待决) |
| D2 | 凭证下发 | **一次性 code 交换**:callback 后用 60s 一次性 code 换正式 token,正式 token 不进 URL |

## 4. 后端设计(全部在 hubapi 内新增,不改既有接口)

### 4.1 端点(未配置 GitHub 时整体不挂载,返回 404)

| 端点 | 语义 |
| --- | --- |
| `GET /api/v1/auth/github/login` | 生成 state → 302 GitHub authorize(scope:`read:user`) |
| `GET /api/v1/auth/github/callback` | 校验 state → 换 token → 取用户 → upsert(准入不限制) → 302 `/ui/#/oauth?code=`;任何失败 → 302 `/ui/#/login?error=<原因>` |
| `POST /api/v1/auth/exchange` | `{code}` → 一次性消费 → `{token, user}`(token 即现有 `agt_` 用户 key,写库) |

### 4.2 内存表(单实例进程内,TTL + 上限清理)

```go
oauthStates map[string]time.Time // state → 过期时间(10min,一次性)
loginCodes  map[string]pendingLogin // code → {userID, 60s, 一次性}
```

### 4.3 用户映射规则

1. 按 `github_id` 查:命中 → 直接使用(同步最新 login 名)。
2. 未命中:以 GitHub login(小写)作为 `users.name` 创建普通用户;
   若该名字已被**非本 github_id** 占用 → 登录失败提示"用户名冲突,请联系管理员"(防冒充)。
3. GitHub 用户 `is_admin=false`;admin 能力仍走 admin token。

### 4.4 GitHub API 调用(v1 仅公网,可注入 base 以便测试)

- 换 token:`POST https://github.com/login/oauth/access_token`(Accept: application/json)。
- 用户:`GET https://api.github.com/user`;组织:`GET https://api.github.com/user/orgs`。
- 超时 10s;失败详情写 Hub 日志,浏览器只收到简短 error 码。

### 4.5 配置项(hub 命令新增 flag;全空则不启用 GitHub 登录)

| Flag | 说明 |
| --- | --- |
| `--github-client-id` | OAuth App Client ID |
| `--github-client-secret` | OAuth App Client Secret(经 Secret 注入) |

两者任一为空则不启用 GitHub 登录(端点不挂载,登录页不显示按钮)。

### 4.6 数据迁移(migration v2)

```sql
ALTER TABLE users ADD COLUMN github_id BIGINT NULL,
                  ADD COLUMN github_login VARCHAR(64) NOT NULL DEFAULT '';
CREATE UNIQUE KEY uk_users_github (github_id);  -- NULL 不参与唯一约束
```

`Store` 接口新增:`UserByGitHubID`(mysql + memstore 双实现);`protocol.User` 增加 `githubId`/`githubLogin`(omitempty)。

> 实现演进(2026-09-17):接入 OIDC 时该模块重构为 provider 架构(state/nonce/PKCE 存储、loginCode、用户映射、exchange 均为通用层,见 [oidc-auth-design.md](oidc-auth-design.md) §4.1);GitHub 行为不变。

## 5. 前端设计

- 登录页:由 `GET /api/v1/auth/providers` 统一驱动按钮渲染(provider 启用才显示);失败时展示 `#/login?error=…` 对应中文提示。
  > 实现演进(2026-09-17):GitHub 阶段曾用“对 login 端点 404 探测”;OIDC 接入时改为 providers 端点一次探测(见 [oidc-auth-design.md](oidc-auth-design.md) §4.2)。
- `App.vue` 路由增加 `#/oauth?code=…` 处理:POST `/auth/exchange` → 存 token → 进入面板(与 token 登录后的探测流程一致)。
- 顶栏在 GitHub 登录后显示用户名(exchange 返回的 `user.name`);token 登录保持现状。

## 6. 安全要点

- state 一次性 + 10min TTL(防 CSRF/重放);code 一次性 + 60s TTL。
- client_secret 仅存后端(Secret 注入,日志掩码)。
- 登录成功/失败写 audit(`auth_fail` 扩展 meta.reason=oauth_denied 等)。
- scope 最小化:默认仅 `read:user`;启用 org 校验才加 `read:org`。
- 未启用时端点不存在(404),不暴露任何 OAuth 信息。

## 7. 部署配置(K8s)

- `deploy/k8s.yaml` 的 Secret `zinta-hub-secrets` 增加 `github-client-id` / `github-client-secret`(可选,占位值);
  Deployment env 注入 + args 传给 hub;`--github-org` 作为 arg(可留空)。
- **GitHub OAuth App 注册**(运维一次性):callback URL = `https://zinta-hub.corp.pony.ai/api/v1/auth/github/callback`。
- 网络前提:Hub 出网可达 `github.com`/`api.github.com`(内网走代理则需为 Hub 进程配置 HTTPS_PROXY)。
- APISIX 路由无需改动(`/api/*` 已覆盖);前端改动需重建面板镜像/产物(`make web-build` / docker-web)。

## 8. 测试计划

- 单测:state/code 一次性与过期、org 白名单判定、用户名冲突分支。
- e2e(mock GitHub httptest):login→callback→exchange→用换得的 token 调鉴权 API 全流程;白名单拒绝分支;未配置时 404;原有 token 登录回归全绿。
- 手工:真实 GitHub OAuth App 走通一次(需要 client id/secret)。

## 9. 待决(不在本次范围)

- 组织/团队白名单(`read:org` 校验);GitHub Enterprise Server(base 可配置化);邮箱字段落库;`/me` 端点(让 token 登录也能显示用户名)。
