# Agent Registry Desktop (Linux MVP)

独立桌面客户端，使用 **Tauri 2 + React + TypeScript + 单个 Go Sidecar**。本地模式和远程模式都通过同一个 Hub REST/NDJSON 接口操作 Agent，不依赖现有 Vue 管理界面。

## 功能

- **本地模式**：选择后自动启动一个 Go Sidecar，其中包含 Hub、SQLite、MCP 和本地 Runner；无需用户手工执行 `agentctl hub/runner`。
- **远程模式**：使用 API Token 连接远程 Hub，并可在创建本地 Agent 时自动启动远程 Runner Sidecar。
- **快捷启动 Agent**：支持 Claude Code、Codex、OpenCode、Pi、ACP；自动执行本机检测、注册 Agent、Runner reconcile，并进入对话。
- **Runner Key**：远程模式下可自动签发并复用 Runner Key，也可手工填写。
- **对话**：流式 NDJSON 输出、多轮 Session、历史回放和 Turn 取消；同一 Turn 的多个工具操作合并为折叠组，展开后可查看参数和输出；思考过程在对话结束后自动折叠。
- **真实工具审批**：启动 Agent 时可选择请求批准、AI 协助批准或完全访问；Agent 等待审批时，会在对应对话的消息内显示审批卡片，允许后原生 Agent 才继续执行。
- **API Keys**：查看、创建和删除 user/runner scope 的 Key。
- **日间 / 夜间主题**：顶栏与设置页均可切换完整配色，选择会自动保存在本机。
- **安全**：本地 Hub 只监听 `127.0.0.1`；Token、Runner Key 和 profile 文件使用 `0600` 权限。Hub 请求通过 Tauri HTTP 插件从 Rust 后端发出，避免 WebView CORS 限制并保持 NDJSON 流式读取。

## 目录

```text
desktop/
├── src/                  React UI、API 客户端和 Zustand 状态
├── src-tauri/            Tauri 窗口、Sidecar 监督、profile/控制命令
├── scripts/              构建 Go Sidecar 到 Tauri binaries
└── package.json
```

设计文档：[`../docs/superpowers/specs/2026-12-17-desktop-app-design.md`](../docs/superpowers/specs/2026-12-17-desktop-app-design.md)

## 环境要求

- Node.js 20+ 与 npm
- Go 1.26+
- Rust stable（建议先执行 `rustup update stable`；当前验证版本 Rust 1.100.1）
- Linux 图形开发依赖（Ubuntu 22.04/24.04）：

```bash
sudo apt update
sudo apt install -y \
  build-essential curl wget file pkg-config \
  libwebkit2gtk-4.1-dev libgtk-3-dev \
  libayatana-appindicator3-dev librsvg2-dev \
  libxdo-dev
```

> 当前桌面端依赖中没有 `openssl-sys`，不需要安装 `libssl-dev`。如果系统启用了多架构，安装 `libssl-dev` 反而可能触发 `amd64/arm64/i386` 版本必须完全一致的依赖冲突。

Tauri 2 与相关插件使用当前最新兼容版本。仓库级 `.cargo/config.toml` 使用 sparse 镜像，避免受本机失效的全局 Git 镜像影响。

## 开发与构建

```bash
cd desktop
npm install
npm run tauri dev       # 自动构建 Sidecar、启动 Vite 和 Tauri 窗口
```

单独构建 Sidecar：

```bash
npm run sidecar
# 输出：src-tauri/binaries/agentctl-<rust-target-triple>
```

Production bundle：

```bash
npm run build           # TypeScript 检查 + Vite production build
npm run tauri build     # 生成 deb / AppImage
```

Sidecar 路径查找顺序：

1. `AGENTCTL_SIDECAR`
2. Tauri 应用可执行文件同目录的 `agentctl`
3. `desktop/src-tauri/binaries/agentctl-*`
4. 仓库 `bin/agentctl`

## 测试

```bash
npm test                # Vitest：NDJSON 解析和 Agent 预设转换
npm run build           # TypeScript + Vite 构建
cd ..
go test ./internal/desktop ./internal/cli -count=1
```

在缺少 GTK/WebKit 开发包的 CI 环境中，可以只验证 Rust 语法与类型：

```bash
cd desktop
npm run sidecar
cargo fmt --manifest-path src-tauri/Cargo.toml -- --check
# 安装系统依赖后执行完整检查：
cargo check --manifest-path src-tauri/Cargo.toml
```

`tauri.conf.json` 将 Sidecar 声明为 `externalBin`，因此直接在干净工作区执行 `cargo check` 前需要先运行 `npm run sidecar`。使用 `npm run tauri dev/build` 时会自动完成。

## 数据位置

Tauri 应用数据目录下：

```text
<app-data>/local/
├── agentregistry.db
├── admin-token
├── desktop-token
├── runner-key
└── runner/control.sock

<app-data>/remote-runner/
├── runner.json
└── control.sock

<app-config>/profiles.json     # 远程连接配置，0600
```

本地模式生成的 Admin Token、Runner Key 不会展示在界面中；界面只使用自动生成的本地用户 Token。

## 当前限制

- 首版仅支持 Linux；macOS/Windows 在后续版本实现。
- 首版远程认证仅支持 API Token，不包含 GitHub/OIDC 浏览器登录。
- 当前凭证按 `agentctl` 的 Linux 信任模型保存在 `0600` 文件中，后续可切换到桌面系统 Keychain。
- 真实 Agent 执行依赖本机已安装并登录对应 CLI；测试不调用外部模型服务。
- 审批能力由原生 CLI 决定：Codex、Claude Code、ACP/OpenCode 的请求批准模式使用真实双向权限协议；Pi 当前不支持交互审批，只能使用完全访问模式。
