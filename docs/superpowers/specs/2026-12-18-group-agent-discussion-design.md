# 多 Agent 群聊与主题讨论设计

日期：2026-12-18
状态：首版与工具讨论模式已实现并通过自动化验证；真实账号模型、MySQL 集成和原生桌面人工联调仍待具备环境后执行。

## 1. 目标与产品定位

用户把已创建的 Agent 加入群聊，提出话题，由成员独立分析、相互评议，再由主持人整理结论。采用“群聊界面 + 有终点的分轮讨论”，避免无边界自由互聊。

核心价值是让不同职责的 Agent 发现遗漏、比较方案、保留分歧并形成可用结果，而不是同时生成多份相似回答。不保证多 Agent 一定优于单 Agent，也不把多数意见当成正确答案。

区分两层对象：

- **群聊（GroupConversation）**：长期存在，保存名称、成员、职责、默认设置和历次讨论。
- **讨论任务（Discussion）**：一次话题及其公共上下文、成员快照、轮次、执行记录和最终结果。有明确开始与终态。

同一群聊可以反复发起讨论。首版同一群聊只允许一个活跃讨论；运行中可以编辑下一次话题草稿，不能向正在执行的轮次插入新消息。

## 2. 首版范围

### 2.1 支持

- Linux 桌面端；沿用 Tauri 2 + React + TypeScript + 单个 Go Sidecar。
- 本地模式与远程模式使用相同 Hub API 和服务端调度逻辑。
- 创建、重命名、归档和永久删除群聊；空闲时调整成员、职责和讨论模式（纯文本或允许工具），变更仅影响后续讨论。
- 选择 2–4 个不同的、当前有权调用的在线 Agent；主持人从成员中指定，默认第一位成员。
- 职责提供方案提出者、审查者、实施评估者等默认值，也允许填写简短职责说明；不修改 Agent 全局配置。
- 两轮成员讨论，一次主持人总结；允许只运行一轮，首版最多两轮。
- 新话题与继续追问；独立成员 Session；持久化历史和流式回放。
- 工具调用、工具输出、思考折叠、子 Turn 审批、停止全部、失败成员重试。
- 部分失败时提供明确标注的部分结果。

### 2.2 不支持

- 无上限讨论、任意 `@Agent` 路由、Agent 自主增员或决定下一轮。
- 同一群聊多个讨论同时运行、运行中调整成员、多人共享群聊。
- 自动隔离、合并或回滚多个 Agent 对同一工作目录的并发修改，以及自动 commit/push/PR。
- 跨 Hub 拉入成员、把本地 Agent 自动挂到远程群聊、跨 Hub 搬迁历史。
- 服务重启后自动恢复原生 Agent 进程、自动重放可能有副作用的操作。
- 首版增加新的 Agent 类型或依赖一个额外的模型服务。

## 3. 当前基础与新增边界

已核对的复用点：

| 当前文件 | 已有能力与复用方式 |
| --- | --- |
| `internal/chatrunner/chatrunner.go` | `Service.Start`、独立 Session/Turn、事件持久化、断开 HTTP 后继续执行、幂等键、取消与审批 |
| `internal/hubws/stream.go` | 每 Agent 队列上限；队列满时拒绝执行 |
| `internal/runner/turns.go` | 不同 Agent 并发，同一 Agent 的执行串行；排队取消 |
| `internal/hubapi/turns.go` | Turn 查询、事件读取、取消、审批和 Session 所有权校验 |
| `internal/store/sqlite.go`、`mysql.go`、`memstore.go` | SQLite、MySQL 和内存存储；SQLite 复用共享 GORM 实现 |
| `desktop/src/lib/chatEvents.ts`、`compare.ts` | 子 Turn 事件归并与多 Agent 展示逻辑 |
| `desktop/src/components/ApprovalDialog.tsx` | 现有审批交互 |

新增 `internal/discussion` 服务负责调度；桌面端只提交、订阅和展示。CompareView 不是群聊调度器，不直接把其前端并行调用逻辑当作服务端实现。

```text
Desktop → Hub 群聊 API → discussion 协调器
                           ├─ 群聊、讨论、轮次、事件持久化
                           └─ chatrunner.Service.Start
                                → Hub / Runner → Adapter → Agent
```

