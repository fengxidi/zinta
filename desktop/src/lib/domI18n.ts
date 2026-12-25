import type { Locale } from './i18n'

const EN: Record<string, string> = {
  // Global navigation and shell
  '切换 Agent': 'Switch Agent',
  '切换会话': 'Switch session',
  '删除当前会话': 'Delete current session',
  '当前 Agent 未配置工作目录，无法打开文件与终端': 'The current Agent has no workspace configured; files and terminal are unavailable',
  '工作区菜单': 'Workspace menu',
  '工作区菜单：文件目录、文件变更、终端': 'Workspace menu: files, changes, terminal',
  '隐藏侧边栏': 'Hide sidebar',
  '显示侧边栏': 'Show sidebar',
  '收起侧边栏': 'Collapse sidebar',
  '展开侧边栏': 'Expand sidebar',
  '调整侧边栏宽度': 'Resize sidebar',
  '调整右侧面板宽度': 'Resize side panel',
  '调整终端高度': 'Resize terminal',
  '调整变更文件栏宽度': 'Resize changes panel',
  '调整项目目录栏宽度': 'Resize project explorer',
  '拖动调整宽度，双击收起': 'Drag to resize, double-click to collapse',
  '侧边栏': 'Sidebar',
  '窗口宽度不足，侧边栏不可用': 'Sidebar unavailable at this window width',
  '窗口宽度不足，无法展开侧边栏': 'Sidebar cannot be expanded at this window width',
  '窗口宽度不足，项目栏已自动收起': 'Project panel collapsed automatically at this window width',
  '关闭': 'Close',
  '取消': 'Cancel',
  '确认': 'Confirm',
  '确认删除': 'Confirm deletion',
  '保存': 'Save',
  '保存修改': 'Save changes',
  '保存并应用': 'Save and apply',
  '删除': 'Delete',
  '删除配色': 'Delete theme',
  '删除自定义配色': 'Delete custom theme',
  '删除 API Key': 'Delete API Key',
  '删除连接': 'Delete connection',
  '删除远程连接': 'Delete remote connection',
  '删除本地会话': 'Delete local session',
  '删除会话': 'Delete session',
  '删除群聊': 'Delete group',
  '删除项目组': 'Delete project group',
  '编辑': 'Edit',
  '编辑 Agent': 'Edit Agent',
  '编辑自定义配色': 'Edit custom theme',
  '新建配色': 'New theme',
  '创建第一套配色': 'Create first theme',
  '还没有自定义配色': 'No custom themes yet',
  '自由配色': 'Custom theme',
  '配置页面底色、面板色、文字色和强调色，可以保存多套并自行命名。': 'Customize background, surface, text, and accent colors. You can save and name multiple themes.',
  '创建一套自己的主题，会自动适配日间或夜间模式，并出现在顶栏快速切换中。': 'Create a theme that adapts to light or dark mode and appears in the top bar switcher.',
  '配置页面底色、面板、文字和强调色，其余界面颜色会自动适配。': 'Configure background, surface, text, and accent colors; the rest adapts automatically.',
  '配色名称': 'Theme name',
  '格式应为 #RRGGBB': 'Expected format: #RRGGBB',
  '请填写完整的颜色值，例如 #2F7DE1。': 'Enter a full color value such as #2F7DE1.',
  '删除后无法恢复；如果当前正在使用，将切回暖石墨主题。': 'This cannot be undone. If active, the theme switches to Graphite.',
  '页面底色': 'Background',
  '面板颜色': 'Surface',
  '标题与正文文字': 'Text',
  '按钮文字': 'Button text',
  '按钮、选中态与焦点': 'Buttons, selection, and focus',
  '实时预览': 'Live preview',
  '示例面板': 'Sample panel',
  '对比度良好': 'Good contrast',
  '自动日间': 'Auto light',
  '自动夜间': 'Auto dark',
  '按底色亮度判断为日间模式': 'Light mode based on background luminance',
  '按底色亮度判断为夜间模式': 'Dark mode based on background luminance',
  '恢复默认颜色': 'Restore defaults',
  '创建并应用': 'Create and apply',
  '使用中': 'In use',
  '使用该 Key 的客户端将立即无法继续访问，此操作不可撤销。': 'Clients using this key will lose access immediately. This cannot be undone.',

  // Theme names and descriptions
  '暖石墨': 'Graphite',
  '深海蓝': 'Midnight',
  '暮光紫': 'Plum',
  '落日丁香': 'Dusk',
  '曜石电紫': 'Obsidian',
  '荧光墨黑': 'Neon',
  '生物电蓝': 'Electro',
  '暖纸白': 'Paper',
  '雾海蓝': 'Mist',
  '砂岩橙': 'Clay',
  '芝士奶黄': 'Cheese',
  '纸白绯红': 'Crimson',
  '椒芽皇家': 'Pepper',
  '元气草木': 'Sprout',
  '羊皮抹茶': 'Parchment',
  '杏沙克莱因': 'Klein',
  '暖灰层级与琥珀强调色，适合长时间使用。': 'Warm neutral layers with an amber accent for long sessions.',
  '深蓝灰背景与冷色强调，适合低光环境。': 'Deep blue-gray surfaces with a cool accent for low-light use.',
  '深紫灰背景与低饱和强调，适合专注工作。': 'Deep purple-gray surfaces with a muted accent for focused work.',
  '深暖灰背景与橙色强调，保持清晰层级。': 'Warm dark surfaces with an orange accent and clear hierarchy.',
  '近黑背景与紫色强调，适合高对比显示。': 'Near-black surfaces with a purple accent for high-contrast displays.',
  '高对比深色主题，适合需要明确选中状态的环境。': 'High-contrast dark theme with unmistakable selection states.',
  '深蓝黑背景与蓝色强调，适合数据界面。': 'Dark blue surfaces with a blue accent for data-heavy views.',
  '暖白背景与深色文字，适合明亮环境。': 'Warm white surfaces with dark text for bright environments.',
  '冷白背景与蓝色强调，适合信息密集页面。': 'Cool white surfaces with a blue accent for dense pages.',
  '浅砂背景与陶土色强调，适合长时间阅读。': 'Sand surfaces with a terracotta accent for extended reading.',
  '浅黄背景与绿色强调，适合高亮环境。': 'Pale yellow surfaces with a green accent for bright environments.',
  '浅灰背景与红色强调，适合需要明确状态提示的界面。': 'Light gray surfaces with a red accent for clear status signaling.',
  '浅黄背景与蓝色强调，适合高亮环境。': 'Pale yellow surfaces with a blue accent for bright environments.',
  '浅绿背景与深绿强调，适合日间办公。': 'Pale green surfaces with a deep green accent for daytime work.',
  '米色背景与深绿强调，适合文档和阅读场景。': 'Beige surfaces with a deep green accent for documents and reading.',
  '砂色背景与蓝色强调，适合演示和展示环境。': 'Sand surfaces with a blue accent for presentations.',

  // Chat
  '会话': 'Sessions',
  '新会话': 'New Session',
  '新建会话': 'New Session',
  '文件': 'Files',
  '变更': 'Changes',
  '个会话': ' sessions',
  '轮': ' turns',
  '轮 ·': ' turns ·',
  '已关闭': 'Closed',
  '生成中': 'Generating',
  '进行中': 'In progress',
  '正在等待你的决定': 'Waiting for your decision',
  '审批记录 ·': 'Approval history ·',
  '工具操作 ·': 'Tool activity ·',
  '思考过程': 'Thinking',
  '本会话允许': 'Allow for this session',
  '会话内允许': 'Allowed for session',
  '拒绝': 'Decline',
  '允许一次': 'Allow once',
  '允许': 'Allow',
  '正在把审批结果发送给 Agent…': 'Sending decision to Agent…',
  'Agent 请求审批': 'Agent approval request',
  'Agent 正在等待你的决定': 'Agent is waiting for your decision',
  'Agent 已暂停执行，审批后才会继续当前操作。': 'The Agent is paused and will continue after approval.',
  'Agent 正在执行敏感操作，请确认后继续。': 'The Agent is about to perform a sensitive operation. Confirm to continue.',
  '操作详情': 'Operation details',
  '工具调用': 'Tool call',
  '额外权限': 'Additional permissions',
  '文件修改': 'File change',
  '命令执行': 'Command execution',
  '权限请求': 'Permission request',
  '命令': 'Command',
  '工具': 'Tool',
  '复制': 'Copy',
  '重试模型': 'Retry models',
  '权限更新失败': 'Permission update failed',
  '模型保存失败': 'Model save failed',
  '推理强度保存失败': 'Reasoning effort save failed',
  '附件添加失败': 'Attachment failed',
  '默认模型': 'Default model',

  // Chat attributes
  'Enter 发送，Shift+Enter 换行': 'Enter to send, Shift+Enter for a new line',
  '添加图片或文件': 'Add images or files',
  '权限模式：请求批准': 'Permission: Ask for approval',
  '权限模式：替我批准': 'Permission: Auto-approve',
  '权限模式：完全访问': 'Permission: Full access',
  '模型：默认模型': 'Model: Default model',
  '选择模型和推理强度': 'Select model and reasoning effort',
  '删除会话 检查发布流程中的签名步骤': 'Delete session 检查发布流程中的签名步骤',
  '关闭终端': 'Close terminal',
  '清空终端视图': 'Clear terminal view',
  '复制选中的终端文本': 'Copy selected terminal text',
  '终端': 'Terminal',

  // Quick start and Agent editor
  '快捷启动本地 Agent': 'Quick Start Local Agent',
  '快捷启动 Agent': 'Quick Start Agent',
  '本地服务会自动注册 Agent、触发 Runner reconcile，并在上线后打开对话。': 'The local service registers the Agent, reconciles the Runner, and opens chat once it is ready.',
  'Agent 类型': 'Agent type',
  '使用 Claude Code 双向 stream-json，支持原生工具审批。': 'Uses Claude Code bidirectional stream-json with native tool approvals.',
  '使用 Codex app-server 双向协议，支持真实审批与自动审查。': 'Uses Codex app-server with native approvals and auto review.',
  '请求批准时走 ACP，完全访问时使用 JSON 事件流。': 'Uses ACP for approval requests and JSON event streaming for full access.',
  '使用 Pi CLI 的 JSON 事件流。': 'Uses the Pi CLI JSON event stream.',
  '通过 OMP 原生 ACP 入口连接，支持真实审批、会话续接和 Registry MCP。': 'Connects through OMP native ACP with approvals, session resume, and Registry MCP.',
  '启动任意 ACP（Agent Client Protocol）兼容 Agent。': 'Launch any Agent compatible with ACP (Agent Client Protocol).',
  'Agent 名称': 'Agent name',
  '支持中文和任意字符，最多 64 个字符。': 'Supports Chinese and any characters, up to 64 characters.',
  '可见性': 'Visibility',
  '描述': 'Description',
  '工作目录': 'Working directory',
  '选择目录': 'Choose folder',
  '运行配置': 'Runtime configuration',
  '默认': 'Default',
  '低': 'Low',
  '中': 'Medium',
  '高': 'High',
  '最高': 'Highest',
  '工具审批策略': 'Tool approval policy',
  '请求批准（推荐）': 'Ask for approval (recommended)',
  'AI 协助批准（Codex / Claude）': 'AI-assisted approval (Codex / Claude)',
  'AI 协助批准': 'AI-assisted approval',
  '完全访问（不需要审批）': 'Full access (no approval)',
  'Agent 执行敏感命令或修改文件前，会暂停并等待桌面端中的审批决定。': 'The Agent pauses before sensitive commands or file changes and waits for approval in the desktop app.',
  '额外参数': 'Extra arguments',
  '自动管理': 'Automatic',
  '本地 Sidecar 已自动生成并保存 Runner Key，无需填写。': 'The local Sidecar generated and saved a Runner Key automatically.',
  '检测并启动 Agent': 'Check and start Agent',
  '检测并启动中…': 'Checking and starting…',
  '手工填写': 'Enter manually',
  '自动生成 / 复用': 'Auto-generate / reuse',
  '保存到当前远程连接': 'Save to current remote connection',
  '创建 Agent 时会自动启动本地 Runner Sidecar，并把 Agent 挂到远程 Hub。': 'Creating the Agent starts the local Runner Sidecar and attaches it to the remote Hub.',
  '当前连接没有 Runner Key；创建 Agent 时会通过 POST /api/v1/api-keys 自动签发并保存。': 'No Runner Key on this connection. Creating the Agent will issue and save one through POST /api/v1/api-keys.',
  '将复用当前远程连接中保存的 Runner Key。': 'The Runner Key saved for the current remote connection will be reused.',
  '使用 Agent 默认模型': 'Use Agent default model',
  '使用适配器默认值': 'Use adapter default',
  '使用 Agent 原生 AI 审查：Codex 使用 auto review，Claude Code 使用 auto。': 'Use native Agent AI review: Codex uses auto review, Claude Code uses auto.',
  'ACP 将使用下方审批策略处理原生 session/request_permission。': 'ACP uses the approval policy below for native session/request_permission requests.',
  'Runner 启动后会自动读取当前 Agent 配置中的可选模型。': 'The Runner reads available models from the current Agent configuration after startup.',
  'Runner 未返回模型列表，可手工填写。': 'The Runner returned no model list. Enter a model manually.',
  'Runner 未就绪，可手工填写模型。': 'The Runner is not ready. Enter a model manually.',
  'Pi 当前不支持交互权限请求，只能使用完全访问模式。': 'Pi does not support interactive permission requests; full access is required.',
  'Pi 当前没有可用的交互审批协议，请选择“不需要审批”。': 'Pi has no interactive approval protocol. Choose “No approval required”.',
  'ACP Agent 必须填写 binary。': 'An ACP Agent requires a binary.',
  '策略上限必须是非负整数。': 'Policy limits must be non-negative integers.',
  '0 表示不限制。': '0 means unlimited.',
  '0 表示使用适配器默认超时。': '0 uses the adapter default timeout.',
  '请填写 Agent 名称。': 'Enter an agent name.',
  'Agent 名称不能超过 64 个字符。': 'Agent names cannot exceed 64 characters.',
  '请补全新建 Agent 的配置。': 'Complete the new Agent configuration.',
  '请通过 Runner 查看任务输出目录中的交付物': 'View deliverables in the task output directory through Runner',
  '这个 Agent 负责什么？': 'What does this Agent handle?',
  '每行一个参数，或 JSON 数组\n例如：["acp"]': 'One argument per line, or a JSON array\ne.g. ["acp"]',
  '请输入新分支名。': 'Enter a new branch name.',
  '请先填写统一工作目录或该 Agent 的工作目录。': 'Enter the shared working directory or this Agent’s working directory.',
  '请先填写项目统一工作目录。': 'Enter the project working directory first.',

  // Settings
  '本地对话存储': 'Local conversation storage',
  '本地对话存储方式': 'Local conversation storage mode',
  '不写 SQLite，仅本地会话': 'Memory only (no SQLite)',
  '仅内存 / Agent 原生历史': 'Memory / Agent native history',
  '本地模式仅监听 127.0.0.1；凭证保存在应用数据目录的 0600 文件中。': 'Local mode listens only on 127.0.0.1. Credentials are stored in a 0600 file in the app data directory.',
  '是否将本地对话写入 SQLite': 'Persist local conversations in SQLite',
  '管理 API Keys': 'Manage API Keys',
  '管理 Key': 'Manage Key',
  '创建 API Key': 'Create API Key',
  '创建 Key': 'Create Key',
  '名称': 'Name',
  '用途': 'Scope',
  '用户 API Key': 'User API Key',
  'Runner API Key': 'Runner API Key',
  '创建时间': 'Created',
  '最后使用': 'Last used',
  '还没有 API Key。': 'No API Keys yet.',
  'Sidecar 日志': 'Sidecar logs',
  '最近': 'Recent',
  '行': ' lines',
  '连接远程 Hub': 'Connect to Remote Hub',
  '新增远程连接': 'Add Remote Connection',
  '连接名称': 'Connection name',
  'Hub 地址': 'Hub URL',
  '重新连接': 'Reconnect',
  '验证并连接': 'Verify and connect',
  '验证并连接…': 'Verifying and connecting…',
  '使用 Hub 用户 API Token 验证连接。凭据保存在本机 0600 配置文件中。': 'Authenticate with a Hub user API token. Credentials are stored in a local 0600 file.',
  'Token 必须具有普通用户权限。无需提前填写 Runner Key，快捷启动 Agent 时会自动签发或允许手工填写。': 'The token must belong to a regular user. No Runner Key is needed in advance; it is issued automatically or entered manually when quick-starting an Agent.',
  '已保存的远程连接': 'Saved Remote Connections',
  '见活动远程配置': 'See active remote profile',
  '尚未保存 Runner Key': 'Runner Key not saved',
  '仅删除本机保存的连接配置，不会修改远程 Hub 或已创建的 Agent。': 'Deletes only the local profile. The remote Hub and existing Agents are not changed.',
  '设置分类': 'Settings categories',
  '当前运行状态': 'Runtime Status',
  '当前模式': 'Current mode',
  '内置本地服务': 'Local Sidecar',
  '远程 Hub': 'Remote Hub',
  'Runner 控制通道': 'Runner control channel',
  '本地服务': 'Local Service',
  '远程连接': 'Remote Hub',
  '运行日志': 'Runtime Logs',
  '刷新': 'Refresh',

  // Agents
  '全部类型': 'All Types',
  '全部状态': 'All Statuses',
  '可访问': 'accessible',
  '在线': 'online',
  '离线': 'offline',
  '已停用': 'disabled',
  '我的': 'mine',
  'Agent 概况': 'Agents overview',
  '按类型筛选': 'Filter by type',
  '按状态筛选': 'Filter by status',
  '快捷启动一个本地 Agent，或从远程 Hub 连接已有 Agent。': 'Quick-start a local Agent or connect to existing Agents through a remote Hub.',
  '调整搜索词或筛选条件后再试。': 'Adjust the search or filters and try again.',
  '公开': 'Public',
  '私有': 'Private',
  '通过': 'Passed',
  '未检测': 'Not checked',
  '处理中': 'Processing',
  '对话': 'Chat',
  'Agent 列表': 'Agents',
  '搜索名称、所有者或描述': 'Search name, owner, or description',
  '删除 Agent': 'Delete Agent',
  '该 Agent 的相关会话、执行记录和事件会一并删除，此操作不可撤销。': 'Related sessions, execution records, and events will also be deleted. This cannot be undone.',

  // Compare
  '同一提示，多路 Agent 并行': 'One prompt, multiple Agents in parallel',
  '参与 Agent': 'Participants',
  '选择至少两个在线 Agent，它们会使用各自的新会话处理同一提示。': 'Select at least two online Agents. Each uses an independent session for the same prompt.',
  '每个 Agent 使用独立新会话；思考、工具输出和审批都留在各自卡片内。': 'Each Agent uses a separate session; thinking, tool output, and approvals stay in its own card.',
  '已选': 'Selected',
  '并行运行': 'Run in parallel',
  '共同提示': 'Shared prompt',
  '选择至少两个在线 Agent，输入同一个提示后开始。每个结果会独立流式显示，可分别停止。': 'Select at least two online Agents and enter one prompt. Each result streams independently and can be stopped separately.',
  '描述要同时交给多个 Agent 的任务，例如：梳理这个仓库的登录流程，提出实现方案并运行相关测试…': 'Describe a task for multiple Agents, e.g. review this repository’s login flow, propose an implementation, and run related tests…',
  '全部停止': 'Stop all',
  '查看 Diff': 'View Diff',
  '工具操作': 'Tool activity',
  '请输入要发送给多个 Agent 的提示。': 'Enter a prompt for multiple Agents.',
  '等待并行任务': 'Waiting for parallel tasks',
  '并行对比': 'Compare',

  // Workspace
  '把多个项目放进同一个工作区': 'Keep multiple projects in one workspace',
  '可以同时打开多个本地 Git 仓库；每个项目管理自己的 Worktree、Diff、项目目录和终端。': 'Open multiple local Git repositories at once. Each project manages its own worktrees, diffs, files, and terminal.',
  '选择 Git 仓库': 'Select Git repository',
  'Worktree 与终端只在本机运行，不会把路径或 Diff 发送到远程 Hub。': 'Worktrees and terminals run locally. Paths and diffs are never sent to the remote Hub.',
  '选择一个 Worktree 开始对话。': 'Select a worktree to start a conversation.',
  '还没有打开的项目': 'No projects open yet',
  '选择项目查看 Worktree': 'Select a project to view worktrees',
  '新建 Worktree': 'New Worktree',
  '创建 Worktree': 'Create Worktree',
  '合并到主 Worktree': 'Merge into main worktree',
  '开始合并': 'Start merge',
  '合并前会检查主 Worktree 是否干净。发生冲突时不会自动解决或覆盖，你可以解决或中止合并。': 'The main worktree is checked before merging. Conflicts are never auto-resolved or overwritten; resolve them or abort the merge.',
  '基线引用（可选）': 'Base ref (optional)',
  '当前分支': 'Current branch',
  '当前分支会话': 'Current branch session',
  '收起项目栏': 'Collapse project panel',
  '收起右侧栏': 'Collapse side panel',
  '隐藏文件树': 'Hide file tree',
  '显示文件树': 'Show file tree',
  '刷新 Git 变更': 'Refresh Git changes',
  '查看差异': 'View diff',
  '全部变更': 'All changes',
  '部分暂存': 'Partially staged',
  '冲突': 'Conflict',
  '空目录': 'Empty directory',
  '空文件': 'Empty file',
  '二进制文件': 'Binary file',
  '当前只支持预览文本文件。': 'Only text files can be previewed.',
  '自动换行': 'Word wrap',
  '上一个文件': 'Previous file',
  '差异较长，仅渲染前': 'Large diff; showing first',
  '当前不展示二进制内容的差异。': 'Binary diffs are not shown.',
  '仅显示前 500 项': 'Showing first 500 items',
  '个本地仓库': ' local repositories',
  '个变更': ' changes',
  '个文件变更': ' file changes',
  '本轮文件变更': 'File changes in this turn',
  '查看变更': 'View changes',
  '撤销本轮': 'Undo this turn',
  '撤销中…': 'Undoing…',
  '该文件在其它轮次也有修改，请先撤销后续轮次，再撤销本轮。': 'This file was also changed in later turns. Undo later turns first.',
  '当前工作目录不是可用的 Git Worktree。': 'The current working directory is not a valid Git worktree.',
  '配置工作目录后可以浏览项目文件与 Git 变更。': 'Configure a working directory to browse project files and Git changes.',

  // Groups
  '群聊': 'Groups',
  '新建群聊': 'New Group',
  '创建群聊': 'Create group',
  '保存群聊': 'Save group',
  '编辑群聊': 'Edit group',
  '群聊名称': 'Group name',
  '参与者': 'Participants',
  '成员与职责': 'Members and roles',
  '主持人': 'Moderator',
  '主持人总结': 'Moderator summary',
  '独立分析': 'Independent analysis',
  '交叉评议': 'Cross-review',
  '讨论方式': 'Discussion mode',
  '讨论设置': 'Discussion settings',
  '讨论过程': 'Discussion timeline',
  '发起新话题': 'New topic',
  '发起一个新话题': 'Start a new topic',
  '当前讨论运行中 · 可编辑下一次草稿': 'Discussion in progress · draft the next topic',
  '创建群聊，设置参与 Agent、讨论模式和轮数上限。': 'Create a group with participating Agents, discussion mode, and round limit.',
  '选择左侧群聊，或创建一个新群聊。成员独立分析、相互评议，由主持人整理共识、分歧与下一步。': 'Select a group on the left or create one. Members analyze independently, review one another, and the moderator summarizes consensus, disagreements, and next steps.',
  '选择讨论方式和 2–4 位成员，再为每位成员设置职责与主持人。': 'Choose a discussion mode and 2–4 members, then set roles and the moderator.',
  '纯文本': 'Text only',
  '允许工具': 'Tools enabled',
  '工具模式不是沙箱。': 'Tool mode is not a sandbox.',
  '不会自动回滚文件，也可能并发修改同一目录；审批行为沿用各 Agent 的启动策略。': 'Files are not rolled back automatically and concurrent edits are possible. Approval behavior follows each Agent’s launch policy.',
  '成员可读取工作目录、执行命令并调用 MCP。': 'Members can read the working directory, execute commands, and call MCP tools.',
  '成员独立作答，彼此看不到本轮内容': 'Members answer independently and cannot see this round’s responses.',
  '讨论设置决定群聊如何执行。': 'Discussion settings control how the group runs.',
  '1 轮 · 快速收敛': '1 round · Quick convergence',
  '2 轮 · 独立分析 + 互评': '2 rounds · Independent analysis + review',
  '1 轮': '1 round',
  '2 轮 + 互评': '2 rounds + review',
  '话题': 'Topic',
  '资料与约束': 'Context and constraints',
  '预期产出': 'Expected outcome',
  '补充资料、约束与预期产出（可选）': 'Additional context, constraints, and expected outcome (optional)',
  '希望成员共同分析什么？例如：评估当前认证改造方案的风险与迁移步骤。': 'What should members analyze? e.g. assess the risks and migration steps of the current authentication redesign.',
  '粘贴公共资料、已知限制或不能触碰的范围…': 'Paste shared context, known constraints, or out-of-scope areas…',
  '例如：结论、依据、风险、待验证项和下一步…': 'e.g. conclusion, evidence, risks, open items, and next steps…',
  '轮数': 'Rounds',
  '总超时': 'Total timeout',
  '分钟': 'min',
  '总超时（分钟）': 'Total timeout (minutes)',
  '开始讨论': 'Start discussion',
  '开始追问': 'Start follow-up',
  '提交中…': 'Submitting…',
  '等待当前讨论结束': 'Wait for current discussion',
  '收起话题编辑': 'Close topic editor',
  '基于结论追问': 'Follow up on conclusion',
  '基于当前结论继续追问': 'Continue from the current conclusion',
  '可以基于当前结论继续追问，或发起一个全新话题。': 'Continue from the current conclusion or start a new topic.',
  '查看历史发言': 'View previous responses',
  '查看最新输出 ↓': 'View latest output ↓',
  '复制结论': 'Copy summary',
  '最终结论': 'Final conclusion',
  '部分结果': 'Partial result',
  '· 部分结果': '· Partial result',
  '· 进行中': '· In progress',
  '· 主持人总结 · 执行': '· Moderator summary · Execution',
  '主持人正在整理结论…': 'Moderator is compiling the conclusion…',
  '尚无最终总结，成员发言保留在上方。': 'No final summary yet. Member responses remain above.',
  '该阶段未执行': 'This stage was not executed',
  '继续未完成阶段': 'Continue unfinished stages',
  '仅继续未完成的阶段，已完成的成员执行不会重跑': 'Continue only unfinished stages; completed member executions will not rerun.',
  '重新解析计划': 'Re-parse plan',
  '重试总结': 'Retry summary',
  '重试此执行': 'Retry execution',
  '归档后不再接受新讨论；已有的历史讨论仍可继续查看。': 'Archived groups cannot start new discussions, but existing history remains available.',
  '群聊已归档': 'Group archived',
  '群聊下的全部讨论记录、子会话和运行事件都会被删除，此操作无法撤销。': 'All discussions, child sessions, and runtime events in this group will be deleted. This cannot be undone.',
  '请先停止当前讨论': 'Stop the current discussion first',
  '准备下一次讨论？': 'Ready for the next discussion?',
  '问': 'Question',
  '答': 'Answer',
  '裁决': 'Decision',
  '返回群聊': 'Back to group',
  '查看完整子会话': 'View full child session',
  '查看总结子会话': 'View summary child session',
  '完整子会话（只读）': 'Full child session (read-only)',
  '审批请返回群聊处理；历史输入从讨论快照恢复，缺失时展示服务端摘要。': 'Return to the group to handle approvals. Historical input comes from the discussion snapshot; missing values use the server summary.',
  '读取第一轮观点摘要后，指出支持、反对、补充或修正': 'After reading the first-round summary, identify support, objections, additions, or corrections.',
  '查看结论引用的': 'View cited responses:',
  '条成员发言': ' member responses',
  '方案提出者': 'Proposer',
  '实施评估者': 'Implementation reviewer',
  '审查者': 'Reviewer',
  '负责整理最终结论': 'Synthesizes the final conclusion',
  '负责人：': 'Leader:',
  '负责人：{name}': 'Leader: {name}',
  '成员已不可见，请移除后重试': 'A member is no longer visible. Remove it and try again.',

  // Projects
  '项目组': 'Projects',
  '创建项目组': 'Create project group',
  '编辑项目组': 'Edit project group',
  '保存项目组': 'Save project group',
  '项目信息': 'Project information',
  '填写项目组名称和用途说明。': 'Enter a project group name and purpose.',
  '软件开发': 'Software development',
  '业务任务': 'Business tasks',
  '项目组名称': 'Project group name',
  '说明': 'Description',
  '项目目标与协作范围': 'Project goal and collaboration scope',
  '仓库': 'Repositories',
  '仓库名称': 'Repository name',
  '远程地址': 'Remote URL',
  '本地路径': 'Local path',
  '新增仓库': 'Add repository',
  '默认分支': 'Default branch',
  '集成分支': 'Integration branch',
  '成员与工作目录': 'Members and working directories',
  '成员': 'Members',
  '统一工作目录': 'Shared working directory',
  '项目统一工作目录': 'Project working directory',
  '业务工作目录': 'Business working directory',
  '选择业务工作目录': 'Choose business working directory',
  '选择项目统一工作目录': 'Choose project working directory',
  '负责人创建方式': 'Leader setup',
  '独立审查 Agent 创建方式': 'Reviewer Agent setup',
  '选择已有 Agent': 'Use existing Agent',
  '独立审查': 'Independent review',
  '独立审查 Agent': 'Independent reviewer Agent',
  '负责仓库': 'Assigned repositories',
  '负责需求澄清、任务拆解、派发、审查和汇总。': 'Clarifies requirements, plans and dispatches tasks, reviews work, and summarizes results.',
  '独立审查，只与负责人沟通，可以要求返工。': 'Reviews independently, communicates only with the Leader, and can request rework.',
  '负责指定仓库的开发任务。': 'Implements tasks for the assigned repository.',
  '负责业务任务执行，并将交付文件写入任务输出目录。': 'Executes business tasks and writes deliverables to the task output directory.',
  '负责人提案，确认后创建新 Agent 并开始执行': 'The Leader proposes Agents; create and start them after confirmation.',
  '项目负责人': 'Project Leader',
  '通过条件': 'Acceptance criteria',
  '验收标准（每行一条，可选）': 'Acceptance criteria (one per line, optional)',
  '发送第一个需求给负责人': 'Send the first requirement to the Leader',
  '发送给负责人': 'Send to Leader',
  '发送中…': 'Sending…',
  '描述要完成的功能、范围和期望结果…': 'Describe the feature, scope, and expected outcome…',
  '需求确认': 'Requirement confirmation',
  '原始需求': 'Original requirement',
  '已确认需求': 'Confirmed requirement',
  '需求记录': 'Requirement history',
  '选择需求': 'Select requirement',
  '协作消息': 'Collaboration messages',
  '还没有消息。': 'No messages yet.',
  '取消需求': 'Cancel requirement',
  '新需求': 'New requirement',
  '刷新需求状态': 'Refresh requirement status',
  '显示项目组列表': 'Show project groups',
  '收起项目组列表': 'Hide project groups',
  '取消任务': 'Cancel task',
  '任务': 'Tasks',
  '任务标题': 'Task title',
  '任务执行': 'Task execution',
  '负责人执行中': 'Leader running',
  '等待审批': 'Waiting for approval',
  '等待人工验证': 'Waiting for manual verification',
  '人工验证': 'Manual verification',
  '验证说明': 'Verification notes',
  '记录实际功能验证结果': 'Record the actual verification result',
  '失败项（每行一条，驳回时填写）': 'Failed items (one per line, for rework)',
  '验收通过': 'Accept',
  '驳回返工': 'Request rework',
  '返工': 'Rework',
  '负责人和独立审查意见不一致时由你裁决': 'You decide when the Leader and reviewer disagree.',
  '裁决说明（可选）': 'Decision note (optional)',
  '部署记录': 'Deployment history',
  '部署环境': 'Deployment environment',
  '验证分支': 'Verification branch',
  '交付物': 'Deliverables',
  '输出目录': 'Output directory',
  '完成': 'Completed',
  '已验收': 'Accepted',
  '已取消': 'Canceled',
  '空闲': 'Idle',
  '需求进行中': 'Requirement in progress',
  '个仓库 ·': ' repositories · ',
  '位成员': ' members',
  '个需求 · 同一时间只运行一个': ' requirements · one active at a time',
  '需求确认原始需求': 'Requirement confirmation — original requirement',
  '全部消息持久化并归属当前需求': 'All messages are persisted under this requirement.',
  '独立审查：': 'Independent review:',
  '审查分歧': 'Review disagreement',
  '合并': 'Merge',
  '请选择其他 Agent 修复': 'Select another Agent to fix it',
  '计划说明': 'Plan summary',
  '保存计划': 'Save plan',
  '确认计划并开始': 'Confirm plan and start',
  '确认计划后创建新 Agent': 'Create new Agents after confirming the plan',
  '确认需求并生成计划': 'Confirm requirement and generate plan',
  '实施内容和边界': 'Scope and boundaries',
  '功能可正常运行 关键路径有测试覆盖': 'Feature runs correctly; critical paths are covered by tests',
  '负责人对拆分方式的简要说明': 'Leader’s brief explanation of task breakdown',
  '负责人和独立审查 Agent 负责需求、规划与审查，遵循各自 Agent 的工具和审批配置；开发 Agent 使用独立工作目录和项目子路径，任务分支由 Hub 管理。': 'The Leader and reviewer handle requirements, planning, and review using their own tool and approval settings. Developers use isolated working directories and project subpaths; Hub manages task branches.',
  '项目组、需求记录和项目会话引用将被删除；已推送的 Git 分支保留。': 'The project group, requirements, and session references will be deleted. Pushed Git branches are kept.',
  '通过分支和工作目录协调多个 Agent 协作。': 'Coordinate multiple Agents through branches and working directories.',
  '配置项目使用的仓库、团队成员和工作目录。': 'Configure repositories, team members, and working directories for the project.',
  '配置业务工作目录、团队成员和任务输出方式。': 'Configure the business directory, team members, and task outputs.',
  '配置项目组名称和用途说明。': 'Enter the project group name and purpose.',
  '添加项目使用的 Git 仓库，支持远程地址或本地路径。': 'Add Git repositories by remote URL or local path.',
  '每个开发 Agent 只负责一个仓库；需要负责多个仓库时，可添加多个成员条目。': 'Each developer Agent is assigned to one repository. Add multiple entries to cover multiple repositories.',
  '业务任务侧选择一个或多个执行 Agent；同一 Agent 的任务串行执行。': 'Select one or more execution Agents for business tasks. Tasks for the same Agent run sequentially.',
  '请选择 2–4 位 Agent。': 'Select 2–4 Agents.',
  '尚未选择成员。请选择 2–4 位 Agent。': 'No members selected. Select 2–4 Agents.',
  '尚未添加开发 Agent。': 'No developer Agent added yet.',
  '开发成员必须选择已有 Agent 或新建开发 Agent。': 'Developers must use an existing Agent or create a new one.',
  '请先添加仓库。': 'Add a repository first.',
  '可以先只添加负责人，其他成员在需求规划阶段补充。': 'You can start with only the Leader and add other members during planning.',
  '没有新增 Agent 提议，确认后将使用当前团队。': 'No new Agent proposals. The current team will be used after confirmation.',
  '项目类型': 'Project type',

  // Project roles/statuses
  '需求讨论': 'Requirement discussion',
  '等待确认需求': 'Waiting for requirement confirmation',
  '生成计划中': 'Generating plan',
  '等待确认计划': 'Waiting for plan confirmation',
  '执行中': 'Executing',
  '集成中': 'Integrating',
  '部署中': 'Deploying',
  '合并冲突': 'Merge conflict',
  '已阻塞': 'Blocked',
  '待开始': 'Pending',
  '待派发': 'Ready to dispatch',
  '已分配': 'Assigned',
  '等待重试': 'Waiting to retry',
  '检查/审查': 'Checks / review',
  '负责人审查中': 'Leader reviewing',
  '独立审查中': 'Reviewer reviewing',
  '待返工': 'Rework required',
  '已完成': 'Completed',
  '失败': 'Failed',
  '自动重试': 'Auto retry',
  '审查通过': 'Review passed',
  '驳回': 'Rejected',
  '执行': 'Run',
  '审批策略': 'Approval policy',
  '审批': 'Approval',
  '配置': 'Configured',

  // Empty / error states
  '正在读取可用 Agent…': 'Loading available Agents…',
  '正在核验 Agent 能力…': 'Checking Agent capabilities…',
  '读取中…': 'Loading…',
  '读取模型…': 'Loading models…',
  '保存中…': 'Saving…',
  '正在加载讨论…': 'Loading discussion…',
  '正在连接…': 'Connecting…',
  '未连接': 'Disconnected',
  '请先连接 Hub。': 'Connect to a Hub first.',
  '请求失败：': 'Request failed: ',
  '复制失败，请手动选择文本': 'Copy failed. Select the text manually.',
  '已复制': 'Copied',
  '请先停止当前回复': 'Stop the current response first',
  '当前回复仍在运行，请先停止后再删除会话。': 'Stop the current response before deleting the session.',
  '当前没有已连接的 Hub。': 'No Hub is currently connected.',
  '本地服务没有返回连接凭证': 'The local service did not return connection credentials.',
  '请先选择一个 Agent。': 'Select an Agent first.',
  '请输入配色名称。': 'Enter a theme name.',
  '颜色值无效，请填写完整的 #RRGGBB。': 'Invalid color. Enter a full #RRGGBB value.',
  '找不到要编辑的配色。': 'The theme to edit was not found.',
  '已有同名配色，请换一个名称。': 'A theme with this name already exists. Choose another name.',
  '本地服务连接异常': 'Local service connection error',
  '服务连接异常': 'Service connection error',
  '重启本地服务': 'Restart local service',
  '正在读取连接配置并准备本地服务…': 'Reading connection settings and starting the local service…',
  '请使用 Tauri 启动桌面端': 'Launch the desktop app with Tauri',
  '当前页面运行在普通浏览器中，无法启动本地 Sidecar。': 'This page is running in a regular browser and cannot start the local Sidecar.',
  '自定义快捷': 'Quick prompts',
  '关闭后 Agent 配置仍会保留，Registry 对话不写入 SQLite；重启后从 Agent 原生会话恢复（支持 Claude Code、Codex、OpenCode、Pi、OMP/ACP 等原生会话发现）。切换会重启本地服务。': 'When off, Agent configuration is kept but Registry conversations are not written to SQLite. After restart, history is restored from native Agent sessions (Claude Code, Codex, OpenCode, Pi, OMP/ACP). Switching restarts the local service.',
  '写入 SQLite（推荐）': 'Write to SQLite (recommended)',
  '停止 Sidecar': 'Stop Sidecar',
  '停止远程 Runner': 'Stop Remote Runner',
  '添加远程连接': 'Add Remote Connection',
  '连接': 'Connect',
  '已保存 Runner Key': 'Runner Key saved',
  '我的 Keys': 'My Keys',
  'Scope': 'Scope',
  '个': 'total',
  '从未使用': 'Never used',
  '删除 Key': 'Delete Key',
  '确认删除 {name}？': 'Delete {name}?',
  '→ 开发人员': '→ Developer',
  '→ 负责人': '→ Leader',
  '开发人员': 'Developer',
  '负责人': 'Leader',
  '每行一个参数，或 JSON 数组 例如：["acp"]': 'One argument per line, or a JSON array e.g. ["acp"]',
  '模型列表读取失败：': 'Failed to load models: ',
  '停止当前任务': 'Stop current task',
  '活跃': 'Active',
  '关闭使用文档': 'Close documentation',
  '功能文档目录': 'Documentation contents',
  '使用文档': 'Documentation',
  '调用': 'Call',
  '耗时': 'Duration',
  '输入': 'Input',
  '输出': 'Output',
  '开始': 'Start',
  '停止': 'Stop',
  '最多 3 个': 'Up to 3',

  '会话已删除。': 'Session deleted.',
  '本地会话已删除。': 'Local session deleted.',
  '当前任务仍在运行，请等待完成或先停止。': 'A task is still running. Wait for it to finish or stop it first.',
  '已请求停止当前回复。': 'Requested the current response to stop.',
  '已拒绝本次操作。': 'The operation was declined.',
  '审批已发送，Agent 将继续执行。': 'Approval sent. The Agent will continue.',
  '本地 Sidecar 已退出，可点击“重启本地服务”。': 'The local Sidecar exited. Click “Restart local service”.',
  '本地 Sidecar 已退出，可点击“重启本地服务”恢复连接。': 'The local Sidecar exited. Restart the local service to reconnect.',
  'Runner Key 不能为空。': 'Runner Key is required.',
  '请先连接远程 Hub。': 'Connect to a remote Hub first.',
  '当前远程连接配置不存在。': 'The current remote connection profile does not exist.',
  'Agent 已删除。': 'Agent deleted.',
  'Agent 已创建，但 Runner 尚未将其标记为在线，可稍后重试。': 'The Agent was created, but the Runner has not marked it online yet. Try again later.',
  'Agent 配置已更新。': 'Agent configuration updated.',
  'Agent 配置已保存；Runner 暂未刷新，重新连接后生效。': 'Agent configuration saved. Reconnect the Runner for it to take effect.',
  'Agent 配置已更新；对应 Runner 重新连接后生效。': 'Agent configuration updated. Reconnect the corresponding Runner for it to take effect.',
  'Key 已删除。': 'Key deleted.',
  '检测通过': 'Check passed',
  '检测失败': 'Check failed',
  '本机检测失败': 'Local check failed',
  '本地服务未就绪。': 'The local service is not ready.',
  '本地对话已切换为 SQLite 持久化。': 'Local conversations now use SQLite persistence.',
  '本地对话已切换为仅内存保存；重启后请从 Agent 原生历史恢复。': 'Local conversations now stay in memory. After restart, restore them from native Agent history.',
  '已保存；切回本地模式后生效。': 'Saved. It will take effect when switching back to local mode.',
  '敏感操作': 'Sensitive operation',
  '当前会话': 'Current session',
  '思考模式': 'Thinking mode',
  '模型': 'Model',
  '查看': 'View',
  '展开': 'Expand',
  '收起': 'Collapse',
  '返回': 'Back',
  '继续': 'Continue',
  '下一步': 'Next',
  '上一步': 'Previous',
  '重新加载': 'Reload',
  '重试': 'Retry',
  '创建': 'Create',
  '移除': 'Remove',

  '筛选变更文件…': 'Filter changed files…',
  '筛选变更文件': 'Filter changed files',
  '筛选项目文件…': 'Filter project files…',
  '筛选项目文件': 'Filter project files',
  '筛选仓库…': 'Filter repositories…',
  '筛选仓库': 'Filter repositories',
  '清除筛选': 'Clear filter',
  '没有匹配的变更文件': 'No matching changed files',
  '没有匹配的项目文件': 'No matching project files',
  '没有匹配的仓库': 'No matching repositories',
  '刷新当前项目': 'Refresh current project',
  '从列表移除（不删除磁盘文件）': 'Remove from list (keep files on disk)',
  '有任务正在处理': 'A task is running',
  '项目': 'Projects',
  '添加': 'Add',
  '新建': 'New',

  '需求阶段导航': 'Requirement stage navigation',
  '整体方案': 'Solution document',
  '任务计划': 'Task plan',
  '冲突处理': 'Conflict resolution',
  '搜索协作消息…': 'Search collaboration messages…',
  '搜索协作消息': 'Search collaboration messages',
  '清除消息搜索': 'Clear message search',
  '没有匹配的协作消息。': 'No matching collaboration messages.',
  'Alt+K / Alt+J 切换需求': 'Alt+K / Alt+J switch requirement',
  'Alt+K / Alt+J 切换讨论': 'Alt+K / Alt+J switch discussion',
  '搜索讨论内容…': 'Search discussion…',
  '搜索讨论内容': 'Search discussion',
  '清除讨论搜索': 'Clear discussion search',
  '没有匹配的讨论内容': 'No matching discussion content',
  '条匹配': ' matches',
  'Ctrl/⌘+F': 'Ctrl/⌘+F',

  '新建终端': 'New terminal',
  '终端会话': 'Terminal sessions',
  '发送 Ctrl-C': 'Send Ctrl-C',
  '清屏': 'Clear screen',
  '隐藏终端': 'Hide terminal',
  '正在启动终端…': 'Starting terminal…',
}

