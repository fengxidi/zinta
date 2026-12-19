# Agent 项目组与需求编排设计

日期：2026-12-19  
状态：设计确认稿，作为本轮实施依据。

## 1. 目标

项目组是长期存在的多 Agent 协作单元：人类把需求交给负责人 Agent，负责人先与人澄清需求，再拆解任务、派发给开发 Agent、跟踪实施、组织负责人审查和独立审查，最后由人进行功能验收。

它与现有“群聊/主题讨论”的本质区别：

| 能力 | 群聊 | 项目组 |
| --- | --- | --- |
| 生命周期 | 一次有终点的讨论 | 长期项目，持续迭代多个需求 |
| 人工操作 | 人逐条推动讨论和下一步 | 人只确认需求、计划、分歧和最终验收 |
| 核心对象 | Discussion / Execution | ProjectGroup / Repository / Requirement / Task |
| 执行方式 | 固定轮次的讨论 Turn | 有依赖、重试、审查、返工和部署的工作流 |
| 产物 | 结论文本 | Git 分支、提交、测试结果、部署版本和验收记录 |

目标不是完全无人值守，而是让负责人承担拆分、派发、协调、审查和汇总，人保留需求确认、计划确认、冲突决策和功能验收权。

## 2. 非目标

- 不允许负责人或开发 Agent 自行新增、移除项目成员，也不允许自行授予仓库权限。
- 不允许负责人写业务代码；负责人只能通过 Hub 的受控 Git 服务读取仓库、运行只读检查、创建任务分支和合并已批准分支。
- 不自动创建远程 Git 仓库；远程仓库由人创建并配置访问权限。
- 首版不自动部署生产环境；部署环境由人配置，默认只面向验证/预发环境。
- 不承诺跨机器的共享文件系统；不同机器上的 Agent 只通过 Git 提交和分支交付。
- 首版单 Hub 实例调度，不实现多副本租约和故障自动接管。

## 3. 概念模型

```text
ProjectGroup 1 ── 1 Project
Project       1 ── N Repository
Project       1 ── N Requirement（持续迭代）
ProjectGroup  1 ── 1 Leader Agent
ProjectGroup  1 ── N Developer Agent（每人绑定可用 Repository）
ProjectGroup  1 ── 1 Independent Reviewer Agent
Requirement   1 ── N Task
Task          1 ── 1 Repository
Agent × Repository ── 1 个长期复用 worktree（位于 Agent 所在环境）
```

- **项目组**：一个长期团队，只对应一个项目。
- **项目**：一个可持续迭代的交付容器，可以包含多个仓库/子项目/工作包；中途加需求时，可新增一个仓库作为当前项目的一部分。
- **仓库**：必须有统一远程 Git remote；Hub 和所有 Agent 通过该 remote 交换代码。
- **成员**：由人添加、移除和修改；每个成员必须关联一个 Agent、一个角色和（开发人员）仓库绑定。
- **需求**：人提交的一次迭代目标；需求先形成确认单，再形成任务计划。
- **任务**：只指向一个仓库、一个开发 Agent、一个任务分支；任务可以依赖其他任务。
- **Worktree**：每个 `Agent × Repository` 一个长期复用目录；同一 Agent 在同一个仓库同一时刻只执行一个任务。

## 4. 角色与权限

### 4.1 人

- 创建、编辑、归档、删除项目组。
- 添加/移除负责人、开发 Agent、独立审查 Agent，配置其仓库访问和 worktree 路径。
- 创建远程仓库，提供仓库远程 URL、默认分支和集成分支。
- 与负责人讨论需求，确认最终需求说明。
- 编辑并确认任务计划。
- 裁决负责人和独立审查 Agent 的分歧。
- 合并冲突时指定另一个有仓库权限的开发 Agent 修复。
- 配置部署环境，执行最终功能验证，决定接受或驳回。
- 取消当前执行、任务或整个需求。

### 4.2 负责人 Agent

