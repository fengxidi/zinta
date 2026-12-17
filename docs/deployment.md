# Agent 注册中心 — 部署文档

> 适用版本:`agentctl 0.1.0-dev`。架构与设计依据见 [technical-design.md](technical-design.md),原始需求见 [design.md](design.md)。

## 1. 部署模型

单二进制 `agentctl` 承载三种角色,可分别部署在不同机器:

| 角色 | 命令 | 运行位置 | 外部依赖 |
| ---- | ---- | ---- | ---- |
| **Hub**(注册中心) | `agentctl hub` | 一台所有用户可访问的服务器 | SQLite(默认)或 MySQL 8.x(可选) |
| **Runner**(Agent 宿主) | `agentctl runner` | 运行 Agent 的机器(可多台) | 无(纯出站连接) |
| **CLI**(客户端) | `agentctl <子命令>` | 任意用户机器 | 无 |

- Runner 只需**出站**连接 Hub(WebSocket),无需公网 IP、无需开放入站端口。
- Hub 是唯一需要持久化的组件:业务数据默认存本地 SQLite,也可切换 MySQL;本机还保留 admin token。

## 2. 环境要求

- Linux(amd64 / arm64);Windows 暂不支持(设计非目标)。
- 默认无需安装外部数据库;SQLite 已内嵌到二进制。
- 可选 MySQL 8.x(InnoDB,utf8mb4),适合已有数据库、备份体系或更高写入并发。
- 构建需要 Go 1.26+;运行不依赖 Go。

## 3. 构建

```bash
cd agent-registry
make build                    # 等价 go build -trimpath -ldflags "...版本注入",输出 bin/agentctl
./bin/agentctl version        # agentctl <版本>(make build 会自动打印)
```

或直接使用 go:

```bash
go build -o bin/agentctl ./cmd/agentctl
```

常用 Make 目标(完整列表见 `make help`):`make test`(全部测试)、`make ci`(格式检查+vet+测试)、`make race`(竞态检测)、`make docker`/`make docker-web`(构建镜像)、`make push`(构建并推送两张镜像到内网仓库)。

可选:为服务角色创建符号链接,便于 systemd 描述:

```bash
ln -sf /opt/agentctl/bin/agentctl /usr/local/bin/agenthub
ln -sf /opt/agentctl/bin/agentctl /usr/local/bin/agentrunner
```

## 4. 部署 Hub

### 4.1 数据库选择

**SQLite(默认,适合快速部署和单机使用)**

无需准备数据库。Hub 默认在 `<data-dir>/agentregistry.db` 创建 SQLite 文件,首次启动自动建表。数据库启用 WAL、5 秒 busy timeout 和 immediate transaction;数据目录默认权限为 0700。

- 只支持当前设计的单 Hub 部署,不要把数据库文件放到 NFS 等不可靠共享文件系统。
- 建议将数据库与 `admin-token` 一起纳入宿主机备份;在线备份可用 `sqlite3 <db> ".backup backup.db"`,或停 Hub 后复制整个 `--data-dir`。

**MySQL 8.x(可选,适合已有数据库或更高并发)**

```sql
CREATE DATABASE agentregistry DEFAULT CHARACTER SET utf8mb4;

-- 建议使用专用账号
CREATE USER 'agentctl'@'%' IDENTIFIED BY '<强密码>';
GRANT ALL PRIVILEGES ON agentregistry.* TO 'agentctl'@'%';
FLUSH PRIVILEGES;
```

表结构由 Hub **首次启动自动迁移**;首次迁移需要 DDL 权限,后续运行仅需 DML。

### 4.2 启动

默认 SQLite:

```bash
agentctl hub \
  --addr :7788 \
  --data-dir ~/.agent-registry
```

需要时可用 `--sqlite-path /path/to/agentregistry.db` 覆盖默认数据库路径。

改用 MySQL:

```bash
agentctl hub \
  --addr :7788 \
  --data-dir ~/.agent-registry \
  --mysql-dsn 'agentctl:<密码>@tcp(127.0.0.1:3306)/agentregistry?parseTime=true&loc=UTC&charset=utf8mb4'
```

