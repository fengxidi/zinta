# 业务项目模式设计

日期：2026-12-23
状态：设计确认，进入实现
关联设计：[项目组与需求编排](2026-12-19-project-group-orchestration-design.md)

## 1. 背景

项目组最初只面向 Git 软件开发：任务通过独立分支和 worktree 执行，负责人和独立审查 Agent 依据 Git diff 审查，全部任务完成后合入集成分支并创建验证分支。

业务任务同样需要负责人拆解、多 Agent 执行、独立审查、返工和人工验收，但工作对象是 Excel、CSV、报告、Markdown、图片等普通文件，不一定存在 Git 仓库。把业务任务硬套进 Git 分支、commit、merge 流程会引入无用步骤，也无法自然表达“某个任务交付了哪些文件”。

本设计新增显式的业务项目模式，同时保持软件项目模式现有行为。

## 2. 目标

- 项目组显式区分软件开发模式和业务任务模式。
- 业务模式不要求 Git 仓库，不创建分支、不 commit/push、不合并、不创建验证分支、不进入部署。
- 执行任务在绑定业务工作目录的 Runner 上运行，每个任务有独立输出目录。
- 任务完成后由 Runner 扫描输出目录，生成实际交付物清单。
- 负责人和独立审查 Agent 不依赖共享目录，直接依据任务材料、执行结果和交付物清单审查。
- 全部任务审查通过后进入人工验证，人查看交付物路径并决定接受或返工。
- 人工验证不通过时，由负责人重新制定返工计划；返工任务重新执行、审查并刷新交付物清单。

## 3. 非目标

- 本期不实现跨 Runner 的共享文件系统。
- 本期不实现业务文件的在线预览或下载服务；系统负责记录 Runner 扫描出的相对交付物路径。
- 本期不提供跨所有 Agent 适配器的 OS 级只读/写隔离沙箱。执行 Agent 的 cwd 固定到任务输出目录，现有 Agent 工具与审批策略继续生效；Runner 只采集输出目录内的文件作为交付物。
- 本期不改变软件项目模式的任务分支、worktree、diff、合并和验证分支逻辑。
- 本期不允许负责人直接修改业务工作目录中的文件。

## 4. 模式与数据模型

### 4.1 ProjectGroup

`ProjectGroup` 增加：

```text
projectType: software | business
```

语义：

- 缺省或历史数据为 `software`。
- `software`：必须配置仓库，保留现有 Git 流程。
- `business`：必须配置 `workspaceRoot`，不允许仓库和部署环境；开发成员不绑定仓库。

约束：

- `projectType` 是显式流程选择，不能通过检测目录中是否存在 `.git` 推断。
- 已有活动需求时不允许切换 `projectType`，也不允许修改业务 `workspaceRoot`，避免执行中的任务发生目录漂移。

### 4.2 ProjectTask

软件任务继续使用：

```text
repositoryId
baseBranch
branchName
worktreePath
commitSha
diffSummary
```

业务任务使用：

```text
workDir          业务工作目录，等于 ProjectGroup.workspaceRoot
outputDir        当前任务独占输出目录，相对 workspaceRoot
deliverablePaths Runner 实际扫描到的交付物，相对 outputDir
```

业务任务不设置、也不展示：

```text
repositoryId
baseBranch
branchName
worktreePath
commitSha
diffSummary
```

任务创建时生成输出目录：

```text
outputs/<requirementId>/<taskId>/
```