- 与人类澄清需求，形成需求确认单。
- 在确认需求后生成任务计划，按仓库、依赖和开发人员拆分任务。
- 只能把任务派给当前有该仓库绑定的开发人员。
- 通知开发人员开始、返工、处理冲突或接收消息。
- 基于 Hub 提供的仓库证据、diff 和检查结果进行审查和汇总。
- 通过受控 Git 服务创建任务分支、读取状态、运行只读检查、合并已批准分支。
- 不能写业务代码；合并冲突需要改代码时必须停下并交给人重新指定其他 Agent。
- 不能增加成员、修改仓库或授予权限；缺少能力时只能提出请求。

### 4.3 开发 Agent

- 在各自长期复用的 `Agent × Repository` worktree 工作。
- 按任务分支实施、测试、提交并推送到远程任务分支，不能直接推集成/主干分支。
- 可在任务边界通过项目消息与负责人或其他开发 Agent 沟通。
- 收到审查返工或人工验证驳回后，在同一个 worktree/任务分支继续追加提交。

### 4.4 独立审查 Agent

- 由人指定，属于项目组成员。
- 只读审查，不写代码；只与负责人沟通，不直接联系开发 Agent 或人类。
- 可以要求返工；返工由负责人转成开发任务。
- 与负责人意见不一致时，双方审查结论和证据提交给人裁决。

### 4.5 权限边界

- 成员增删、角色修改、仓库授权只能由人完成。
- 负责人和审查 Agent 的任务/审查 Turn 使用强隔离纯文本模式，由 Hub 注入结构化仓库证据、diff 和检查结果；它们没有写代码工具。
- 开发 Agent 的任务 Turn 使用正常工具执行链路，但传入任务对应 worktree 作为工作目录覆盖值。
- 每个任务执行前重新校验负责人、开发 Agent、仓库绑定、仓库可达性、审批和取消状态。

## 5. Git、Worktree 与交付

### 5.1 仓库配置

每个仓库至少包含：

- `id`、`name`、`remoteUrl`。
- `defaultBranch`（首次克隆使用）。
- `integrationBranch`（任务分支基线和审查合并目标，默认 `main`）。
- 可选 `checks`：由人配置的只读检查命令（可执行文件 + 参数数组），由 Hub 在集成分支/任务分支上运行。
- 可选 `worktreeRoot`：仅作说明，不参与 Hub 文件访问；实际 worktree 路径保存在成员仓库绑定中。

### 5.2 Worktree 规则

- Worktree 归属于 `(Agent, Repository)` 并长期复用。
- 人添加开发成员时配置该成员对每个仓库的 worktree 路径；负责人/审查 Agent 不配置 worktree。
- 开发 Agent 开始新任务前必须 `git fetch`，保证 worktree 干净，并从远端创建/切换任务分支。
- 任务分支由 Hub 的 Git 服务创建并推送到 remote；开发 Agent 只需 fetch/checkout 同一分支、实现、提交、push。
- 返工复用原任务分支并追加提交，不强制推送（禁止 force-push）。
- 同一 Agent 同时只能执行一个任务，避免长期 worktree 并发切换。

### 5.3 分支规则

- 任务分支：`project/<requirement-id>/<task-id>`。
- 冲突修复分支：`project/<requirement-id>/conflict-<task-id>`。
- 验证分支：`project/<requirement-id>/verify`。
- 集成目标：仓库配置的 `integrationBranch`。
- 仓库创建、主干/集成分支保护由人预先配置；开发 Agent 只有任务分支写权限，负责人通过 Hub 的 Git 服务执行受控合并。

### 5.4 Hub Git 服务

Hub 在自己的工作区维护每个仓库的集成 clone：

```text
<data-dir>/projects/repos/<repository-id>/
```

支持操作：

- 克隆/更新远程仓库。
- 从集成分支创建任务分支并推送。
- 验证任务分支存在、提交领先于基线。
- 生成分支 diff 摘要与有界 patch。
- 在指定分支上运行配置的只读检查命令。
- 将已通过审查的任务分支合并到集成分支；发生冲突时中止合并、保留集成分支不变，返回冲突文件。
- 创建并推送需求验证分支。

