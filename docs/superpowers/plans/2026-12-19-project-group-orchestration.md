# 项目组与需求编排 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在现有 Agent Registry 中实现持久化项目组、需求确认与计划确认、开发任务派发、负责人/独立审查、受控 Git 集成、部署 webhook、人工验证、停滞重试和桌面端管理界面。

**Architecture:** 新增独立的 `ProjectGroup` / `ProjectRequirement` 聚合与 `internal/project` 协调器，复用 `chatrunner` 执行 Agent Turn；负责人和审查 Agent 使用强隔离纯文本模式并读取 Hub 注入的证据，开发 Agent 使用工具模式并通过 workdir 覆盖进入各自长期 worktree；Hub 的 Git 适配器只操作共享远程分支，部署适配器通过 webhook 触发验证环境。

**Tech Stack:** Go、GORM（SQLite/MySQL 共享实现）、内存 Store、net/http、React + TypeScript + Vitest、系统 Git CLI、可注入的本地 HTTP 部署 webhook。

**Spec:** `docs/superpowers/specs/2026-12-19-project-group-orchestration-design.md`

## Global Constraints

- 工作区已有与本功能无关的未提交修改，禁止改动 `desktop/src/components/ChatView.tsx`、`desktop/src/components/WorkspaceView.tsx`、`desktop/src/styles.css`、`docs/superpowers/specs/2026-12-19-turn-change-checkpoint-design.md` 及无关测试。
- 不自动提交 git commit；最终保持所有实现改动在 working tree 中。
- 项目组只允许一个项目；成员增删和仓库授权只能由人操作。
- 一个项目组恰好一个负责人、一个独立审查 Agent、至少一个开发 Agent。
- 负责人和独立审查不写代码；开发 Agent 通过 `Agent × Repository` 长期 worktree 工作，交付只通过 git push 任务分支。
- 自动重试最多 2 次（共 3 次尝试）；等待人工/审批/依赖不计入无进展；取消支持 Attempt/Task/Requirement 三级。
- 不新增外部依赖，不改变现有 group discussion API 语义。
- 每次生产改动前先写失败测试；每一步验证通过后再进入下一步。

---

### Task 1: 协议模型与持久化契约

**Files:**
- Create: `internal/protocol/project.go`
- Modify: `internal/protocol/dto.go`（HubCapabilities 增加 `projectGroups`）
- Modify: `internal/store/store.go`（新增 project group/requirement/session reference 方法）
- Create: `internal/store/projects.go`

**Interfaces:**
- Produces: `protocol.ProjectGroup`, `ProjectRepository`, `CheckCommand`, `ProjectMember`, `RepoBinding`, `ProjectEnvironment`, `ProjectRequirement`, `ProjectTask`, `ProjectMessage`, `ProjectReview`, `ProjectDeployment`；成员/状态常量；Store 方法 `CreateProjectGroup/ProjectGroupByID/ListProjectGroups/SaveProjectGroup/DeleteProjectGroup/CreateRequirement/RequirementByID/ListRequirements/SaveRequirement/LinkProjectSession/ProjectSession`。

- [ ] 写协议序列化与常量测试，确认 JSON 字段、角色/状态常量和 capability 默认值。
- [ ] 运行测试观察缺少类型导致编译失败。
- [ ] 添加模型、接口与 group/requirement 校验、深拷贝辅助函数。
- [ ] 运行 `GOCACHE=/tmp/agent-registry-go-cache go test ./internal/protocol ./internal/store -count=1`。

### Task 2: 内存与 GORM 存储实现及迁移

**Files:**
- Create: `internal/store/memstore_projects.go`
- Create: `internal/store/mysql_projects.go`
- Create: `internal/store/project_references.go`
- Modify: `internal/store/sqlite.go`（AutoMigrate 新表）
- Modify: `internal/store/mysql.go`（AutoMigrate/关联清理）
- Create: `internal/store/projects_test.go`

**Interfaces:**
- Consumes: Task 1 Store 接口与模型。
- Produces: MemStore、MySQL/SQLite 原子保存、乐观锁、唯一活跃需求约束、项目组删除级联、项目会话引用保护。