const THEME_NAMES: Array<[string, string]> = [
  ['暖石墨', 'Graphite'], ['深海蓝', 'Midnight'], ['暮光紫', 'Plum'], ['落日丁香', 'Dusk'],
  ['曜石电紫', 'Obsidian'], ['荧光墨黑', 'Neon'], ['生物电蓝', 'Electro'], ['暖纸白', 'Paper'],
  ['雾海蓝', 'Mist'], ['砂岩橙', 'Clay'], ['芝士奶黄', 'Cheese'], ['纸白绯红', 'Crimson'],
  ['椒芽皇家', 'Pepper'], ['元气草木', 'Sprout'], ['羊皮抹茶', 'Parchment'], ['杏沙克莱因', 'Klein'],
]

const PATTERNS: Array<[RegExp, string]> = [
  [/^(\d+) 个会话$/, '$1 sessions'],
  [/^(\d+) 个任务处理中$/, '$1 tasks running'],
  [/^(\d+) 个文件变更$/, '$1 file changes'],
  [/^(\d+) 个仓库$/, '$1 repositories'],
  [/^(\d+) 个本地仓库$/, '$1 local repositories'],
  [/^(\d+) 个变更$/, '$1 changes'],
  [/^(\d+) 个需求 · 同一时间只运行一个$/, '$1 requirements · one active at a time'],
  [/^(\d+) 轮$/, '$1 turns'],
  [/^(\d+) 轮 · (.+)$/, '$1 turns · $2'],
  [/^(\d+) 位$/, '$1 members'],
  [/^(\d+) 位成员$/, '$1 members'],
  [/^(\d+) 项$/, '$1 items'],
  [/^(\d+) 条$/, '$1 items'],
  [/^(\d+) 个$/, '$1'],
  [/^与 (.+) 对话$/, 'Chat with $1'],
  [/^为 (.+) 启动 Agent$/, 'Start Agent for $1'],
  [/^终端 (\d+)$/, 'Terminal $1'],
  [/^关闭终端 (.+)$/, 'Close $1'],
  [/^删除会话 (.+)$/, 'Delete session: $1'],
  [/^权限模式：(.+)$/, 'Permission: $1'],
  [/^模型：(.+)$/, 'Model: $1'],
  [/^(\d+) 个任务运行中$/, '$1 tasks running'],
  [/^(\d+) 个 Agent$/, '$1 Agents'],
  [/^(\d+) 个成员$/, '$1 members'],
  [/^(\d+)\/4 位成员。$/, '$1/4 members.'],
  [/^第 (\d+) 轮$/, 'Round $1'],
  [/^修订 (\d+)$/, 'Revision $1'],
  [/^(\d+) 轮讨论$/, '$1-round discussion'],
  [/^返回 (\d+) 个结果$/, 'Return $1 results'],
  [/^(\d+) 项待处理$/, '$1 pending'],
  [/^(\d+) 个错误$/, '$1 errors'],
  [/^(\d+) 个文件$/, '$1 files'],
]