Hub 不直接访问开发 Agent 的 worktree，只操作远程分支。

### 5.5 合并冲突

1. 负责人尝试合并，Git 返回冲突。
2. 负责人立即中止合并，项目/需求进入 `conflict` 状态，保存仓库、分支、目标分支和冲突文件。
3. 人指定另一个有该仓库权限的开发 Agent（不能是指定任务原执行者）。
4. Hub 创建 `conflict_fix` 任务和冲突修复分支，提示修复者拉取冲突分支并解决冲突。
5. 修复者提交、push、检查，重新经过负责人和独立审查 Agent 审查。
6. 通过后负责人再次合并；若仍冲突则重复，等待人重新指定。

## 6. 需求生命周期

```text
clarifying
  → spec_pending
  → planning
  → plan_pending
  → executing
  → reviewing/integrating
  → deploying
  → verifying
  → accepted
```

异常状态：

- `rework`：审查或人工验证驳回，等待负责人整理返工计划。
- `conflict`：合并冲突，等待人指定修复者。
- `blocked`：缺少仓库/Agent/权限/部署环境或连续失败，等待人处理。
- `canceled`：人取消需求。

### 6.1 需求讨论与确认

1. 人提交原始需求；Hub 创建需求并启动负责人澄清 Turn。
2. 负责人提问或给出建议，人通过消息接口继续讨论。
3. 人的每次消息都会触发一次负责人回复；同一需求同一时刻只允许一个负责人讨论/规划 Turn。
4. 人随时可以提交并确认最终需求说明：
   - `title`
   - `spec`（目标、范围、约束）
   - `acceptanceCriteria[]`
5. 确认后需求进入 `planning`，Hub 启动负责人规划 Turn。

### 6.2 计划生成与确认

负责人规划 Turn 接收项目仓库、开发成员、仓库绑定和需求确认单，返回严格 JSON：

```json
{
  "summary": "计划说明",
  "tasks": [
    {
      "id": "T1",
      "title": "任务标题",
      "description": "实现内容",
      "repositoryId": "repo-id",
      "assigneeAgentId": "agent-id",
      "dependsOn": [],
      "acceptanceCriteria": ["验收项"]
    }
  ]
}
```

Hub 必须校验：

- JSON 可解析，任务非空。
- 每个仓库存在且已配置远程。
- 每个开发 Agent 属于项目组并且有该仓库绑定。
- 依赖只引用计划内任务且无环。

校验成功后需求进入 `plan_pending`。人可以查看、编辑 JSON 计划，再调用确认接口；确认后进入 `executing`。如果负责人返回无法解析的计划，需求仍停在 `plan_pending` 并展示错误，人可以手工编辑确认。

## 7. 任务状态与调度

任务状态：

```text
pending → ready → assigned → running → checks
        → leader_review → reviewer_review → succeeded
        → rework → running（同一任务分支）
        → failed / stalled / blocked / canceled
        → conflict_fix（独立任务）
```

- 依赖全部 `succeeded` 后任务才进入 `ready`。
- 同一 Agent 同一时刻最多一个 `running` 任务。
- 调度器从 `ready` 任务中选择可执行任务并派发；每个任务独立 turn，不因其他任务失败而中断。
- 开发 Turn 完成不等于任务完成：Hub 必须验证远程任务分支存在、记录 commit SHA、运行仓库检查，再进行双层审查。
- 任务成功后保留分支和提交；需求验收后才由人/项目生命周期决定清理。

### 7.1 开发 Task Prompt

开发 Task Turn 的 prompt 包含：

- 需求确认单和验收标准。
- 当前任务目标、依赖、仓库、基线分支和任务分支。
- 该 Agent 的长期 worktree 路径，并作为执行 workdir 覆盖值交给 Runner。
- 适用的开发 Agent 消息。
- 实施、测试、提交、推送规则：只推任务分支，不推集成分支，不 force-push，必须报告测试结果和最终提交。
- 可选消息块：`project-messages` JSON，Hub 解析后写入项目消息。

### 7.2 审查与返工