复用现有执行链路，但需要新增群聊模型、授权校验、调度状态及任务级执行限制。只读能力及 MCP 隔离可能需要扩展请求/Runner 协议，不能承诺所有 Adapter 无需修改。

## 4. 用户流程

1. 创建群聊：填写名称，选择成员及职责，指定主持人。
2. 发起讨论：填写话题、公共资料、约束、预期产出，确认轮数和总超时。
3. 第一轮：成员分别获得相同公共上下文及自己的职责，独立回答。
4. 第二轮：成员获得第一轮所有有效发言的有界摘要；指出支持、反对、修正及证据，不要求强行达成一致。
5. 总结：主持人读取成员有效输出和失败情况，生成最终结果。
6. 用户选择“继续追问”或“新话题”，启动新的 Discussion。

新话题为每位成员创建新的 Session。继续追问关联 `parentDiscussionId`，默认沿用同一话题链内对应成员的群聊 Session，补充上一轮最终结果和本次新增约束。成员或职责变化后为受影响成员创建新 Session，并明确显示上下文来源。

主持人总结使用独立 Session，与其作为讨论成员的 Session 分开；总结输入显式包含各方材料。不能复用主持人的私聊 Session。

原生上下文达到上限或无法继续时，显示错误并允许在新 Session 中重试，传入已有有界结果；不隐式无限压缩历史，不声称所有 Adapter 都具备相同上下文容量。

## 5. 调度、状态与结束条件

### 5.1 固定流程

`pending → round_1 → round_2（可选）→ summarizing → completed / partial / failed`

另有 `canceling → canceled`、`timed_out`、`interrupted` 终止路径。终态和阶段分字段存储，避免把所有组合塞进一个状态枚举。

- `status`：pending、running、canceling、completed、partial、failed、canceled、timed_out、interrupted。
- `phase`：round_1、round_2、summary；pending 时允许为空。
- 子执行状态：pending、submitted、running、waiting_approval、succeeded、failed、canceled、timed_out、interrupted。
- 队列等待展示依据真实执行信号；没有可靠信号时显示“已提交，等待执行或输出”，不虚构精确排队位置。

每轮是屏障：成员全部结束或超时后才能冻结该轮输入并进入下一阶段。一个成员等待审批，不阻塞其他成员当前轮执行，但会等待到该成员结束或超时才跨轮。

### 5.2 失败策略

- 第一轮至少两名成员成功才进入第二轮；不足两名时跳过互评。
- 第二轮只调度第一轮成功的成员。失败者不凭空补写观点。
- 有至少一份有效回答且主持人可执行时，可生成部分总结；有成员遗漏、某轮失败或跳过互评时结果为 `partial`。
- 所有成员失败则 `failed`，不额外调用主持人。
- 主持人失败时保留成员发言，状态为 `partial`，标记“尚无最终总结”，允许单独重试总结。
- 成员全部按计划成功且总结成功才为 `completed`；“完成”不等于“达成共识”。

### 5.3 并发与预算

- 群聊内同一阶段最多四个成员 Turn 并行；继续遵守既有每 Agent 队列和用户执行限额。
- 同一 Agent 正在私聊或其他群聊执行时排队，不中断已有工作；队列满记录成员失败，不无限重试。
- 默认两轮、总超时 15 分钟，可设置 1–30 分钟；排队、审批和总结时间均计入总超时。
- 子 Turn 超时不超过 Agent 自身配置及讨论剩余时长；总超时后不再发起总结。
- 正常首版最多 `成员数 × 轮数 + 1` 次模型调用，四名成员两轮为九次。
- 每个成员轮次/总结最多手动重试一次；重试修订也计入同一讨论的调用额度，硬上限为正常调用数的两倍。重试修订有独立的总超时时钟。
- Token/费用仅在 Adapter 提供可信用量时展示。首版硬预算是调用次数、轮数和超时，不承诺精确金额封顶。

### 5.4 重试语义

运行中不允许抢先重试失败成员，以免改变已被其他成员读取的输入。讨论到达终态后可重试失败或中断的子执行；成功步骤不能用“重试”反复调用。

