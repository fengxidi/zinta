# syntax=docker/dockerfile:1
# agent-registry 容器镜像(多阶段构建)。
#
# 用途:部署 Hub(默认角色)或 Runner:
#   docker build -t agent-registry .
#   docker run -p 7788:7788 -v ~/agent-hub-admin-token:/var/lib/agentctl/admin-token:ro \
#     agent-registry hub --mysql-dsn 'user:pass@tcp(mysql:3306)/agentregistry?...'
#   docker run agent-registry runner --hub https://hub:7788
#
# 说明:Runner 容器需要能看到本机的 agent 二进制(如 claude)与工作目录,
# 通常直接在宿主运行 `agentctl runner` 更合适;本镜像主要面向 Hub 部署。

# ---- 构建阶段 ----
FROM golang:1.26-alpine AS build

ARG VERSION=0.1.0-dev
WORKDIR /src

# 依赖单独成层,代码变更时复用缓存
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath \
      -ldflags "-s -w -X agentregistry/internal/protocol.Version=${VERSION}" \
      -o /out/agentctl ./cmd/agentctl

# ---- 运行阶段 ----
FROM alpine:3.20

RUN apk add --no-cache ca-certificates tzdata \
 && adduser -D -u 1000 -h /var/lib/agentctl agentctl

COPY --from=build /out/agentctl /usr/local/bin/agentctl

USER agentctl
WORKDIR /var/lib/agentctl
EXPOSE 7788

ENTRYPOINT ["/usr/local/bin/agentctl"]
# 默认角色 hub;其他角色示例:docker run <image> runner --hub ... / <image> version
# admin token 建议以只读文件挂载为 /var/lib/agentctl/admin-token(Secret 或宿主机文件);
# 未挂载时 hub 会在该目录首次生成(容器重建后 token 随之变化)。
CMD ["hub"]