const PLACEHOLDER_NAMES: Array<[RegExp, string]> = [
  [/^删除会话 (.+)$/, 'Delete session: $1'],
  [/^与 (.+) 对话$/, 'Chat with $1'],
  [/^Current theme: (.+)$/, 'Current theme: $1'],
  [/^查看「(.+)」使用文档$/, 'View documentation for "$1"'],
  [/^(.+) · 需要审批$/, '$1 · Approval required'],
  [/^(.+) · 回复完成$/, '$1 · Reply complete'],
  [/^(.+) · 回复失败$/, '$1 · Reply failed'],
  [/^(.+) · 执行超时$/, '$1 · Execution timed out'],
  [/^(.+) · 请求执行：(.+)$/, '$1 · Request to run: $2'],
]

const SKIP_SELECTOR = 'script,style,textarea,code,pre,.markdown,.plain-message,.message-body,.terminal-host,.workspace-viewer,.diff-viewer,.file-content,.project-message > p,.group-execution-content'

export function translateUiText(locale: Locale, raw: string): string {
  if (locale !== 'en-US') return raw
  const text = raw.replace(/\s+/g, ' ').trim()
  if (!text || !/[\u4e00-\u9fff]/.test(text)) return raw
  if (EN[text]) return EN[text]
  if (text.startsWith('Current theme: ')) {
    let title = text
    for (const [zh, en] of THEME_NAMES) title = title.replaceAll(zh, en)
    return title
  }
  for (const [pattern, replacement] of PLACEHOLDER_NAMES) {
    if (pattern.test(text)) return text.replace(pattern, replacement)
  }
  for (const [pattern, replacement] of PATTERNS) {
    if (pattern.test(text)) return text.replace(pattern, replacement)
  }
  if (/^模型列表读取失败：/.test(text)) {
    return text.replace(/^模型列表读取失败：/, 'Failed to load models: ').replace(/。可刷新，或暂时手工填写。$/, '. Refresh or enter manually.')
  }
  let withTheme = text
  for (const [zh, en] of THEME_NAMES) withTheme = withTheme.replaceAll(zh, en)
  return withTheme === text ? raw : withTheme
}