| 参数 | 默认 | 说明 |
| ---- | ---- | ---- |
| `--addr` | `:7788` | 监听地址 |
| `--sqlite-path` | `<data-dir>/agentregistry.db` | SQLite 数据库路径;仅在未设置 `--mysql-dsn` 时使用 |
| `--mysql-dsn` | 空 | 设置后切换到 MySQL;与 `--sqlite-path` 互斥 |
| `--data-dir` | `~/.agent-registry` | 本机目录:SQLite 默认位置、admin token 等 |
| `--tls-cert` / `--tls-key` | 空 | 成对提供即启用 HTTPS/WSS(生产强烈建议) |
| `--rate-limit` | `60` | 每用户每分钟 turn 数上限 |
| `--max-agents-per-user` | `50` | 每用户注册 agent 配额 |
| `--turn-queue` | `8` | 每 agent 并发/排队 turn 上限 |
| `--debug`(全局) | false | Debug 日志 + `/healthz?verbose` 详情 |

**MySQL DSN 注意事项**

- `parseTime=true&loc=UTC&charset=utf8mb4` 必须保留(时间按 UTC 存取)。
- DSN 按**最后一个 `@`** 切分:直接写 `user:password@tcp(...)`,密码中的 `@` 无需转义;若密码以 `@` 结尾,分隔符前会自然出现相邻的 `@@`(而非要多写一个 `@`)。

首次启动会在 `--data-dir` 生成 `admin-token`(权限 0600),用于管理命令,请妥善保管(即可视为 Hub 的 root 凭证)。

Hub 内置 Web 管理面板(静态资源已嵌入二进制):浏览器访问 `http://<hub-host>:7788/ui/`。前端资源免鉴权加载,数据接口仍需 token,详见 [usage.md §5](usage.md)。

### 4.3 初始化用户与凭证

在 Hub 主机执行(管理命令需读取 `--data-dir/admin-token`,并经 HTTP 调用 Hub):

```bash
export HUB=http://hub.example.com:7788

# 创建用户,输出一次性 token(agt_...),交给该用户
agentctl --hub $HUB hub admin create-user alice --data-dir ~/.agent-registry

# 为该用户签发 runner key,交到 alice 的 agent 宿主机器
agentctl --hub $HUB hub admin runner-key alice --data-dir ~/.agent-registry
```

> 明文 token 仅展示一次,请立即交付用户;丢失只能重新签发。

### 4.4 systemd 示例

```ini
# /etc/systemd/system/agent-hub.service
[Unit]
Description=agent-registry hub
After=network-online.target

[Service]
User=agentctl
ExecStart=/opt/agentctl/bin/agentctl hub \
  --addr :7788 \
  --data-dir /var/lib/agentctl
# 使用 MySQL 时，在上面的 ExecStart 末尾追加 --mysql-dsn '...'
Restart=on-failure
RestartSec=3

[Install]
WantedBy=multi-user.target
```

### 4.5 TLS 两种方式

**方式一:Hub 直连 TLS**(`--tls-cert` / `--tls-key`),有效证书下所有响应附带 HSTS 头。

**方式二:反向代理终止 TLS**(推荐,证书统一管理)。nginx 示例,注意 WebSocket 升级头与长连接超时:

```nginx
server {
    listen 443 ssl;
    server_name hub.example.com;

    location / {
        proxy_pass http://127.0.0.1:7788;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;     # /ws/runner 依赖
        proxy_set_header Connection "upgrade";
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_read_timeout 300s;                    # WS 长连接
        proxy_buffering off;                        # NDJSON 流式对话
    }
}
```

### 4.6 容器部署(Docker)

项目自带多阶段 `Dockerfile` 与 `Makefile`:

```bash
make docker                                   # 构建 Hub 镜像(默认 tag agent-hub:<版本>,见 Makefile REGISTRY)
make docker-push                              # 构建并推送到镜像仓库(发布时使用)

# 持久化 SQLite 数据库和 admin token
mkdir -p ~/agent-hub-data

docker run -d --name agent-hub -p 7788:7788 \
  -v ~/agent-hub-data:/var/lib/agentctl \
  agent-hub:0.1.0 hub --addr :7788 --data-dir /var/lib/agentctl
```

