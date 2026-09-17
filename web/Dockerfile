
# 管理面板独立镜像(node 构建 → nginx 托管)。
#
# 构建上下文为 web/ 目录:
#   docker build -t agent-registry-web:v0.1.0 web     # 或 make docker-web
#   docker run -p 8080:80 -e HUB_UPSTREAM=http://<hub-host>:7788 agent-registry-web:v0.1.0
#   面板地址 http://<web-host>:8080/ui/
#
# 说明:Hub 二进制仍内嵌同一份面板(单镜像部署为默认方式);本镜像用于
# 前后端分离部署(如 K8s 中由网关把 /ui/* 路由到本工作负载)。

# ---- 构建阶段 ----
FROM node:22-alpine AS build

WORKDIR /web

# 依赖单独成层,package 未变更时复用缓存
COPY package.json package-lock.json ./
RUN npm ci

COPY . .
# 独立部署产物只落在镜像内 dist/(不写回仓库的 internal/hubui/static)
RUN npm run build -- --outDir dist

# ---- 运行阶段 ----
FROM nginx:1.27-alpine

ARG VERSION=0.1.0-dev
LABEL org.opencontainers.image.title="agent-registry-web" \
      org.opencontainers.image.version="${VERSION}"

# 静态产物与 vite base '/ui/' 对齐(nginx root=/usr/share/nginx/html)
COPY --from=build /web/dist /usr/share/nginx/html/ui

# 模板由官方镜像入口脚本在启动时 envsubst 注入(同名覆盖自带 default.conf)
COPY nginx.conf.template /etc/nginx/templates/default.conf.template

# /api 反代的默认后端;k8s 部署请指向 Hub Service
ENV HUB_UPSTREAM=http://agent-hub:7788

EXPOSE 80