- [ ] 在 `projects_test.go` 写内存与 SQLite 共享用例：创建/读取/列出、版本冲突、相同创建请求幂等、一个项目同时只有一个活跃需求、成员/仓库校验、删除空闲组、活跃需求阻止删除、深拷贝隔离、项目会话引用查询。
- [ ] 运行测试观察接口未实现/表不存在失败。
- [ ] 实现内存与共享 GORM 方法及迁移，确保事务内保存聚合与项目会话引用。
- [ ] 运行 `GOCACHE=/tmp/agent-registry-go-cache go test ./internal/store -count=1`。

### Task 3: ChatRunner workdir 覆盖与项目会话保护

**Files:**
- Modify: `internal/chatrunner/chatrunner.go`
- Modify: `internal/protocol/frame.go`
- Modify: `internal/hubws/stream.go`
- Modify: `internal/runner/turns.go`
- Modify: `internal/chatrunner/chatrunner_test.go`
- Modify: `internal/runner/turns_test.go`

**Interfaces:**
- Produces: `chatrunner.Request.Project`, `Request.Workdir`; runner 帧 `workdir`；HTTP direct 与 WS Runner 均在执行时覆盖 workdir；普通私聊 Turn 不能写入项目会话。

- [ ] 先写失败测试：项目会话拒绝普通私聊 Turn；WS 帧携带 workdir；HTTP/WS 适配器看到覆盖后的 workdir。
- [ ] 运行相关测试确认失败。
- [ ] 扩展 Request/Frame/Hub Execute，并在 Runner 与 HTTP dispatch 构造适配器 config 时复制 native map 覆盖 `workdir`；不用 prompt 代替行为约束。
- [ ] 运行 `GOCACHE=/tmp/agent-registry-go-cache go test ./internal/chatrunner ./internal/hubws ./internal/runner -count=1`。

### Task 4: Git 与部署驱动

**Files:**
- Create: `internal/project/git.go`
- Create: `internal/project/git_test.go`
- Create: `internal/project/deploy.go`
- Create: `internal/project/deploy_test.go`

**Interfaces:**
- Produces: `GitManager` 接口：`EnsureRepository/CreateTaskBranch/InspectBranch/RunChecks/MergeBranch/CreateVerifyBranch`；`CommandGit` 基于系统 `git`；`DeployDriver` 接口：`Deploy`；`WebhookDeploy` POST JSON 并解析返回。

- [ ] 用临时 bare remote 写真实 git 失败测试：创建任务分支、检查领先提交、diff、检查命令、合并成功、冲突检测并保持目标分支不变、验证分支创建。
- [ ] 写部署 webhook 失败测试：成功记录部署 URL/ID、超时/非 2xx 返回明确错误。
- [ ] 运行测试确认失败。
- [ ] 实现受控 `exec.CommandContext`（参数数组、无 shell）、分支名校验、输出截断和仓库串行锁，以及 HTTP webhook 驱动。
- [ ] 运行 `GOCACHE=/tmp/agent-registry-go-cache go test ./internal/project -count=1`。

### Task 5: 项目组与需求编排服务

**Files:**
- Create: `internal/project/service.go`
- Create: `internal/project/requirements.go`
- Create: `internal/project/scheduler.go`
- Create: `internal/project/review.go`
- Create: `internal/project/messages.go`
- Create: `internal/project/monitor.go`
- Create: `internal/project/service_test.go`

**Interfaces:**
- Consumes: Store、GitManager、DeployDriver、可注入的 `startTurn`。
- Produces: 项目组创建/更新/校验、需求澄清与两阶段确认、计划 JSON 解析/校验、任务调度、worktree 派发、检查、负责人/审查双层审查、返工、分歧裁决、冲突修复者指定、集成/部署/人工验证、消息、停滞/重试/取消、恢复。