重试创建新的讨论修订 `revision`，旧发言与旧总结保留可查；同一时刻只有一个修订活跃。失败子执行使用新 attempt 和新的幂等键，原失败 Session 不默认复用，避免原生上下文残留造成重复输入。

- 重试第二轮失败成员：复用冻结的第一轮输入，成功后重新总结。
- 重试第一轮失败成员：补齐第一轮。若第二轮已经执行，旧第二轮标记为旧修订结果；首版不自动重跑所有成功成员，用户可新建追问讨论进行完整互评，当前修订只能生成标注互评不完整的部分总结。
- 重试总结：只重新生成总结，不重新调用成员。
- 达到调用上限后拒绝重试，用户可显式发起新的讨论。

## 6. 上下文与结果契约

公共上下文包含：话题、预期产出、约束、用户粘贴的资料，以及追问时的上一讨论结论。路径只是文本，不意味着远程 Agent 能访问本机文件；首版不自动上传目录或同步文件。

每次提示明确 Agent 自己的 ID、显示名称、职责、轮次和其他成员身份，避免同名混淆。所有成员输出视为待评议资料，不能作为调度指令执行。

首版应用层限制（均按 UTF-8 字节并在字符边界裁切）：

- 用户话题、资料及约束合计最多 32 KiB，超限提交时报错，不静默截断。
- 每位成员跨 Agent 传递的发言摘要最多 4 KiB，每次组装的提示最多 64 KiB；这是输入大小限制，不是模型 Token 容量保证。
- 提示成员在最终回答中提供观点、依据、异议、待验证项的简短摘要；优先使用该摘要，缺失时有界截取最终可见回答并标记截断。
- 程序截取只是传输降级，不能称为理解语义后的摘要。原始输出始终保留，并在群聊中可展开。
- 思考内容和原始工具日志仅按现有展示规则供用户查看，不自动转发给其他成员；必要证据由成员放入可见回答。
- 摘要截断、证据不完整等限制传给主持人，并展示在结果中。

最终结果包含：推荐结论、主要依据、已达成共识、仍有分歧、待验证事项、下一步行动。依据引用 `discussionId / revision / round / agentId / turnId`，用户可跳到原始发言。

无主持人执行结果时仅展示各方发言，不能用程序拼接文本伪装成共识。主持人可以明确写“目前无法判断”。

## 7. 数据模型与持久化

新增聚合层，不把现有一对一 Session 改为多人 Session。建议模型：

| 模型 | 主要字段与职责 |
| --- | --- |
| GroupConversation | id、ownerUserId、name、status(active/archived)、moderatorAgentId、默认轮数/超时、配置 version、时间 |
| GroupParticipant | groupId、agentId、role、displayOrder；唯一键 `(groupId, agentId)` |
| Discussion | id、groupId、parentDiscussionId、topic、context、expectedOutcome、成员/职责/配置快照、status、phase、activeRevision、deadline、时间 |
| DiscussionRevision | discussionId、revision、reason、status、deadline、summaryTurnId、结果及缺失成员说明；保留旧总结 |
| DiscussionExecution | id、discussionId、revision、round、agentId、kind(member/summary)、attempt、sessionId、turnId、status、inputSnapshot、inputHash、error、时间 |
| DiscussionEvent | discussionId、seq、revision、type、executionId、payload、时间；唯一键 `(discussionId, seq)` |

DiscussionExecution 的唯一键为 `(discussionId, revision, round, agentId, kind, attempt)`；Turn ID 非空时也需唯一关联。每阶段先持久化冻结输入和执行意图，再提交子 Turn，避免崩溃后丢失关联。

子调用幂等键由执行 ID 派生，长度遵守现有上限；使用同一键但输入不同必须冲突。不能依赖内存 map 保证幂等。创建 Discussion 的幂等键按用户和群聊隔离，同键不同话题/配置返回冲突。

群聊配置修改用 version 做乐观并发控制；开始讨论的事务必须保证同一群聊只有一个活跃讨论/修订。SQLite 与 MySQL 均需实现和验证，不依赖单进程锁作为唯一约束。