let observer: MutationObserver | null = null
let activeLocale: Locale = 'zh-CN'
let internalEdit = false
const textRecords = new Map<Text, { original: string; translated: string }>()
const attrRecords = new Map<Element, Map<string, { original: string; translated: string }>>()
const ATTRS = ['title', 'placeholder', 'aria-label'] as const
const PRUNE_THRESHOLD = 2000

function skipped(node: Node, attributes = false): boolean {
  const el = node.nodeType === Node.ELEMENT_NODE ? node as Element : node.parentElement
  if (!el) return false
  if (attributes) {
    const target = el.closest('.markdown,.plain-message,.message-body,.terminal-host,.workspace-viewer,.diff-viewer,.file-content,.project-message > p,.group-execution-content')
    return Boolean(target)
  }
  return Boolean(el.closest(SKIP_SELECTOR))
}

function translateNode(node: Text): void {
  if (skipped(node)) return
  const raw = node.nodeValue ?? ''
  const record = textRecords.get(node)
  if (record && raw === record.translated) return
  const trimmed = raw.trim()
  if (!trimmed) return
  const translated = translateUiText(activeLocale, trimmed)
  if (translated === trimmed) {
    if (record) textRecords.delete(node)
    return
  }
  const next = raw.replace(trimmed, translated)
  textRecords.set(node, { original: trimmed, translated: next })
  internalEdit = true
  node.nodeValue = next
  internalEdit = false
}