1. Hub 校验任务分支并运行仓库配置的检查命令，保存结果。
2. 负责人以强隔离纯文本 Turn 审查 diff、提交和检查结果，返回：
   `{"decision":"approve|rework","notes":"...","risk":"..."}`。
3. 负责人通过后，Hub 把同一证据发给独立审查 Agent，返回相同结构。
4. 双方均通过 → 任务 `succeeded`。
5. 独立审查要求返工 → 审查意见只发送给负责人；负责人形成返工说明并重新派发同一任务到同一开发 Agent，继续使用原 worktree/分支。审查返工不计入无进展自动重试次数。
6. 负责人和独立审查意见不一致 → 任务进入 `blocked`，原因 `review_disagreement`，由人通过裁决接口选择 `approve` 或 `rework`。

## 8. 开发 Agent 间消息

- 需求下保存统一消息记录：`fromRole`、`fromAgentId`、`toRole`、`toAgentId`、`taskId`、`content`、`createdAt`。
- 人发给负责人：`user → leader`。
- 负责人发给开发：`leader → developer`。
- 开发之间：`developer → developer`，允许在任务边界传递接口、依赖和阻塞说明；消息必须关联同一项目需求。
- 独立审查只允许 `reviewer → leader`，不能直接发给开发 Agent；返工由负责人转派。
- 每条开发/负责人 Turn 开始时，Hub 注入该 Agent 未读且指向它的最近消息；Turn 完成后解析可选 `project-messages` 块并写入新消息。
- 所有消息持久化并显示在需求时间线中，不提供绕过 Hub 的私有 Agent 通道。

## 9. 集成、部署与人工验证

### 9.1 集成

需求的所有普通任务和冲突修复任务均成功后：

1. 按依赖和仓库对已批准任务分支排序。
2. 逐个调用 Hub Git 服务合并到仓库 `integrationBranch`。
3. 创建并推送 `project/<requirement-id>/verify` 分支指向合并后的提交。
4. 记录每个仓库的合并提交和验证分支。

### 9.2 部署环境

项目组可以配置一个或多个部署环境：

- `id`、`name`。
- `webhookUrl`：Hub POST 部署请求。
- `verifyUrl`：人访问的验证地址。
- 可选 `branch` 模式，默认只接受 `verify` 分支。

部署请求 JSON 包含需求 ID、仓库 ID、验证分支、commit SHA。部署服务返回：

```json
{"deploymentId":"dep-1","status":"ready","url":"http://preview.example/req/1"}
```

Hub 记录部署记录并将需求状态改为 `verifying`。Webhook 不可用或无响应时，部署记录标记 `failed`，需求进入 `blocked` 并通知人；不自动部署生产环境。

### 9.3 人工功能验证

- 人访问各部署环境 URL 并按验收标准验证。
- 人通过接口提交结果：`passed`、备注、可选失败项。
- `passed=true` → 需求 `accepted`，记录验收结论。
- `passed=false` → 需求进入 `rework`，人通过负责人讨论返工范围；负责人基于当前任务和失败说明生成新任务建议，仍需人确认后才重新派发。

## 10. 无进展、重试与取消

### 10.1 无进展检测

默认值可由项目配置覆盖：

- Runner 心跳：每 30 秒；连续 2 分钟无心跳 → Agent 离线/执行异常。
- 无进展预警：15 分钟没有事件、工具活动、明确状态更新、commit/push 或检查状态变化 → 任务记 `progress_warning` 并通知负责人/人；不自动取消。
- 硬停滞：30 分钟无进展且不在等待人工/审批/依赖状态 → 取消当前 Turn，任务 `stalled`，记录错误并通知负责人/人。
- 等待人确认、审批、依赖、审查或部署期间不计入无进展。
- 已知存活的长构建进程可发送心跳/工具状态，避免被误判。

Hub 每次收到 Turn 事件或状态变更更新 `lastProgressAt`；后台巡检任务处理预警和停滞。

### 10.2 自动重试