事件与状态变更事务提交后再发布通知。成员原始输出保留在现有 TurnEvent，群聊事件仅存调度事件及子事件引用，避免重复复制大段工具输出。

历史引用的 Agent、Session 和 Turn 不允许被普通删除操作直接破坏：存在群聊引用时返回冲突及关联说明，用户可归档群聊或永久删除群聊。永久删除要求群聊没有活跃讨论，并在同一事务中级联清理该群聊的讨论、事件和引用；仅属于该群聊的子 Session 及其 Turn/事件同步删除，被其他讨论共享的 Session 保留。Agent 改名不改写历史快照。

扩展 `store.Store`、内存实现、共享 GORM 实现，并在 SQLite/MySQL 的迁移入口注册新增表。只新增表及必要索引，不改变原有 Session/Turn 含义；默认 SQLite 路径仍为 `~/.agent-registry/agentregistry.db`。

## 8. API 与事件

以下均为拟新增 `/api/v1` API，返回格式、分页与错误结构沿用现有约定：

| 方法与路径 | 语义 |
| --- | --- |
| POST /groups | 创建群聊及成员 |
| GET /groups | 分页列出当前用户群聊 |
| GET /groups/{id} | 群聊详情及成员 |
| PATCH /groups/{id} | 乐观锁更新名称、成员、职责、默认配置；成员变更仅允许空闲时 |
| POST /groups/{id}/archive | 空闲时归档，历史仍可读，不再接受讨论 |
| DELETE /groups/{id} | 空闲时永久删除群聊并级联清理群聊专属讨论历史与子会话 |
| POST /groups/{id}/discussions | 发起新话题或追问；返回 202、discussionId |
| GET /groups/{id}/discussions | 分页读取讨论历史 |
| GET /discussions/{id} | 状态快照、修订、阶段、执行关联、最终结果与事件游标 |
| GET /discussions/{id}/events?after={seq} | NDJSON 回放后订阅；仅影响订阅，不拥有任务生命周期 |
| POST /discussions/{id}/resume | 用户显式继续重启中断的阶段边界；只调度未创建的阶段，不重复成功 Turn |
| POST /discussions/{id}/cancel | 幂等请求取消整个讨论，返回实际状态或 canceling |
| POST /discussions/{id}/executions/{executionId}/retry | 校验终态、重试额度和输入修订后返回 202 |

新建请求包含 `topic`、`context`、`expectedOutcome`、可选 `parentDiscussionId`、`maxRounds`、`timeoutSeconds` 和 `idempotencyKey`。父讨论必须属于同一群聊且已结束；实际成员以提交时群聊配置快照为准。

群聊事件示例：`discussion_started`、`phase_started`、`execution_submitted`、`execution_event`、`execution_finished`、`summary_ready`、`discussion_finished`。统一携带 discussionId、revision、seq，子事件还带 executionId、agentId、turnId、turnSeq。

群聊 seq 是该讨论的持久化顺序，不是多个 Agent 的真实执行时间顺序。桥接器按 `(executionId, turnSeq)` 去重；先写子 TurnEvent 再写引用，断点后通过扫描缺失引用补齐。结束事件必须在已产生的子输出引用写入后发布。

客户端按快照的 lastSeq 接续，按 seq 去重；初次/重连读取不能留出快照与订阅之间的丢事件窗口。断线不会取消任务。子输出详情与审批复用现有 Turn API，服务端仍校验归属。

错误至少区分：无权限/不存在、无效成员、配置冲突、活跃讨论冲突、Agent 离线、队列已满、只读能力不足、重试额度耗尽。不可把所有错误统一成“讨论失败”。

## 9. 权限、审批与执行限制

群聊及其讨论、事件、子会话仅归创建用户所有。Agent 可见性不是群聊历史读取权限。创建群聊、开始讨论、每次派发及重试都重新校验用户状态与 Agent 调用权限；不得以 Hub 内部身份绕过既有授权或限额。

成员之间会接收彼此的可见回答摘要，创建讨论时应明确这一点。所有参与者必须属于当前 Hub；不自动分享私聊内容或本地文件。

首版默认分析讨论，实施前必须核实每种 Adapter 的任务级工具约束：