function translateAttributes(el: Element): void {
  if (skipped(el, true)) return
  for (const name of ATTRS) {
    const raw = el.getAttribute(name)
    if (!raw || !/[\u4e00-\u9fff]/.test(raw)) continue
    const translated = translateUiText(activeLocale, raw)
    if (translated === raw) continue
    let records = attrRecords.get(el)
    if (!records) {
      records = new Map()
      attrRecords.set(el, records)
    }
    if (records.get(name)?.translated === raw) continue
    records.set(name, { original: raw, translated })
    internalEdit = true
    el.setAttribute(name, translated)
    internalEdit = false
  }
}

function scan(root: Node): void {
  if (root.nodeType === Node.TEXT_NODE) {
    translateNode(root as Text)
    return
  }
  if (root.nodeType !== Node.ELEMENT_NODE && root.nodeType !== Node.DOCUMENT_NODE) return
  // A skipped parent means the whole added subtree is user content. Avoid
  // walking large Markdown/code blocks just to reject every descendant.
  if (root.nodeType === Node.ELEMENT_NODE && skipped(root)) return
  if (root.nodeType === Node.ELEMENT_NODE) translateAttributes(root as Element)
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT | NodeFilter.SHOW_ELEMENT)
  let node = walker.nextNode()
  while (node) {
    if (node.nodeType === Node.TEXT_NODE) translateNode(node as Text)
    else if (node.nodeType === Node.ELEMENT_NODE) translateAttributes(node as Element)
    node = walker.nextNode()
  }
}