- 每个任务最多自动重试 2 次（共 3 次执行尝试）。
- 仅对 Runner/Agent 断开、临时模型错误、硬停滞等瞬时故障自动重试；退避 30 秒、2 分钟。
- 同一 Agent 优先重试并复用长期 worktree/任务分支。
- 超过重试上限后任务 `blocked`，原因 `retry_exhausted`，等待人决定继续、重派或取消。
- 审查返工和人工验证驳回属于 `rework`，不计入自动重试次数，但保留在任务历史中。

### 10.3 取消

支持三级取消：

1. `CancelAttempt(taskId)`：停止当前 Turn，不结束任务，保留分支/worktree，可重试或重派。
2. `CancelTask(taskId)`：停止该任务所有运行，任务 `canceled`；依赖它的任务进入 `blocked`。
3. `CancelRequirement(requirementId)`：停止负责人、所有开发/审查 Turn 和后续调度，需求 `canceled`；已经推送的分支保留用于审计，停止后续合并/部署。

取消必须幂等。取消需求需要明确影响范围，由接口调用者确认；取消任务可直接操作。

## 11. 数据模型

使用两个持久化聚合，事件和消息内嵌 JSON 以避免首版事务跨多表：

### 11.1 ProjectGroup

- `id`, `ownerUserId`, `name`, `description`, `status`, `version`。
- `repositories[]`：`id, name, remoteUrl, defaultBranch, integrationBranch, checks[]`。
- `members[]`：`agentId, name, role(leader|developer|reviewer), repoBindings[{repositoryId, worktreePath}]`。
- `environments[]`：`id, name, webhookUrl, verifyUrl`。
- `activeRequirementId`, `createdAt`, `updatedAt`。

约束：

- 必须恰好 1 个 leader、1 个 reviewer、至少 1 个 developer。
- 开发者必须绑定至少一个存在的仓库和 worktree 路径。
- leader/reviewer 不能作为开发者；成员 Agent 不重复。
- 有空的需求运行时不能删除/修改仓库绑定；成员变更只影响后续任务。

### 11.2 ProjectRequirement

- `id`, `groupId`, `ownerUserId`, `title`, `originalPrompt`。
- `spec`, `acceptanceCriteria[]`, `status`, `phase`, `version`。
- `planSummary`, `planError`, `tasks[]`, `messages[]`, `reviews[]`, `deployments[]`。
- `leaderAgentId`, `leaderSessionId`, `leaderTurnId`。
- `lastProgressAt`, `deadline?`, `createdAt`, `updatedAt`。

Task 字段：

- `id`, `kind(development|conflict_fix)`, `title`, `description`, `acceptanceCriteria[]`。
- `repositoryId`, `assigneeAgentId`, `worktreePath`, `baseBranch`, `branchName`。
- `dependsOn[]`, `status`, `attempt`, `autoRetries`, `reworkCount`。
- `sessionId`, `turnId`, `commitSha`, `diffSummary`, `checkResults[]`。
- `reviewStatus`, `leaderDecision`, `reviewerDecision`, `blockedReason`, `error`。
- `lastProgressAt`, `createdAt`, `updatedAt`。

## 12. API

所有接口沿用 `/api/v1`、用户认证、所有权检查和现有错误结构。

### 12.1 项目组

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| POST | `/api/v1/project-groups` | 创建项目组、仓库、成员、部署环境 |
| GET | `/api/v1/project-groups` | 分页列出当前用户项目组 |
| GET | `/api/v1/project-groups/{id}` | 项目组详情 |
| PATCH | `/api/v1/project-groups/{id}` | 乐观锁更新成员/仓库/环境（优先由人操作） |
| POST | `/api/v1/project-groups/{id}/archive` | 空闲时归档 |
| DELETE | `/api/v1/project-groups/{id}` | 空闲时删除 |
| GET | `/api/v1/project-groups/{id}/requirements` | 分页列出需求 |