`taskId` 必须是安全的单一路径段：非空、不是 `.` 或 `..`、不能包含 `/`、`\` 或 NUL。输出的绝对路径为：

```text
join(workspaceRoot, outputDir)
```

### 4.3 交付物清单

交付物类型不写死。`deliverablePaths` 仅描述实际存在的文件，规则如下：

- 只包含当前任务 `outputDir` 下的普通文件。
- 路径使用 `/` 分隔，相对于 `outputDir`。
- 符号链接不跟随，也不计入清单。
- 结果按路径排序，避免扫描顺序导致状态抖动。
- 不把目录本身列为交付物；包含文件的子目录通过其中文件路径体现。
- 清单由 Runner 在任务 Turn 成功结束后扫描生成，不信任执行 Agent 在回复中自行声称的路径。

## 5. 执行流程

### 5.1 计划和派发

负责人生成业务计划时，只输出：

```text
summary
agents
tasks: id, title, description, assigneeAgentId, dependsOn, acceptanceCriteria
```

不要求 `repositoryId`、分支或 worktree。系统规范化后为每个任务补充 `workDir` 和 `outputDir`。

派发业务任务时：

- 不调用 Git 服务。
- 目标 Agent 必须是项目开发 Agent。
- 同一 Agent 仍由现有串行门控保证同一时刻只执行一个任务。
- 任务 Turn 的 Runner `workdir` 设为该任务的 `outputDir` 绝对路径，并打开交付物采集。
- Prompt 同时给出只读输入根 `workspaceRoot` 和任务输出目录，要求 Agent 不覆盖其他任务输出。

### 5.2 Runner 侧采集

Runner 收到 `collectArtifacts=true` 的执行请求时：

1. 创建任务输出目录（不存在时）。
2. 将适配器 cwd 设为任务输出目录。
3. 运行 Agent Turn。
4. Turn 成功后扫描输出目录下的普通文件。
5. 在结束帧返回相对路径清单。

Runner 不扫描工作目录的其他位置。即使 Agent 向其他位置写了文件，也不会被纳入该任务交付物。

### 5.3 审查

业务模式的负责人审查和独立审查 Agent **不访问业务工作目录，也不要求与执行 Agent共享目录**。

审查输入只包含：

- 原始需求和确认后的需求；
- 任务标题、说明、验收标准；
- 执行 Agent 的最终结果文本；
- Runner 扫描生成的实际交付物路径清单；
- 此前审查意见和未读协作消息。

审查 Prompt 明确说明：这是业务任务，没有 Git 分支、commit 或 diff，不需要访问文件系统，只依据已提供的证据判断；无法从清单和文本确认的内容应写入风险。

因此远程模式不需要给负责人或独立审查 Agent 挂载业务目录。若未来增加“审查 Agent 直接查看文件”的可选能力，应作为单独能力设计，并另行施加只读权限和文件访问控制。

### 5.4 人工验证与返工

业务模式跳过集成分支、合并、验证分支和部署。全部任务审查通过后直接进入：

```text
status = verifying
phase = human_verification
```

人工验证界面展示每个任务的输出目录和实际交付物清单。人通过 Runner 所在环境查看文件后提交：

- 通过：需求进入 `accepted`。
- 不通过：记录失败项，需求进入返工计划；负责人重新拆分任务，人确认后重新执行、审查并刷新交付物清单。

返工不创建新的 Git 分支。新任务继续使用独立输出目录；同一任务 ID 的返工输出目录保持稳定，实际交付物以最后一次成功执行后的 Runner 扫描结果为准。

## 6. UI 行为

创建/编辑项目组时首先选择：

- 软件开发
- 业务任务

业务模式下：

- 隐藏仓库、远程地址、默认分支、集成分支、worktree 和部署环境配置。
- 显示业务工作目录及说明：“Runner 可访问；作为输入资料，任务输出写入各自输出目录”。
- 开发 Agent 不选择仓库、不填写项目子路径。
- 计划编辑器不显示仓库选择，只选择执行 Agent。
- 任务卡片展示 `outputDir` 和 `deliverablePaths`，不展示分支、commit、diff。
- 人工验证区展示每个任务的交付物路径，而不是验证分支。

软件模式下保持现有 UI 和文案。

## 7. 兼容与迁移

- 历史项目组缺少 `projectType` 时按 `software` 读取。
- 历史任务没有 `deliverablePaths` 时显示为空列表。
- 业务模式新增字段均为可选 JSON 字段，不破坏软件模式序列化。
- MySQL 的 `project_groups.project_type` 使用默认值 `software`，由现有自动迁移补齐。

## 8. 验收标准

1. 可创建只绑定普通目录的业务项目组，保存后无仓库、无部署环境。
2. 业务项目组创建/编辑 UI 不出现 Git 开发概念。
3. 业务计划无需仓库即可生成任务；任务包含 `workDir` 和独立 `outputDir`。
4. 业务任务不调用 Git 创建分支、检查 diff、合并或创建验证分支。
5. Runner 在业务任务完成后扫描输出目录并返回相对交付物路径；嵌套文件被列出，符号链接被忽略。
6. 业务负责人审查和独立审查不接收工作目录，不要求共享文件系统；审查 Prompt 包含实际交付物清单。
7. 业务任务全部审查通过后直接进入人工验证；UI 展示任务输出目录和交付物路径。
8. 人工驳回后进入现有返工计划流程，重新执行后可刷新交付物清单。
9. 软件项目模式的现有测试继续通过。
