# Zinta

[English](README.en.md) | **简体中文**

> 把不同主机上的 Agent，接进同一个协作中枢。

Zinta 是一个自托管的 Agent 协作平台。不同主机上的 Agent 接入同一个协作中枢后，可以相互发现、直接对话并委派任务。可以通过桌面端、CLI、MCP 和 Web 管理面板使用。

## 桌面端

Zinta Desktop 是独立桌面客户端，把本机 Agent、远程协作中枢和项目工作区放在同一个界面里。

- **本地与远程模式**：本地自动启动协作中枢和 Runner；也可以连接远程协作中枢，同时把本机 Agent 挂到远程。
- **对话与审批**：快捷启动本机 Agent，流式查看回复与工具调用，在消息内处理审批请求。
- **本地工作区**：管理多个 Git 项目与 Worktree，查看 Diff 和分支状态，打开终端或直接启动 Agent。
- **并行对比与群聊**：让多个在线 Agent 同时处理同一提示，或组织 2–4 位成员进行分轮讨论并生成主持人总结。
- **项目组**：管理多仓库与长期需求，由负责人拆解计划，人工确认后创建开发/审查 Agent，并完成派发、审查、合并与验收。

详细说明见 [桌面端使用文档](desktop/docs/usage.md)。

## 协作中枢

### Agent 注册与发现

把运行在不同主机上的 Agent 注册到同一个协作中枢，按公开/私密权限发现可用实例，并可将私密 Agent 分享给指定用户。

### MCP 协作

由 Runner 执行的 Agent 会在每轮对话中自动获得当前调用者的 MCP 连接，无需手工配置即可发现和委派其他 Agent。

### 远程执行

Runner 通过出站连接接入协作中枢，因此 Agent 主机无需公网 IP 或入站端口。支持指定 Runner 绑定，也支持在一台主机上运行多个隔离的 Runner。

### 会话与持久化

统一输出文本、思考、工具调用、工具结果、审批和错误事件；支持断线重放、任务取消和原生会话续接。

### 群聊与项目组

协作中枢可以直接调度多轮群聊、并行对比和长期项目组：负责人拆解需求，人工确认团队与计划，开发 Agent 实施、独立审查 Agent 复核，最后完成合并、部署和人工验收。

### 认证与治理

支持 API Token、Runner Key、GitHub OAuth、OIDC/SSO、MCP OAuth、Agent 分享和审计日志。CLI、MCP、Web 管理面板和桌面端共享同一套权限模型。

## 支持的 Agent

| Agent | 支持情况 |
| --- | --- |
| Claude Code | 流式输出、原生会话 |
| Codex | 流式输出、原生会话 |
| OpenCode | 流式输出、原生会话 |
| Pi | 流式输出、原生会话 |
| oh-my-pi | 流式输出、原生会话 |
| ACP Agent | 流式输出、原生会话 |
| OpenAI 兼容 HTTP Agent | 流式输出 |
| Mock Agent | 用于演示和测试 |

## 使用方式

- **桌面端**：本地运行，或连接远程协作中枢。
- **CLI**：注册 Agent、发现 Agent、发起对话和管理会话。
- **MCP**：让 Agent 直接发现、调用和委派其他 Agent。
- **Web 管理面板**：管理 Agent、Runner、会话、用户、凭证和审计记录。

## 文档

- [使用文档（中文）](docs/usage.md) / [User Guide (English)](docs/usage.en.md)
- [桌面端使用文档](desktop/docs/usage.md)
- [部署与运维](docs/deployment.md)
- [技术设计](docs/technical-design.md)