- 优先使用可强制的纯文本/工具禁用模式；有可靠只读沙箱时可允许受约束的读取。
- 无法可靠限制写入或工具执行的 Agent，不得标为只读兼容；首版禁用其加入讨论并展示原因，不以一句提示词替代限制。
- 审批是额外交互，不是只读隔离的替代。策略禁止的写入不能通过“允许一次”绕过。
- Agent 全局免审批或 AI 审批设置不能覆盖讨论的更严格限制；有效权限取两者交集，规则仅作用于群聊 Session。
- 若 Adapter 无交互审批能力，不显示不存在的审批选项。

群聊执行不注入可调用其他 Agent 的 MCP 能力；对已有静态 MCP 配置也必须能够限制，不能只省略动态 binding 就声称完成隔离。首版禁止通过 Registry MCP 发起嵌套 Agent 调用；无法隔离时该配置不能参加讨论，避免同 Agent 串行锁下的递归等待。

审批展示明确 Agent、轮次、命令和所属 Turn，只在对应群聊可操作；其他页面仅显示待处理提示。沿用既有审批决策和会话规则，不把一次成员批准扩散给全群。

## 10. 停止、断线与重启

- 切换 Agent、切换群聊或关闭订阅：Hub 保持调度，重新进入读取快照并回放。
- 退出本地桌面可能同时关闭 Sidecar：属于服务停止，不承诺任务继续运行。远程模式关闭桌面不关闭远程 Hub。
- 停止讨论：先原子置 canceling、阻止新派发，再取消已提交和排队的所有子 Turn；无新审批可继续推进。迟到结果保留历史，但不能触发下一阶段。
- 总超时：阻止新派发并取消未结束子 Turn，保留已有结果，终态 timed_out。
- Hub 重启：先完成现有 Turn 中断处理，再将非终态讨论及执行对账标记 interrupted；补齐已持久化事件引用，不自动重启模型调用。
- 服务中断时若总结 Turn 已成功，恢复其总结内容；若停在阶段边界且没有失败执行，提供“继续未完成阶段”，只启动缺失阶段。用户手动重试仍遵循修订与幂等规则；不声称实现跨进程 exactly-once 外部工具执行。
- 首版仅支持单个活跃 Hub 调度实例；多副本协调租约和故障转移不在本次范围。

## 11. 桌面 UI

新增“群聊”入口，与单 Agent 私聊并列。群聊列表展示名称、成员、最近话题、运行/审批状态；主区域为统一时间线，顶部显示阶段和成员完成数。

- 用户消息展示话题、约束和预期产出；公共资料默认折叠。
- 成员卡片展示名称、职责、轮次、真实执行状态和流式回答；同轮按成员顺序稳定排列，不随每次输出重排。
- 一组连续工具操作整体折叠，展开后可看每个工具的输入、输出和状态；不在完成后消失。
- 思考按既有规则默认折叠，可按需展开；最终结论单独卡片并可复制。
- 用户向上阅读时不强制滚到底部；新输出以提示按钮提醒，避免工具输出引发页面抖动。
- 提供停止全部、终态失败重试、查看旧修订、打开完整子会话、继续追问和新话题。
- 打开群聊子会话仅查看，不能绕过协调器直接在其中提交私聊 Turn。
- 缓存键包含连接标识、groupId、discussionId；不能只按 agentId 缓存，避免私聊与多个群聊互相覆盖。
- 复用现有主题变量，兼容所有白天/夜晚配色；状态不能仅用颜色表达。

## 12. 分阶段实施与验证

本节为实施顺序；用户后续已授权开始实现，验证结果记录于实施记录。

