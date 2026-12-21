# OIDC 认证接入 设计方案(以 Keycloak 为例)

> 状态:已实现(2026-09-17) · 已确认决策:D1 信任 TLS+claims 校验(不验签名);D2 已有 Keycloak 实例
> 关联:[github-auth-design.md](github-auth-design.md)(既有 OAuth 实现)、[technical-design.md](technical-design.md) §12.2(OAuth2/OIDC 待决项)
> 动机:内网集成统一身份(Keycloak);**不依赖公网出网**(内网 issuer 可达),与 GitHub 登录、token 登录三者并存。

## 1. 目标与范围

- 面板(`/ui`)新增**通用 OIDC 登录**(标准授权码流 + Discovery),Keycloak 为参考实现。
- 与既有能力**并存**:GitHub 登录(已实现)、token 登录(用户 key / admin token)完全保留;三者按配置独立启用。
- 登录成功映射为系统用户(联网自动建号,与 GitHub 相同的准入策略:不限制;白名单留待决)。
- CLI/MCP 不受影响(GitHub/OIDC 登录后仍走"面板自助创建 API key")。

## 2. 端到端流程(标准 OIDC authorization code + PKCE + nonce)

```
浏览器                     Hub                                   Keycloak(内网)
  │ 点击「SSO 登录」        │                                        │
  │ ─────────────────────►│ GET /api/v1/auth/oidc/login            │
  │                        │ ① Discovery(懒加载缓存):              │
  │                        │    GET {issuer}/.well-known/openid-configuration
  │                        │ ② 生成 state + nonce + PKCE(verifier/challenge)
  │ ◄─302─ authorization_endpoint?response_type=code&client_id&scope=openid profile email
  │        &redirect_uri&state&nonce&code_challenge(S256) ─────────►│
  │ ◄──────── 登录/授权 ────────────────────────────────────────────│
  │ ◄─302─ /api/v1/auth/oidc/callback?code&state ───────────────────│
  │ ─────────────────────►│ ③ 校验 state(一次性);POST token_endpoint
  │                        │    (grant_type=authorization_code + client_secret + code_verifier)
  │                        │ ④ 解析 id_token(JWT payload)并校验:
  │                        │    iss / aud 含 client_id / exp / nonce
  │                        │ ⑤ 按 (issuer, sub) 映射/创建本地用户
  │                        │ ⑥ 签发一次性登录 code(60s)            │
  │ ◄─302─ /ui/#/oauth?code=<一次性> ──────────────────────────────│
  │ POST /api/v1/auth/exchange {code}(复用既有端点)                │
  │ ─────────────────────►│ 消费 code → 签发系统 token(agt_)      │
  │ ◄──────── {token, user} ──────────────────────────────────────│
  │ 存 localStorage → 进入面板(与 GitHub/token 登录同一机制)        │
```

- 失败一律 302 `/ui/#/login?error=<code>`(`discovery_failed` / `exchange_failed` / `id_token_invalid` / `name_conflict` / `invalid_state`)。
- **一次性 code 交换与 loginCode 机制直接复用 GitHub 方案的既有实现**,正式 token 不进 URL。

## 3. 关键决策(已确认)

| # | 决策 | 结论 |
| --- | --- | --- |
| D1 | id_token 校验强度 | **信任 TLS + claims 校验**:不验签名(id_token 直连 token endpoint,OIDC Core §3.1.3.7 允许),校验 iss/aud/exp/nonce;零新依赖 |
| D2 | Keycloak 现状 | **已有实例**,待填入 issuer/client 凭据联调 |

## 4. 后端设计

### 4.1 Provider 抽象(小幅重构,不改 GitHub 行为)

将现有 `githubAuth` 抽为 provider 形态:共通层(state/nonce/codeVerifier 一次性存储、loginCode、用户 upsert、exchange handler)共享;provider 各自实现:

```go
type oauthProvider interface {
    Name() string // "github" | "oidc";用于 audit meta 与错误日志
    AuthorizeURL(ctx context.Context, state, nonce, codeChallenge, redirectURI string) (string, error)
    FetchIdentity(ctx context.Context, code, codeVerifier, nonce, redirectURI string) (oauthIdentity, error)
}
type oauthIdentity struct {
    Issuer  string // OIDC issuer(GitHub 为空)
    Subject string // GitHub id / OIDC sub
    Login   string // 建号用名:GitHub login / OIDC preferred_username(小写化)
    Display string // 展示名
}
```

### 4.2 端点