- [ ] 先写服务失败测试（确定性假 Turn）覆盖：
  - 负责人澄清 → 人确认需求 → 生成计划 → 人确认计划 → 任务派发；
  - 同 Agent 串行、依赖屏障、workdir/分支/提示传播；
  - 开发 push 成功后检查、负责人+审查通过、合并和验证分支；
  - 审查返工不计自动重试、分歧需人工、自动重试最多 2 次；
  - 合并冲突需人指定另一 Agent，冲突修复后重试合并；
  - 部署 webhook 成功/失败和人工验证通过/驳回；
  - 开发消息块解析、审查只能发给负责人；
  - 无进展预警/硬停滞、取消 Attempt/Task/Requirement、重启对账。
- [ ] 运行测试确认失败。
- [ ] 实现服务状态机、调度、审查与恢复，所有外部副作用以幂等键和重新校验保护。
- [ ] 运行 `GOCACHE=/tmp/agent-registry-go-cache go test -race ./internal/project -count=1`。

### Task 6: Hub API 与启动接线

**Files:**
- Create: `internal/hubapi/projects.go`
- Create: `internal/hubapi/projects_test.go`
- Modify: `internal/hubapi/server.go`
- Modify: `internal/desktop/service.go`
- Modify: `internal/cli/service.go`

**Interfaces:**
- Produces: 设计第 12 节全部 REST 路由、所有权与用户认证、错误映射；`hubapi.Options.WorkspaceRoot`；desktop/CLI 传入 `<data-dir>/projects`。

- [ ] 先写 API 失败测试：创建项目组、角色校验、需求生命周期、消息、计划确认、取消、冲突指定、验证、未授权访问隔离。
- [ ] 运行测试确认失败。
- [ ] 注册路由和服务生命周期（Recover/Close），将 Git 根目录接到本地/CLI 数据目录。
- [ ] 运行 `GOCACHE=/tmp/agent-registry-go-cache go test ./internal/hubapi ./internal/desktop ./internal/cli -count=1`。

### Task 7: 桌面端 API、状态管理与管理界面

**Files:**
- Create: `desktop/src/lib/projectGroups.ts`
- Create: `desktop/src/lib/projectGroups.test.ts`
- Create: `desktop/src/components/ProjectGroupsView.tsx`
- Create: `desktop/src/components/project/ProjectGroupDialog.tsx`
- Create: `desktop/src/components/project/RequirementPanel.tsx`
- Create: `desktop/src/components/project/project.css`
- Create: `desktop/src/components/project/projectUI.test.tsx`
- Modify: `desktop/src/lib/api.ts`
- Modify: `desktop/src/types.ts`
- Modify: `desktop/src/store/useAppStore.ts`
- Modify: `desktop/src/components/Sidebar.tsx`
- Modify: `desktop/src/App.tsx`

**Interfaces:**
- Produces: 类型化 HubClient 方法；项目组创建/编辑、需求对话、需求确认、计划编辑确认、任务状态/分支/commit/检查、消息、审查裁决、冲突指派、部署链接、人工验证、取消/重试。

- [ ] 先用 Vitest 写失败测试：角色/状态标签、计划校验、API URL/JSON 契约、UI 策略（只读负责人/审查、开发 worktree、分歧与验证操作可见性）。
- [ ] 运行测试确认失败。
- [ ] 实现 API 客户端、数据模型/策略纯函数、界面和主题变量 CSS；避免与现有群聊 CSS 冲突。
- [ ] 运行 `cd desktop && npm test -- --run && npm run build`。

### Task 8: 文档、使用说明与完整验证

**Files:**
- Modify: `README.md`、`README.en.md`、`docs/usage.md`、`docs/usage.en.md`、`desktop/README.md`
- Modify: 本计划文件勾选状态与验证记录

- [ ] 补充项目组定位、配置步骤、人工确认点、Git/Worktree 规则、部署 webhook、失败/重试/取消与已知边界。
- [ ] 运行：
  - `GOCACHE=/tmp/agent-registry-go-cache go test -p 1 ./... -count=1 -timeout=180s`
  - 群聊/项目组相关 `go test -race`（需要时在允许回环监听的权限下运行）
  - `GOCACHE=/tmp/agent-registry-go-cache go vet ./...`
  - `cd desktop && npm test -- --run && npm run build`
  - `git diff --check`
- [ ] 用无头浏览器检查项目组页面宽窄屏布局，记录未执行的 MySQL/真实 Agent/真实部署平台验证项。
