# 整体方案文档阶段设计

日期：2026-12-23
状态：设计确认，进入实现
关联设计：[项目组与需求编排](2026-12-19-project-group-orchestration-design.md)、[业务项目模式](2026-12-23-business-project-mode-design.md)

## 1. 背景

现有项目组流程是：

```text
负责人澄清需求
→ 人确认需求和验收标准
→ 负责人直接生成团队与任务计划
→ 执行 Agent 开始工作
```

任务计划只描述分工，不会统一所有执行 Agent 对以下问题的理解：

- 整体边界和明确不做的事项；
- 公共接口、数据模型、字段口径或业务规则；
- 文件和目录约定；
- 任务之间的依赖与职责边界；
- 验证方式和已知风险。

并行任务越多，不同 Agent 越容易基于不同假设工作。负责人需要在拆任务之前先产出一份由人确认的整体方案文档，作为所有后续 Agent 的共同依据。

## 2. 目标

- 需求确认后，负责人先产出整体方案文档，不直接生成任务计划。
- 人可以编辑并确认整体方案文档；确认后才允许负责人拆解团队和任务。
- 整体方案存储在 Hub 的 ProjectRequirement 中，不依赖任何执行机的本地文件系统。
- 任务计划、执行 Prompt 和审查 Prompt 都引用同一个已确认版本。
- 软件项目和业务项目共用同一流程，但使用不同的文档模板提示。
- 人工验证不通过时，普通返工沿用当前已确认方案；整体方向重大变化时建议新建需求或进入后续版本化修订。

## 3. 非目标

- 本期不实现独立文档库、多人协作文档编辑或文件附件管理。
- 本期不支持在执行期间修改已确认方案；已确认方案在当前需求内锁定。
- 本期不强制为每次人工驳回重新生成整体方案。
- 不引入新的外部文档服务；文档以 Markdown 文本保存在需求记录中。

## 4. 数据模型

### 4.1 ProjectRequirement

新增：

```text
solutionRequired    当前需求是否启用整体方案门禁；新需求确认需求时设置为 true
solutionDocument    整体方案文档，Markdown 文本
solutionVersion     已确认方案版本，从 1 开始；未确认时为 0
solutionConfirmedAt 人工确认时间
solutionError       负责人生成或解析方案时的错误
```

历史需求的 `solutionRequired` 默认为 false，用于兼容升级前已经处于 `plan_pending` 的需求，允许其继续重新解析和确认计划。

新增流程状态和阶段：

```text
RequirementStatusSolutionPlanning = "solution_planning"
RequirementStatusSolutionPending  = "solution_pending"
ProjectPhaseLeaderSolution        = "leader_solution"
```

### 4.2 ProjectTask

新增：

```text
solutionVersion 任务计划确认时所依据的整体方案版本
```

任务执行和审查都以该版本为准。之后即使需求记录增加其他字段，也不会悄悄改变已确认任务依据的版本含义。

### 4.3 文档长度

确认整体方案时限制为最多 64 KiB UTF-8 文本。限制用于避免把不可控大小的内容无限注入每个 Agent 的 Prompt；超过限制时需人精简后重新确认。

## 5. 流程

```text
需求澄清
→ 人确认需求和验收标准
→ 负责人编写整体方案（Markdown）
→ 人编辑并确认整体方案
→ 负责人依据已确认方案生成团队和任务计划
→ 人确认任务计划
→ 任务执行与审查
```

### 5.1 确认需求后

`ConfirmSpec` 不再直接启动任务计划 Turn，而是：

- 设置 `status = solution_planning`；
- 设置 `phase = leader_solution`；
- 清空旧的方案字段；
- 启动负责人 `[PROJECT_STAGE:solution]` Turn。

负责人只输出 Markdown 整体方案文档，不输出团队或任务 JSON。

### 5.2 负责人完成方案

负责人 Turn 完成后：

- 将最终文本写入 `solutionDocument`；
- 设置 `status = solution_pending`；
- 设置 `phase = leader_solution`；
- 成功时清空 `solutionError`，失败时记录错误。

人可以在 UI 中修改文本；Leader Turn 未结束时不允许确认。

### 5.3 人确认方案

新增服务方法和 API：

```text
POST /api/v1/project-requirements/{id}/confirm-solution
body: {"document": "Markdown 文档"}
```

约束：