| 端点 | 语义 |
| --- | --- |
| `GET /api/v1/auth/oidc/login` | Discovery(懒加载缓存)→ 302 authorize(PKCE S256 + nonce,scope `openid profile email`) |
| `GET /api/v1/auth/oidc/callback` | 校验 state → 换 token(带 code_verifier)→ 校验 id_token claims → upsert → 302 `/ui/#/oauth?code=` |
| `GET /api/v1/auth/providers`(新增,轻量) | 返回 `{github:{enabled},oidc:{enabled,name}}`,**登录页一次探测决定显示哪些按钮**(替代现有对 login 端点的 404 探测) |
| `POST /api/v1/auth/exchange` | 复用(不变) |

### 4.3 配置(hub 命令新增 flag;oidc-issuer 为空则不启用)

| Flag | 说明 |
| --- | --- |
| `--oidc-issuer` | 例:`https://sso.corp.pony.ai/realms/pony`(discovery URL = issuer + `/.well-known/openid-configuration`) |
| `--oidc-client-id` / `--oidc-client-secret` | Keycloak confidential client 凭据 |
| `--oidc-name` | 登录按钮显示名,默认 `SSO`(例:`Keycloak`) |

### 4.4 id_token 校验(推荐方案 D1①)

- 采用 token endpoint 响应内的 `id_token`(直连信任);Base64URL 解 JWT payload 后校验:
  - `iss` == 配置 issuer;`aud` 包含 client_id(string 或数组两种形态);
  - `exp` 未过期(容差 30s);`nonce` 与本次 state 记录一致;
  - `preferred_username` 缺失时依次回退 `email` 前缀 → `sub`。
- 全部通过后进入用户映射;任一失败 → `id_token_invalid`(Hub 日志记录具体原因)。

### 4.5 用户映射(migration v3)

```sql
ALTER TABLE users ADD COLUMN oidc_issuer  VARCHAR(191) NULL,
                  ADD COLUMN oidc_subject VARCHAR(191) NULL,
                  ADD COLUMN oidc_username VARCHAR(64) NOT NULL DEFAULT '';
CREATE UNIQUE INDEX uk_users_oidc ON users (oidc_issuer, oidc_subject);
```

- 规则与 GitHub 一致:按 `(issuer, sub)` 命中即复用;否则以小写 `preferred_username` 建号;**名字被他方占用则拒绝**(防冒充,提示 `name_conflict`)。
- `Store` 新增 `UserByOIDC(ctx, issuer, subject)`(mysql + memstore 双实现);`protocol.User` 增加 `oidcIssuer/oidcSubject`。

## 5. 前端设计

- 登录页:**按 `/api/v1/auth/providers` 自适应渲染**——「使用 GitHub 登录」/「使用 {oidc-name} 登录」(如 "使用 Keycloak 登录")/ token 输入框;错误码新增 `discovery_failed`、`id_token_invalid` 中文映射。
- App.vue:`#/oauth?code=` 回调处理不变(复用);顶栏用户名同样生效。

## 6. Keycloak 侧配置(运维一次性,写入部署文档)

1. Realm 内创建 Client:`Client type = OpenID Connect`、`Client authentication = ON`(confidential)。
2. `Valid redirect URIs` = `http(s)://zinta-hub.corp.pony.ai/api/v1/auth/oidc/callback`(scheme 与实际访问一致)。
3. `Web origins` 可留空(纯服务端流,无浏览器直连 Keycloak API)。
4. 从 Credentials 页取 **Client Secret**;issuer 即 `https://{keycloak}/realms/{realm}`。
5. (可选)限制用户范围:realm 内只保留允许登录的用户/启用 realm 注册审批——即"白名单在 Keycloak 侧实现",Hub 无需改动。

## 7. 部署(K8s)

- `deploy/k8s.yaml` 的 Secret `zinta-hub-secrets` 增加 `oidc-issuer` / `oidc-client-id` / `oidc-client-secret` / `oidc-name`(可选,留空关闭);Deployment env + args(`$(OIDC_ISSUER)` 等)注入,模式与现有 github/mysql 配置一致。
- 网络前提:**Keycloak 从 Hub Pod 可达**(内网即可,无公网出网要求);浏览器需能访问 Keycloak 授权页。
- APISIX 路由无需改动(`/api/*` 已覆盖)。

## 8. 测试计划

- e2e(mock OIDC provider,httptest):discovery → login → callback → exchange → token 可用全流程;用户复用(两次登录同 sub);**claims 校验分支**(iss 错 / aud 错 / nonce 错 / exp 过期);重名冲突;未配置时 404;GitHub 与 token 登录回归全绿。
- 单测:JWT payload 解析、discovery 缓存(失败不缓存)。
- 手工:真实 Keycloak 联调(D2①时)。

## 9. 待决(不在本次范围)

- JWKS 完整验签(当前采用 D1①信任直连);refreshtoken/silent renew;OIDC 白名单(group/role claim 校验,当前建议在 Keycloak 侧限定用户);多 OIDC provider;GitHub Enterprise Server。