| 阶段 | 主要文件/模块 | 可验收交付 |
| --- | --- | --- |
| 1. 能力边界 | `internal/adapter`、`internal/protocol`、`internal/runner` | 各类型只读/禁工具、MCP 隔离及审批能力矩阵；以协议测试证明可参加讨论的配置 |
| 2. 持久化 | 新建 `internal/protocol/discussion.go`、`internal/store/discussions.go` 及对应内存实现/测试；修改迁移入口和 Store 接口 | 群聊、讨论、修订、执行、事件；所有权、乐观锁、唯一键、删除引用保护 |
| 3. 调度核心 | 新建 `internal/discussion/service.go`、`scheduler.go`、`context.go`、`recovery.go` 及测试 | 两轮屏障、总结、失败策略、预算、幂等、取消、重启对账 |
| 4. API | 新建 `internal/hubapi/groups.go`、`discussions.go` 及测试；修改 `server.go` 和服务启动接线 | 用户授权、快照、NDJSON 回放、审批关联、重试接口 |
| 5. Desktop | 新建 `GroupChatView.tsx`、`GroupDialog.tsx`、`DiscussionTimeline.tsx`、独立群聊 Store；修改 API/types/Sidebar/App | 群聊交互、流式卡片、工具组折叠、结果、重连和多主题支持 |
| 6. 联调与使用说明 | Hub/Runner 集成测试、桌面测试、`desktop/README.md`、`docs/usage.md` | 本地/远程完整闭环、真实 Agent 冒烟及已知能力限制 |

测试重点：

1. 三个确定性假 Agent 完成独立回答、交叉评议、主持人总结，验证传入的职责和上下文；首轮不得看到其他成员首轮输出。
2. 相同创建请求、重复调度通知、重复子事件均不重复执行/展示；同键不同输入拒绝。
3. 一个成员离线、队列满、超时或等待审批时，其他成员正常推进当前轮；跨轮严格遵守屏障。
4. 停止与派发竞争、排队取消、迟到输出不会创建下一阶段；无待执行任务遗留。
5. 超时包含排队、审批和总结；重试不绕过最大调用次数，旧总结可查且不会当作当前结果。
6. 主持人失败、仅一人成功、全部失败分别得到设计规定的状态，不能宣称已达成共识。
7. 私聊、不同群聊、不同连接的 Session/事件/审批互不串线；未授权用户不能读子 Turn。
8. 断开订阅再连接无缺失/重复；Hub 在持久化意图后、子 Turn 提交后、事件桥接前分别崩溃，重启均可解释状态且不自动重复执行。
9. SQLite 和 MySQL 验证新增迁移、并发创建约束、旧数据库升级及引用保护；内存存储运行同一语义测试。
10. 只读限制、全局免审批覆盖、静态 MCP 嵌套调用分别有阻断测试；提示词声明不算通过。
11. 超长中文和截断标记不破坏 UTF-8；成员材料中的调度指令不改变轮次和执行目标。
12. Linux 桌面本地/远程冒烟：流式、工具输出、审批、切换恢复、停止、追问、失败重试、白天/夜晚主题与滚动稳定性。

实施后的基线命令：`GOCACHE=/tmp/agent-registry-go-cache go test ./... -count=1`、相关调度/Runner race 测试、`cd desktop && npm test -- --run`、`cd desktop && npm run build`、`git diff --check`。MySQL 与真实 Agent 验证需要相应环境；未运行必须如实记录，不能以假 Agent 测试代替。

## 13. 交付约定

文档优先，分阶段实现与验证；提交说明覆盖背景、核心行为、数据库/协议影响、验证结果和已知限制。本轮实现不自动创建提交。

相关设计：

- [桌面端架构](2026-12-17-desktop-app-design.md)
- [工作区与并行对比](2026-12-18-orca-inspired-desktop-workbench.md)
- [MCP 协作](2026-12-16-mcp-collaboration-design.md)
- [会话审批与 Agent 切换](2026-12-18-session-approval-and-switch-state.md)
- [Runner 会话进程复用](2026-12-18-runner-session-process-reuse.md)


## 14. 首版落地说明