- 镜像以非 root 用户(uid 1000)运行,默认角色为 `hub`(ENTRYPOINT `agentctl` + CMD `hub`);其他角色:`docker run ... <image> runner --hub ...`、`<image> version`。
- 默认 SQLite 数据库、WAL 文件与 `admin-token` 都位于 `/var/lib/agentctl`,因此示例挂载了该目录;请把宿主目录权限限制为服务账号所有。
- 如需 MySQL,在上面的 Hub 参数末尾添加 `--mysql-dsn '...'`,并确保容器能访问数据库。
- 创建用户请在容器内执行:
  `docker exec agent-hub agentctl hub admin create-user alice --hub http://127.0.0.1:7788 --data-dir /var/lib/agentctl`
- 反代/负载均衡仍按 §4.5 处理。
- Runner 通常不建议容器化(需访问宿主上的 claude 等二进制与工作目录),直接宿主运行 `agentctl runner`。

**管理面板独立镜像(可选,前后端分离部署)**

[web/Dockerfile](../web/Dockerfile) 将面板打成独立 nginx 镜像(node 构建 + nginx 托管):

```bash
make docker-web                               # 构建面板镜像(默认 tag agent-web:<版本>)
make docker-web-push                          # 构建并推送到镜像仓库(发布时使用)

docker run -d --name agent-web -p 8080:80 \
  -e HUB_UPSTREAM=http://<hub-host>:7788 agent-web:<版本>
# 面板地址 http://<web-host>:8080/ui/
```

- 容器内 nginx 托管 `/ui/` 静态资源(assets 长缓存),并把 `/api/` 同源反代到 `HUB_UPSTREAM`;容器里的 `127.0.0.1` 指向容器自身,请填 Hub 的实际可达地址(同一 `docker network` 用服务名;宿主机用宿主 IP,Linux 可加 `--add-host host.docker.internal:host-gateway` 后用 `host.docker.internal`)。
- Hub 二进制默认内嵌同一份面板;本镜像仅用于拆分部署(如 K8s 中 `/ui/*` 由网关路由到面板工作负载)。
- 面板静态资源免鉴权(页面本身不含数据);登录与数据接口仍走 `/api` + token。

### 4.7 Kubernetes(附部署清单)

仓库内提供两份 K8s 清单——Hub:[deploy/k8s.yaml](../deploy/k8s.yaml);面板:[deploy/k8s-web.yaml](../deploy/k8s-web.yaml)(均已通过 server-side dry-run 校验),并已适配内网 k8s-test 集群:
独立 namespace `hub-test`、APISIX 入口(集群已禁用 NGINX Ingress)、复用已有 MySQL(不在清单内、无持久卷),两个工作负载:`agent-hub`(Hub)与 `agent-web`(面板 nginx 独立镜像,构建见 §4.6)。

```bash
# 1) 创建 namespace,并替换清单内 admin token 占位值(生成后存入密码管理器):
kubectl create namespace hub-test
openssl rand -hex 20    # 生成随机值 → 替换 deploy/k8s.yaml 中 admin-token 的占位值(保留 agt_ 前缀)
# 2) 在目标 MySQL 建库(hub 自动建表但不建库;库名须与 DSN 一致,按实例调整命令):
kubectl exec -n hub-test deploy/mysql -- sh -c 'mysql -uroot -p"$MYSQL_ROOT_PASSWORD" \
  -e "CREATE DATABASE IF NOT EXISTS \`hub-test\` DEFAULT CHARACTER SET utf8mb4;"'
# 3) 构建并推送镜像(Hub + 面板两张;VERSION 指定 tag,默认仓库前缀见 Makefile REGISTRY):
make push VERSION=v0.1.0
# 4) (可选)启用外部登录,凭据填入清单 Secret agent-hub-secrets(留空则关闭对应方式):
#    a) GitHub:注册 OAuth App 后填 github-client-id/github-client-secret;
#       callback = https://agent-hub.corp.pony.ai/api/v1/auth/github/callback(需 Hub 出网访问 github.com)
#    b) OIDC/SSO(Keycloak 等):填 oidc-issuer(https://<keycloak>/realms/<realm>)、oidc-client-id/secret、
#       oidc-name(按钮名,如 Keycloak);Keycloak 侧 Client authentication=ON,
#       Valid redirect URIs = http(s)://agent-hub.corp.pony.ai/api/v1/auth/oidc/callback(scheme 与实际访问一致)。
#       内网 issuer 不受出网限制;可用 realm 用户列表实现白名单(Hub 侧不做)。
# 5) 改完 mysql-dsn 密码与域名后(namespace 已存在;面板清单可单独 apply/滚动更新):
kubectl apply -f deploy/k8s.yaml -f deploy/k8s-web.yaml
```

