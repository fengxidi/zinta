# 用户管理与 Agent 分享 设计方案

> 状态:已实现(2026-09-17;D1=列表+删除+禁用、D2=可见+可调用已确认) · 日期:2026-09-17
> 关联:[technical-design.md](technical-design.md)(§3 数据模型/§9 安全模型)、[frontend-design.md](frontend-design.md)、[usage.md](usage.md)

## 1. 需求与现状

- **需求 A(用户管理)**:面板需提供完善的用户管理。现状:仅"创建用户"与"签发 runner key"两个表单,无**用户列表、删除、禁用**能力。
- **需求 B(Agent 分享)**:注册的 agent 除 `public`(全员)外,`private` 的要支持**分享给指定用户**——被分享者可发现并调用,其他人不可见。
- 现状:可见性二元 `public | private`;无中间档。

## 2. 需求 A:用户管理

### 2.1 新增 admin 端点(admin token)

| 端点 | 语义 |
| --- | --- |
| `GET /api/v1/admin/users?limit=&cursor=` | 用户列表:含 `name/createdAt/identities(github·oidc)/agentCount/keyCount`(分页复用 §7.1.1) |
| `PATCH /api/v1/admin/users/{id}` | `{"disabled":true|false}` 禁用/启用(**D1 待确认是否纳入**) |
| `DELETE /api/v1/admin/users/{id}?force=1` | 删除用户:默认若其名下有 agent → 409;`force=1` 级联删除(keys/agents/shares/sessions,FK 已全部 CASCADE) |

### 2.2 禁用语义(D1 选①时)

- `users` 新增列 `is_disabled TINYINT(1)`(**migration v4**);
- 鉴权中间件校验:disabled 用户的所有请求 → 401(`account disabled`),**agent 数据保留**;
- 被禁用用户名下的 agent 均转入 offline 不可调(除非 public 且由 runner 驱动——**仍可调**:禁用只封身份,不封算力,见"语义说明")。

> 语义说明:禁用 = 禁止该用户**登录/调用/管理**;不影响其已托管 agent 对外的服务。若要连带下线 agent,先 DELETE agents 再禁用(管理面板提供快捷操作)。

### 2.3 面板(用户页改造)

- 顶部保留"创建用户"表单;下方改为**用户列表**(名称、身份来源、agent 数、key 数、创建时间、状态);
- 行操作:签发 runner key(复用现有)、禁用/启用(D1①)、删除(force 二次确认,文案注明级联范围)。

### 2.4 凭证总览(admin,凭证页扩展)

- 普通用户:凭证页维持现状——管理自己的 key(列表/创建/删除);
- **admin 登录时额外展示"全部用户凭证"视图**:
  - `GET /api/v1/admin/api-keys?user=&limit=&cursor=` → key 元数据列表(所属用户、名称、scope、创建/最近使用时间),支持按用户名过滤;
  - `DELETE /api/v1/admin/api-keys/{id}` → 吊销任意 key(风控场景);
  - **不返回 token 的保证(结构级)**:服务端只存 `sha256` 哈希且 `TokenHash` 字段 `json:"-"` 永不序列化;明文仅在创建时返回一次。列表接口无任何字段可携带凭证原文,e2e 中断言响应体不含 token。

## 3. 需求 B:Agent 分享

### 3.1 可见性规则(系统内唯一定义,所有入口统一)

```
visible(agent, viewer) = public OR owner == viewer OR shared(agent, viewer)
```

### 3.2 数据(migration v4,与 D1 同批)

```sql
CREATE TABLE agent_shares (
  agent_id   VARCHAR(32) NOT NULL,
  user_id    VARCHAR(32) NOT NULL,
  created_at DATETIME(3) NOT NULL,
  PRIMARY KEY (agent_id, user_id),
  CONSTRAINT fk_shares_agent FOREIGN KEY (agent_id) REFERENCES agents(id) ON DELETE CASCADE,
  CONSTRAINT fk_shares_user  FOREIGN KEY (user_id)  REFERENCES users(id)  ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
```

### 3.3 端点(owner only)

| 端点 | 语义 |
| --- | --- |
| `GET /api/v1/agents/{id}/shares` | 列出已分享用户(含 `user.id/name` 与 `createdAt`) |
| `PUT /api/v1/agents/{id}/shares/{username}` | 按用户名添加分享(用户名不存在 → 404;重复添加幂等) |
| `DELETE /api/v1/agents/{id}/shares/{username}` | 移除分享(即时生效,无缓存) |

### 3.4 影响面(统一走 §3.1 的判定)

- `ListAgents` 过滤(discover/面板/MCP list_agents):`(visibility='public' OR owner=? OR 存在分享记录)`;
- 单点可见性校验(GetAgent / messages / sessions 创建 / **sessions 续轮**)——包括"分享被移除后,已建会话的续轮立即 403";
- check / 删除 / 分享管理:**仍仅 owner**(管理动作不外放);
- 审计:新增 `share_added` / `share_removed`。

### 3.5 面板(Agents 页)

- 行操作新增"分享"(owner 可见):弹窗 = 输入用户名添加 + 已分享列表(移除按钮);
- 可见性列:`private` 有分享时显示 `shared(2)` 样式的标注(仍属 private 语义,仅受众扩展)。

## 4. 兼容与测试

- 未分享的现有 agent 行为完全不变;CLI/MCP 无需改动(可见性由 REST 统一裁决);
- e2e:① 分享后 B 可见且可 ask/chat,未分享的 C 404;② 移除分享 → B 立即不可见、已有会话续轮 403;③ 删除用户 → shares/agents 级联清理;④(D1①)禁用用户 token 立即失效;⑤ 既有全部用例回归。

## 5. 关键决策(请确认)

| # | 决策 | 选项 | 推荐 |
| --- | --- | --- | --- |
| D1 | 用户管理范围 | ①列表+删除+**禁用/启用**;②列表+删除(不做禁用);③仅列表 | **①**(内网系统离职/风控常用) |
| D2 | 分享语义 | ①**可见+可调用**(与 public 同权限,仅受众不同);②仅可见不可调用(只能看到,调用仍 403) | **①** |

## 6. 里程碑

- **M1**:迁移 v4 + 用户列表/禁用/删除 + 分享全链路(API/可见性/审计/面板)+ e2e + 文档同步。