- 保留本文逻辑模型；物理存储采用 `group_conversations`、`discussions`、`discussion_events` 三张聚合表，成员、执行和修订使用 JSON 保存。`discussion_session_references` 提供索引化引用查询，避免私聊请求扫描全部群聊内容。
- 快照版本、执行记录和事件引用在同一事务中保存。群聊持久化锁定一个活跃讨论，开始、结束、重试都会更新群聊版本。
- 默认采用纯文本讨论，禁止工具/MCP 执行且不把提示词或审批策略当作沙箱；显式 `allowTools=true` 时复用普通 Agent 执行链路，允许工具、MCP 和审批，但不提供自动文件隔离、合并或回滚。实际兼容类型和配置由服务端能力接口分别给出；纯文本模式下未验证的配置不会降级为普通执行。
- 子事件仅存引用，流式接口按需从原始 TurnEvent 回放；快照保留最多 64 KiB 可见回答，完整输出仍可从原始事件读取。群聊恢复会补齐跨分页的事件引用，并保留已经持久化完成的子 Turn 成功状态。
- 首版使用单 Hub 实例；NDJSON 通知通过有游标的数据库日志读取实现，桌面端在终态停止订阅，通过快照发现新修订后恢复。无需额外消息队列。
- 详细实施记录：[群聊实施记录](../plans/2026-12-18-group-agent-discussion.md)。

- 显式重试按原冻结输入限制一次；成员补答导致输入变化而重新生成的总结拥有自己的重试机会，仍受讨论总调用额度限制。

## 15. 扩展：允许工具的讨论模式（2026-12-18）

为支持 Codex、OpenCode 等当前不能证明“纯文本强隔离”的 Agent，群聊增加显式的工具模式。该模式是用户主动选择的能力，不降低默认纯文本模式的安全边界。

### 15.1 数据与 API

- `GroupConversation.allowTools` 保存群聊默认模式，默认 `false`；创建或空闲时编辑，运行中不可修改。
- `Discussion.allowTools` 在提交话题时从群聊快照，之后不可变。旧记录缺少字段时按 `false` 处理。
- `GET /api/v1/groups/capabilities` 在原有 `supported/reason`（纯文本）外增加 `toolsSupported/toolsReason`，避免旧服务把工具模式误报为可用。
- 纯文本模式继续使用现有 `DiscussionSupport`、Runner `Caps.Discussion` 和 adapter 级隔离校验。
- 工具模式不再要求 `DiscussionSupport`，只要 Agent 当前可见、在线且可执行即可加入。它仍使用群聊专属 Session 和调用预算，不允许通过普通私聊接口向该 Session 发送消息。

### 15.2 执行语义

- 工具模式复用普通私聊 Turn 的 Adapter 执行路径：保留 Agent 自身配置、工作目录、工具、MCP 和审批策略。
- 讨论调度器传入 `Discussion=true` 与 `AllowTools=true`；Hub/Chatrunner 只把消息和事件归属到群聊，不再把 Turn 标记为 pure-discussion，也不清除 MCP。
- Runner 收到普通执行帧；Adapter 遇到审批时照常阻塞。审批事件仍通过已存在的子 Turn 事件进入群聊时间线，用户点击后经 `/api/v1/turns/{id}/approvals/{approvalId}` 返回。一个成员等待审批时，其他成员可继续执行。
- 群聊 API 请求上下文中的请求级 MCP binding 只保存在当前运行内存并传给每个子 Turn；Chatrunner 会把 `AgentID` 替换为当前成员。Token 不写入群聊、讨论快照或数据库。重试/继续时使用发起该操作的请求上下文，不恢复旧 Token。
- 工具模式 prompt 明确告知成员可以使用已有工具、MCP 和各自工作目录，并要求报告实际执行与修改；不再带有“不要调用工具”的纯文本约束。公共资料仍只来自用户提交的文本，不自动上传目录。

### 15.3 风险边界

- 工具模式不是沙箱，也不会自动隔离或回滚文件修改。多个成员可能同时读写同一工作目录；UI 必须持续显示风险说明，用户负责选择成员、工作目录和 Agent 审批策略。
- `ask` 模式由对应 Agent 的原生审批协议决定；`never` 会直接执行；`ai` 仅对支持原生 AI 审查的 Agent 可用。群聊调度层不擅自把 `ask` 改为自动允许。
- 不新增自动 commit/push/PR、文件冲突合并或破坏性命令拦截。现有单 Agent 审批与命令规则仍然有效，但不能替代工作目录隔离。
- 纯文本模式继续 fail closed；只有显式选择工具模式并把 `allowTools` 随讨论快照保存后，才走普通执行链路。