要点:

- 路由拆分(两份 ApisixRoute):网关把 `/` 与 `/ui*` 转发到 `agent-web`(k8s-web.yaml),`/api/*`、`/ws/*`、`/mcp`、`/healthz` 直连 `agent-hub`(k8s.yaml);runner 的 WS 不经过面板层,面板重启不影响已建立连接;
- `agent-hub` 的 `replicas: 1` + `strategy: Recreate` 是硬约束(WS 连接表/会话锁/限流器均为进程内存态),不要扩容;`agent-web` 无状态,可自由扩容;
- **admin token 在 `deploy/k8s.yaml` 内以 Secret `agent-hub-admin-token` 定义**(应用前替换占位值),以只读文件挂载到 `/var/lib/agentctl/admin-token`;轮换时更新 Secret 并重启 Deployment;清单不含 PVC(无持久卷);
- **OIDC/SSO 登录(可选)**:**推荐的内网方案**——配置 `oidc-issuer/client-id/secret` 后出现「使用 {oidc-name} 登录」,任意 OIDC 用户首次登录自动建号;用户范围建议在 Keycloak 侧限定;详见 [oidc-auth-design.md](oidc-auth-design.md);
- GitHub 登录(可选):配置 client id/secret 后出现「使用 GitHub 登录」(需 Hub 出网可达 github.com);未配置时不显示;详见 [github-auth-design.md](github-auth-design.md);
- 对外入口经 APISIX(`agent-hub.corp.pony.ai`,WebSocket 与长响应超时已配置);
- MySQL 地址/库名/密码在 Secret `agent-hub-secrets` 的 `mysql-dsn`(密码含 `@` 无需转义);建议建专用账号并仅授权目标库;
- 集群内组件访问地址:`http://agent-hub.hub-test.svc:7788`;runner 仍建议部署在 agent 宿主机(集群外)并以 https 域名连接。

## 5. 部署 Runner(Agent 宿主)

在运行 Agent 的机器上:

```bash
# 1. 保存 runner key(0600)
mkdir -p ~/.agent-runner
printf '%s' 'agt_xxx' > ~/.agent-runner/key
chmod 600 ~/.agent-runner/key

# 2. 启动
agentctl runner --hub https://hub.example.com:7788
```

| 参数 | 默认 | 说明 |
| ---- | ---- | ---- |
| `--hub` | (必填) | Hub URL;https 自动升级为 wss |
| `--key-file` | `~/.agent-runner/key` | runner key 文件;也可用环境变量 `AGENTCTL_RUNNER_KEY` |
| `--name` | hostname | 展示名 |
| `--sock` | `~/.agent-runner/control.sock` | 本地控制通道(供 `agentctl register` 预检) |
| `--claim-filter` | 空(全量) | 正则过滤本机认领的 agent 名(多宿主用户用) |

**行为要点**

- 启动后自动认领该用户在 Hub 上登记的全部 `ws-connector` agent;断线自动重连(1s→30s 指数退避,带抖动),心跳 25s。
- 收到 `replaced` 帧(agent 被另一台 runner 顶替)时 runner 会**主动退出**以防脑裂——如遇此提示,请检查是否重复启动了 runner。
- 本机驱动能力取决于 `agentctl` 内置适配器:mock / claudecode / codex / opencode / pi / http;缺少对应二进制时认领成功但执行会报错。

```ini
# /etc/systemd/system/agent-runner.service
[Unit]
Description=agent-registry runner
After=network-online.target

[Service]
User=alice
ExecStart=/opt/agentctl/bin/agentctl runner --hub https://hub.example.com:7788
Restart=on-failure
RestartSec=3

[Install]
WantedBy=multi-user.target
```

## 6. 生产加固清单