function pruneDisconnectedRecords(): void {
  if (textRecords.size + attrRecords.size < PRUNE_THRESHOLD) return
  for (const node of textRecords.keys()) {
    if (!node.isConnected) textRecords.delete(node)
  }
  for (const element of attrRecords.keys()) {
    if (!element.isConnected) attrRecords.delete(element)
  }
}

function restore(): void {
  internalEdit = true
  for (const [node, record] of textRecords) {
    if (node.isConnected && node.nodeValue === record.translated) node.nodeValue = record.original
  }
  for (const [el, records] of attrRecords) {
    if (!el.isConnected) continue
    for (const [name, record] of records) {
      if (el.getAttribute(name) === record.translated) el.setAttribute(name, record.original)
    }
  }
  textRecords.clear()
  attrRecords.clear()
  internalEdit = false
}

const observerCallback = (mutations: MutationRecord[]): void => {
  if (internalEdit || activeLocale !== 'en-US') return
  for (const mutation of mutations) {
    if (mutation.type === 'childList') {
      mutation.addedNodes.forEach((node) => scan(node))
    } else if (mutation.type === 'characterData') {
      translateNode(mutation.target as Text)
    } else if (mutation.type === 'attributes' && mutation.target.nodeType === Node.ELEMENT_NODE) {
      translateAttributes(mutation.target as Element)
    }
  }
  pruneDisconnectedRecords()
}

export function applyDomTranslations(locale: Locale): void {
  if (typeof document === 'undefined') return
  if (locale === activeLocale && (locale !== 'en-US' || observer)) return
  if (observer) {
    observer.disconnect()
    observer = null
  }
  restore()
  activeLocale = locale
  if (locale !== 'en-US') return
  scan(document.body)
  observer = new MutationObserver(observerCallback)
  observer.observe(document.body, {
    subtree: true,
    childList: true,
    characterData: true,
    attributes: true,
    attributeFilter: [...ATTRS],
  })
}