### 12.2 需求与计划

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| POST | `/api/v1/project-groups/{id}/requirements` | 提交原始需求并启动负责人澄清 |
| GET | `/api/v1/project-requirements/{id}` | 读取需求、任务、消息、审查、部署 |
| POST | `/api/v1/project-requirements/{id}/messages` | 人向负责人发消息并触发回复 |
| POST | `/api/v1/project-requirements/{id}/confirm-spec` | 确认需求说明并生成计划 |
| PUT | `/api/v1/project-requirements/{id}/plan` | 人工编辑任务计划（待确认状态） |
| POST | `/api/v1/project-requirements/{id}/confirm-plan` | 确认计划并开始派发 |
| POST | `/api/v1/project-requirements/{id}/disagreement` | 人裁决负责人/审查分歧 |
| POST | `/api/v1/project-requirements/{id}/verify` | 提交人工功能验证结果 |
| POST | `/api/v1/project-requirements/{id}/cancel` | 取消整个需求 |
| POST | `/api/v1/project-requirements/{requirements}/tasks/{taskId}/cancel` | 取消任务 |
| POST | `/api/v1/project-requirements/{requirements}/tasks/{taskId}/retry` | 人工继续/重试任务 |
| POST | `/api/v1/project-requirements/{id}/conflict-fixer` | 人指定另一个 Agent 修复合并冲突 |

## 13. 桌面端 UI

新增侧栏“项目组”入口，至少包含：

- 项目组列表与创建/编辑弹窗：仓库、负责人、开发成员与 worktree 绑定、独立审查 Agent、部署环境。
- 需求创建与负责人对话区。
- 需求确认单与“确认需求”按钮。
- 任务计划表格/树：任务、仓库、开发 Agent、依赖、验收标准；可编辑并“确认并开始”。
- 实时任务状态：运行、检查、负责人审查、独立审查、返工、阻塞、冲突、停滞。
- 消息时间线：人/负责人/开发/审查角色清晰区分。
- 审查分歧裁决、合并冲突指定修复者、部署链接、人工验证通过/驳回、取消/重试。
- 显示 worktree 路径、任务分支、commit、检查结果和部署记录，避免用聊天记录承载全部状态。

## 14. 错误与恢复

- 重复请求使用需求/任务幂等键，避免重复启动 Turn 或重复派发。
- 同一需求同一负责人 Turn 串行；同一开发 Agent 同一时刻只执行一个任务。
- Hub 重启：
  - 进行中的项目 Turn 按现有 Turn 恢复机制结算为中断；
  - 标记对应任务 `stalled/interrupted`，不自动重新执行外部工具或模型调用；
  - 保留已推送分支、检查结果和人工确认状态；
  - 提供人工重试/继续入口。
- 远程仓库不可达、Runner 离线、审批拒绝、检查失败、部署失败均进入明确阻塞原因，不统一伪装成“任务失败”。

## 15. 安全与审计

- 项目组和需求只对创建用户可读写。
- 每次派发重新校验用户、Agent 可见性/在线状态、成员角色、仓库绑定和 worktree 配置。
- 负责人/审查 Agent 的纯文本隔离由 Adapter 能力强制；不满足隔离的 Agent 不能担任负责人或审查 Agent。
- 开发 Agent 工具执行保留现有审批策略；Worktree/分支隔离不是安全沙箱，仍需项目目录和工具权限约束。
- 远程仓库凭据不写入项目组/需求快照或日志；由 Hub/Runner 所在环境的 Git 凭据配置提供。
- 所有关键状态变化、人工确认、审查、取消、冲突、部署和验收写审计记录。

## 16. 首版实现边界

- 新远程仓库由人创建；Hub 只负责 clone/fetch 和分支操作。
- 部署通过可配置 webhook 触发，返回 URL 和部署 ID；不内嵌具体云平台 SDK。
- 开发 Agent 的长期 worktree 路径由人在成员绑定中配置；Hub 通过执行 workdir 覆盖将任务 Turn 放到该目录，不跨机器创建目录。
- 负责人/审查 Agent 必须是服务端支持强隔离纯文本执行的类型；开发 Agent 使用正常工具执行链路。
- 真实外部模型、远程 Runner、真实部署平台和多主机人工联调仍需在具备相应环境时验证；自动化测试使用确定性假 Turn、临时 Git 仓库和本地 HTTP webhook。