- 需求状态必须为 `solution_pending`；
- 负责人 Turn 必须已经结束；
- 文档去除首尾空白后不能为空；
- 文档不能超过 64 KiB；
- 确认后 `solutionVersion++` 并记录 `solutionConfirmedAt`；
- 状态切换为 `planning`、`phase = leader_plan`；
- 清空旧计划、团队提案、计划错误和任务；
- 启动负责人 `[PROJECT_STAGE:plan]` Turn。

### 5.4 生成和确认任务计划

`ConfirmPlan` 和 `UpdatePlan` 前必须已经存在已确认整体方案：

```text
solutionVersion > 0 && solutionDocument != ""
```

负责人生成计划时，Prompt 包含已确认方案。所有规范化后的任务写入：

```text
task.solutionVersion = req.solutionVersion
```

## 6. Agent Prompt 注入

所有后续参与者都使用同一份已确认方案，避免“文档写了但 Agent 看不到”。

### 6.1 负责人规划 Prompt

- 规划 Turn 注入已确认方案；
- 明确任务拆分必须与方案一致；
- 不得在任务计划中悄悄引入与方案冲突的新整体决策。

### 6.2 执行 Agent Prompt

执行任务 Prompt 包含：

- 已确认需求与验收标准；
- 已确认整体方案文档及版本；
- 当前任务说明和任务验收标准；
- 业务模式仍包含输入工作目录与独立输出目录。

### 6.3 负责人和独立审查 Prompt

审查 Prompt 包含：

- 已确认需求与验收标准；
- 已确认整体方案文档及版本；
- 当前任务说明、任务验收标准和执行结果；
- 软件模式继续使用 diff；
- 业务模式继续使用 Runner 扫描出的交付物清单，不要求审查 Agent 访问文件系统。

审查 Agent 需要判断任务结果是否不仅满足单任务要求，也符合整体方案。

## 7. 文档模板

负责人编写整体方案时根据 `projectType` 使用不同提示模板。

### 7.1 软件项目

建议包含：

- 目标与非目标；
- 模块和职责边界；
- 接口、协议、数据模型；
- 仓库/目录约定；
- 集成与并行边界；
- 测试与检查策略；
- 风险与待确认项。

### 7.2 业务项目

建议包含：

- 输入资料与口径；
- 字段、指标和业务规则；
- 数据清洗和计算规则；
- 交付物结构与命名；
- 任务输出边界；
- 质量检查与人工验证要点；
- 异常处理与风险。

模板是 Prompt 指引，不强制固定 Markdown 标题解析；系统只把它作为文本保存和注入。

## 8. UI

### 8.1 方案编辑与确认

当需求状态为 `solution_planning` 或 `solution_pending` 时展示“整体方案文档”区域：

- 负责人执行中显示生成状态并禁用确认；
- 可以编辑 Markdown 文本；
- 点击“确认整体方案并生成计划”调用新 API；
- 展示 `solutionError`；
- 显示即将确认的版本说明。

### 8.2 后续阶段展示

一旦 `solutionDocument` 非空，在计划、执行、审查和人工验证阶段展示只读方案摘要/正文及版本号，方便人随时核对。

### 8.3 状态文案

新增：

- `solution_planning`：负责人正在编写整体方案；
- `solution_pending`：等待确认整体方案。

## 9. 兼容与迁移

- 历史需求没有 `solutionDocument` 时按空字符串读取。
- 历史需求如果已经有 Tasks，仍允许继续执行；新的 `ConfirmPlan` 只对需要确认的当前流程强制检查方案已确认。
- 新字段均为可选 JSON 字段；MySQL 由现有 AutoMigrate 增加列。
- 原有软件项目 Git 流程和业务项目输出目录流程不变。

## 10. 验收标准

1. 确认需求后，负责人先进入整体方案阶段，不直接生成任务计划。
2. 负责人输出 Markdown 后，需求进入 `solution_pending`，UI 可编辑并确认。
3. 未确认整体方案时，确认任务计划必须失败。
4. 人确认方案后，负责人计划 Turn 的 Prompt 包含该方案。
5. 计划任务记录 `solutionVersion`。
6. 执行 Agent 和审查 Agent 的 Prompt 都包含已确认整体方案。
7. 业务模式审查仍不挂载工作目录，只使用方案、任务、执行结果和交付物清单。
8. 历史需求和原有软件项目测试保持兼容。