- [ ] Hub 启用 TLS(直连或反代)并确保 runner 使用 `https://` 地址。
- [ ] 定期备份数据库:SQLite 使用 `sqlite3 <db> ".backup backup.db"`(或停服复制 `--data-dir`);MySQL 使用 `mysqldump --single-transaction agentregistry > backup.sql`(或云 RDS 快照)。
- [ ] 使用 MySQL 时采用专用低权限账号;SQLite 数据库目录不得被其他用户读取。
- [ ] 防火墙:仅放行 Hub 端口;Runner 机器无需任何入站端口。
- [ ] 阅读信任模型(技术设计 §9.4):`public` agent 等同于"公开算力",建议默认 `private`,谨慎公开。
- [ ] 配置限流与配额:`--rate-limit`、`--max-agents-per-user`。
- [ ] 定期巡检审计:`GET /api/v1/admin/audit`(admin token 鉴权)。
- [ ] 保护 `--data-dir/admin-token`(等效 root 凭证);保护 runner key 文件(0600)。
- [ ] `--debug` 仅用于排障,生产关闭。

## 7. 升级与回滚

1. **备份**:SQLite 使用 `sqlite3 <db> ".backup backup-$(date +%F).db"`,或停 Hub 后复制 `--data-dir`;MySQL 使用 `mysqldump --single-transaction agentregistry > backup-$(date +%F).sql`。
2. **升级 Hub**:停进程 → 替换二进制 → 启动(自动执行向前迁移)→ `curl /healthz` 核对版本。
3. **升级 Runner**:逐台停 → 替换二进制 → 启动(自动重连);Runner 与 Hub 的 WS 协议版本(`protocolVersion`)不匹配时 Hub 会拒绝并在日志给出升级提示。
4. **回滚**:停新 Hub → 恢复备份 → 换回旧二进制。DB 迁移不支持降级,必须依赖备份回滚。

## 8. 可观测性

| 端点 / 手段 | 说明 |
| ---- | ---- |
| `GET /healthz` | 免鉴权存活检查 `{"ok":true}` |
| `GET /healthz?verbose=1` | 仅 `--debug` 模式:版本、uptime、在线数 |
| `GET /api/v1/admin/metrics` | Hub 聚合指标(admin token) |
| `GET /api/v1/admin/runners` | 每个 runner 的连接时长、turn 计数、流量(admin token) |
| `GET /api/v1/admin/audit` | 审计流水:register/chat/turn_error/auth_fail/key 操作(admin token) |
| stdout 日志 | slog 结构化:`runner online/offline`、`turn` 终态、`WARN` 自愈事件 |

`WARN` 级关注项:runner 反复重连、被顶替、限流触发;`ERROR` 级:数据库错误、TLS 失败。

## 9. 故障排查

| 现象 | 原因与处理 |
| ---- | ---- |
| Runner 日志 `websocket: bad handshake` | Hub 地址/端口错误,或鉴权失败(检查 runner key),或反代未透传 Upgrade 头 |
| Runner 反复 `disconnected, reconnecting` | Hub 未启动/网络不通;确认 `curl <hub>/healthz` |
| Runner 启动即退出并提示 `replaced` | 同一 agent 被其他 runner 顶替;检查是否重复启动,或对方 `--claim-filter` 与你的重叠 |
| `agent offline` | 对应 runner 未运行或已断线;在宿主机器查看 runner 进程 |
| Hub 启动报 `store: open mysql` / `ping` | DSN 错误、MySQL 未启动、账号权限不足;核对 DSN 拼写(按最后一个 `@` 切分)与账号授权 |
| Hub 启动报 `store: open sqlite` / `readonly database` / `database is locked` | 检查 `--sqlite-path` 所在目录权限、磁盘空间及是否有多个 Hub 写同一文件;SQLite 只运行单个 Hub 实例 |
| `429 too_many_requests` | 触发每用户 turn 限流;等待或调大 `--rate-limit` |
| `claude` 回复一直挂起/失败 | headless 下工具调用触发权限询问;由宿主在 `--config args=--dangerously-skip-permissions` 自行取舍(安全自负) |
| 注册时报 `runner not running; local detect skipped` | 宿主机器 runner 未启动;记录会保持 offline,runner 启动后自动认领 |

## 10. 目录速查

```
Hub 机器:   <data-dir>/admin-token        管理凭证(0600)
            <data-dir>/agentregistry.db   SQLite 数据库(默认)
            <data-dir>/agentregistry.db-* SQLite WAL/SHM 文件
            <data-dir>/hub.log(如接日志收集)
Runner 机器:~/.agent-runner/key           runner key(0600)
            ~/.agent-runner/runner.json   持久 runnerId
            ~/.agent-runner/control.sock  本地控制通道(0600)
用户机器:   ~/.agentctl/config.json       登录凭证(0600)
```
