export type Locale = 'zh-CN' | 'en-US'

export const LOCALE_STORAGE_KEY = 'zinta.desktop.locale'

export const LOCALE_OPTIONS: ReadonlyArray<{ id: Locale; zhLabel: string; enLabel: string }> = [
  { id: 'zh-CN', zhLabel: '中文', enLabel: 'Chinese' },
  { id: 'en-US', zhLabel: '英文', enLabel: 'English' },
]

export function localeOptionLabel(id: Locale, currentLocale: Locale): string {
  const option = LOCALE_OPTIONS.find((item) => item.id === id) ?? LOCALE_OPTIONS[0]
  return currentLocale === 'en-US' ? option.enLabel : option.zhLabel
}

export function normalizeLocale(raw: string | null | undefined): Locale {
  if (raw === 'en-US' || raw === 'en') return 'en-US'
  return 'zh-CN'
}

export function initialLocale(): Locale {
  if (typeof window === 'undefined') return 'zh-CN'
  try {
    const saved = window.localStorage.getItem(LOCALE_STORAGE_KEY)
    if (saved) return normalizeLocale(saved)
  } catch {
    // Fall back to default locale when localStorage is unavailable.
  }
  return 'zh-CN'
}

export function applyLocaleToDocument(locale: Locale): void {
  if (typeof document === 'undefined') return
  document.documentElement.lang = locale
}

const zhCN = {
  // Sidebar
  'brand.subtitle': 'AGENT WORKBENCH',
  'sidebar.env': '运行环境',
  'sidebar.status.localOnline': '本地服务在线',
  'sidebar.status.remoteOnline': '远程 Hub 已连接',
  'sidebar.status.connecting': '正在连接…',
  'sidebar.status.offline': '未连接',
  'sidebar.mode.local': '本地模式',
  'sidebar.mode.remote': '远程模式',
  'sidebar.nav.chat': '对话',
  'sidebar.nav.groups': '群聊',
  'sidebar.nav.projects': '项目组',
  'sidebar.nav.compare': '并行对比',
  'sidebar.nav.workspace': '工作区',
  'sidebar.nav.agents': 'Agents',
  'sidebar.nav.settings': '设置',
  'sidebar.footer.local': 'Loopback · 127.0.0.1',
  'sidebar.footer.remote': 'Remote · Bearer auth',
  'sidebar.collapse': '收起功能栏',
  'sidebar.expand': '展开功能栏',
  'sidebar.collapseTitle': '收起左侧功能栏',
  'sidebar.expandTitle': '展开左侧功能栏',
  'sidebar.errorFallback': '服务连接失败',

  // TopBar
  'page.chat.title': '对话',
  'page.chat.subtitle': '与本机或远程 Agent 持续沟通',
  'page.groups.title': '群聊',
  'page.groups.subtitle': '成员独立分析、分轮评议与主持人总结',
  'page.projects.title': '项目组',
  'page.projects.subtitle': '负责人拆解需求、多 Agent 实施、独立审查与人工验证',
  'page.compare.title': '并行对比',
  'page.compare.subtitle': '让多个 Agent 同时处理同一提示并比较结果',
  'page.workspace.title': '工作区',
  'page.workspace.subtitle': '本地 Git Worktree、Diff、合并与真实 PTY 终端',
  'page.agents.title': 'Agents',
  'page.agents.subtitle': '管理当前可见的 Agent 与本地快捷启动',
  'page.keys.title': 'API Keys',
  'page.keys.subtitle': '管理个人访问凭证和 Runner 凭证',
  'page.settings.title': '设置',
  'page.settings.subtitle': '本地服务、远程连接与运行日志',
  'topbar.docs': '使用文档',
  'topbar.docsTitle': '查看「{title}」使用文档',
  'topbar.running': '{count} 个任务处理中',
  'topbar.themeLabel': '切换配色方案',
  'topbar.themeTitle': '当前配色：{name}',
  'topbar.themeDark': '夜间配色',
  'topbar.themeLight': '日间配色',
  'topbar.themeCustom': '自定义配色',
  'topbar.languageLabel': '切换语言',
  'topbar.languageTitle': '切换界面语言',
  'topbar.connectConfig': '连接配置',
  'topbar.quickStart': '快捷启动 Agent',

  // Settings
  'settings.tab.general': '常规与外观',
  'settings.tab.service': '本地服务',
  'settings.tab.remote': '远程连接',
  'settings.tab.keys': 'API Keys',
  'settings.tab.logs': '运行日志',
  'settings.language.title': '界面语言',
  'settings.language.desc': '切换桌面端显示语言，立即生效并自动保存。',
  'settings.appearance.eyebrow': 'APPEARANCE',
  'settings.appearance.title': '界面主题',
  'settings.appearance.saved': '自动保存到本机',
  'settings.appearance.dark': '夜间配色',
  'settings.appearance.darkDesc': '低亮度背景与高对比文字，适合低光环境。',
  'settings.appearance.light': '日间配色',
  'settings.appearance.lightDesc': '明亮背景与清晰层级，适合白天和高亮环境。',

  // Chat
  'chat.currentAgent': '当前 Agent',
  'chat.selectAgent': '选择 Agent',
  'chat.noAgentSelectedTitle': '选择一个 Agent 开始对话',
  'chat.noAgentSelectedDesc': '也可从左侧 Agent 列表直接进入。',
  'chat.startTitle': '开始对话',
  'chat.startDesc': '输入任务、文件位置或报错信息，也可以选择下方快捷任务：',
  'chat.placeholderSelected': '向 {name} 描述任务、文件位置或复现步骤…',
  'chat.placeholderEmpty': '请先选择 Agent',
  'chat.send': '发送',
  'chat.stop': '停止',
  'chat.newSession': '新会话',
  'chat.recentSessions': '最近会话',
  'chat.tab.sessions': '会话',
  'chat.tab.files': '文件',
  'chat.tab.changes': '变更',

  // Agents
  'agents.title': 'Agent 列表',
  'agents.searchPlaceholder': '搜索名称、所有者或描述',
  'agents.allTypes': '全部类型',
  'agents.allStatuses': '全部状态',
  'agents.refresh': '刷新',
  'agents.emptyTitle': '还没有 Agent',
  'agents.emptyFilteredTitle': '没有符合条件的 Agent',
  'agents.emptyDesc': '快捷启动一个本地 Agent，或从远程 Hub 连接已有 Agent。',
  'agents.emptyFilteredDesc': '调整搜索词或筛选条件后再试。',
  'agents.clearFilters': '清除筛选',
  'agents.action.chat': '对话',

  // Groups & Projects
  'groups.title': '群聊',
  'groups.create': '新建群聊',
  'groups.emptyTitle': '还没有群聊',
  'groups.emptyDesc': '创建群聊，设置参与 Agent、讨论模式和轮数上限。',
  'projects.title': '项目组',
  'projects.create': '新建',
  'projects.emptyTitle': '还没有项目组',
  'projects.emptyDesc': '创建项目组，配置负责人、开发 Agent 和验证环境。',

  // App shell
  'app.loading': '正在读取连接配置并准备本地服务…',
  'app.tauriTitle': '请使用 Tauri 启动桌面端',
  'app.browserError': '当前页面运行在普通浏览器中，无法启动本地 Sidecar。',
  'app.serviceError': '服务连接异常',
  'app.restartLocal': '重启本地服务',
  'app.closeNotice': '关闭通知',

  // Model picker
  'model.default': '默认模型',
  'model.select': '选择模型和推理强度',
  'model.searchPlaceholder': '搜索模型、连接或来源',
  'model.search': '搜索模型',
  'model.list': '模型列表',
  'model.loading': '读取模型…',
  'model.retry': '重试',
  'model.noMatches': '没有匹配的模型',
  'model.effort': '推理强度',
  'model.favorite': '收藏 {name}',
  'model.unfavorite': '取消收藏 {name}',
  'model.favoriteModel': '收藏模型',
  'model.cancelFavorite': '取消收藏',
  'model.title': '模型：{name}',
  'model.titleWithEffort': '模型：{name} · 推理强度：{effort}',


  // Chat extra
  'chat.noAvailableTitle': '还没有可用的 Agent',
  'chat.noAvailableDesc': '快捷启动一个本地 Agent，或切换到远程 Hub。',
  'chat.workspaceNoAgentTitle': '当前工作区还没有 Agent',
  'chat.newSessionTitle': '新建会话',
  'chat.sessionCount': '{count} 个会话',
  'chat.noSessions': '还没有会话，发送第一条消息即可创建。',
  'chat.selectAgentForSessions': '选择 Agent 后显示会话记录。',
  'chat.turns': '{count} 轮',
  'chat.status.active': '活跃',
  'chat.status.closed': '已关闭',

  // Agents extra
  'agents.count': '{count} 个',
  'agents.accessible': '可访问',
  'agents.online': '在线',
  'agents.mine': '我的',
  'agents.col.agent': 'AGENT',
  'agents.col.type': '类型',
  'agents.col.status': '状态',
  'agents.col.visibility': '可见性',
  'agents.col.lastCheck': '最近检测',
  'agents.col.actions': '操作',
  'agents.visibility.public': '公开',
  'agents.visibility.private': '私有',
  'agents.check.ok': '通过',
  'agents.check.fail': '失败',
  'agents.check.none': '未检测',

  // Groups extra
  'groups.loading': '正在读取群聊…',
  'groups.mode.tools': '允许工具',
  'groups.mode.text': '纯文本',
  'groups.state.archived': '已归档',
  'groups.state.waiting': '等待审批',
  'groups.state.running': '讨论中',
  'groups.state.idle': '空闲',

  // Projects extra
  'projects.loading': '正在读取项目组…',
  'projects.selectTitle': '选择一个项目组，或者先创建一个项目组。',
  'projects.modeBadge': '单项目 · 多仓库',
  'projects.edit': '编辑',
  'projects.archive': '归档',
  'projects.archived': '已归档',
  'projects.delete': '删除',
  'projects.requirements': '需求记录',
  'projects.selectRequirement': '选择需求',
  'projects.newReqTitle': '发送第一个需求给负责人',
  'projects.selectReqTitle': '请选择一个需求继续查看',
  'projects.sendToLeader': '发送给负责人',
  'projects.sending': '发送中…',
  'projects.reqPlaceholder': '描述要完成的功能、范围和期望结果…',

  // Settings extra
  'settings.service.eyebrow': 'SERVICE',
  'settings.service.title': '当前运行状态',
  'settings.remote.eyebrow': 'REMOTE PROFILES',
  'settings.remote.title': '已保存的远程连接',
  'settings.remote.add': '新增远程连接',
  'settings.remote.empty': '还没有远程连接配置。',
  'settings.logs.eyebrow': 'RUNTIME LOGS',
  'settings.logs.title': 'Sidecar 运行日志',
  'settings.logs.empty': '暂无日志',
} as const

export type I18nKey = keyof typeof zhCN

const enUS: Record<I18nKey, string> = {
  // Sidebar
  'brand.subtitle': 'AGENT WORKBENCH',
  'sidebar.env': 'ENVIRONMENT',
  'sidebar.status.localOnline': 'Local service ready',
  'sidebar.status.remoteOnline': 'Remote Hub connected',
  'sidebar.status.connecting': 'Connecting…',
  'sidebar.status.offline': 'Disconnected',
  'sidebar.mode.local': 'Local',
  'sidebar.mode.remote': 'Remote',
  'sidebar.nav.chat': 'Chat',
  'sidebar.nav.groups': 'Groups',
  'sidebar.nav.projects': 'Projects',
  'sidebar.nav.compare': 'Compare',
  'sidebar.nav.workspace': 'Workspace',
  'sidebar.nav.agents': 'Agents',
  'sidebar.nav.settings': 'Settings',
  'sidebar.footer.local': 'Loopback · 127.0.0.1',
  'sidebar.footer.remote': 'Remote · Bearer auth',
  'sidebar.collapse': 'Collapse sidebar',
  'sidebar.expand': 'Expand sidebar',
  'sidebar.collapseTitle': 'Collapse navigation sidebar',
  'sidebar.expandTitle': 'Expand navigation sidebar',
  'sidebar.errorFallback': 'Service connection failed',

  // TopBar
  'page.chat.title': 'Chat',
  'page.chat.subtitle': 'Continuous conversations with local or remote Agents',
  'page.groups.title': 'Groups',
  'page.groups.subtitle': 'Independent analysis, multi-round review, and moderator synthesis',
  'page.projects.title': 'Projects',
  'page.projects.subtitle': 'Requirement breakdown, multi-agent execution, review, and verification',
  'page.compare.title': 'Compare',
  'page.compare.subtitle': 'Run the same prompt across multiple Agents side by side',
  'page.workspace.title': 'Workspace',
  'page.workspace.subtitle': 'Local Git worktrees, diffs, merges, and PTY terminal',
  'page.agents.title': 'Agents',
  'page.agents.subtitle': 'Manage visible Agents and local quick launch',
  'page.keys.title': 'API Keys',
  'page.keys.subtitle': 'Manage personal access tokens and Runner credentials',
  'page.settings.title': 'Settings',
  'page.settings.subtitle': 'Local service, remote connection, and runtime logs',
  'topbar.docs': 'Docs',
  'topbar.docsTitle': 'View "{title}" documentation',
  'topbar.running': '{count} running',
  'topbar.themeLabel': 'Switch theme',
  'topbar.themeTitle': 'Current theme: {name}',
  'topbar.themeDark': 'Dark Themes',
  'topbar.themeLight': 'Light Themes',
  'topbar.themeCustom': 'Custom Themes',
  'topbar.languageLabel': 'Switch language',
  'topbar.languageTitle': 'Switch interface language',
  'topbar.connectConfig': 'Connection',
  'topbar.quickStart': 'Quick Start Agent',

  // Settings
  'settings.tab.general': 'General & Theme',
  'settings.tab.service': 'Local Service',
  'settings.tab.remote': 'Remote Hub',
  'settings.tab.keys': 'API Keys',
  'settings.tab.logs': 'Runtime Logs',
  'settings.language.title': 'Language',
  'settings.language.desc': 'Switch desktop interface language. Saved automatically.',
  'settings.appearance.eyebrow': 'APPEARANCE',
  'settings.appearance.title': 'Theme',
  'settings.appearance.saved': 'Saved locally',
  'settings.appearance.dark': 'Dark Themes',
  'settings.appearance.darkDesc': 'Low-glare surfaces with crisp text for dim environments.',
  'settings.appearance.light': 'Light Themes',
  'settings.appearance.lightDesc': 'Bright surfaces with clear hierarchy for daylight work.',

  // Chat
  'chat.currentAgent': 'Current Agent',
  'chat.selectAgent': 'Select Agent',
  'chat.noAgentSelectedTitle': 'Select an Agent to start',
  'chat.noAgentSelectedDesc': 'Or pick one directly from the Agents page.',
  'chat.startTitle': 'Start conversation',
  'chat.startDesc': 'Describe a task, file path, or error, or choose a quick prompt below:',
  'chat.placeholderSelected': 'Describe a task, file path, or repro steps for {name}…',
  'chat.placeholderEmpty': 'Select an Agent first',
  'chat.send': 'Send',
  'chat.stop': 'Stop',
  'chat.newSession': 'New Session',
  'chat.recentSessions': 'Recent Sessions',
  'chat.tab.sessions': 'Sessions',
  'chat.tab.files': 'Files',
  'chat.tab.changes': 'Changes',

  // Agents
  'agents.title': 'Agents',
  'agents.searchPlaceholder': 'Search name, owner, or description',
  'agents.allTypes': 'All Types',
  'agents.allStatuses': 'All Statuses',
  'agents.refresh': 'Refresh',
  'agents.emptyTitle': 'No Agents yet',
  'agents.emptyFilteredTitle': 'No matching Agents',
  'agents.emptyDesc': 'Quick-start a local Agent or connect to a remote Hub.',
  'agents.emptyFilteredDesc': 'Adjust your search query or filters and try again.',
  'agents.clearFilters': 'Clear filters',
  'agents.action.chat': 'Chat',

  // Groups & Projects
  'groups.title': 'Groups',
  'groups.create': 'New Group',
  'groups.emptyTitle': 'No groups yet',
  'groups.emptyDesc': 'Create a group chat with participating Agents, mode, and round limit.',
  'projects.title': 'Projects',
  'projects.create': 'New',
  'projects.emptyTitle': 'No project groups yet',
  'projects.emptyDesc': 'Create a project group with a leader, developer Agents, and verification.',

  // App shell
  'app.loading': 'Reading connection settings and starting the local service…',
  'app.tauriTitle': 'Launch the desktop app with Tauri',
  'app.browserError': 'This page is running in a regular browser and cannot start the local Sidecar.',
  'app.serviceError': 'Service connection error',
  'app.restartLocal': 'Restart local service',
  'app.closeNotice': 'Close notification',

  // Model picker
  'model.default': 'Default model',
  'model.select': 'Select model and reasoning effort',
  'model.searchPlaceholder': 'Search models, providers, or sources',
  'model.search': 'Search models',
  'model.list': 'Model list',
  'model.loading': 'Loading models…',
  'model.retry': 'Retry',
  'model.noMatches': 'No matching models',
  'model.effort': 'Reasoning effort',
  'model.favorite': 'Favorite {name}',
  'model.unfavorite': 'Remove {name} from favorites',
  'model.favoriteModel': 'Favorite model',
  'model.cancelFavorite': 'Remove favorite',
  'model.title': 'Model: {name}',
  'model.titleWithEffort': 'Model: {name} · Reasoning: {effort}',


  // Chat extra
  'chat.noAvailableTitle': 'No Agents available yet',
  'chat.noAvailableDesc': 'Quick-start a local Agent or switch to a remote Hub.',
  'chat.workspaceNoAgentTitle': 'No Agents in current workspace',
  'chat.newSessionTitle': 'New Session',
  'chat.sessionCount': '{count} sessions',
  'chat.noSessions': 'No sessions yet. Send a message to start.',
  'chat.selectAgentForSessions': 'Select an Agent to view sessions.',
  'chat.turns': '{count} turns',
  'chat.status.active': 'Active',
  'chat.status.closed': 'Closed',

  // Agents extra
  'agents.count': '{count}',
  'agents.accessible': 'accessible',
  'agents.online': 'online',
  'agents.mine': 'mine',
  'agents.col.agent': 'AGENT',
  'agents.col.type': 'Type',
  'agents.col.status': 'Status',
  'agents.col.visibility': 'Visibility',
  'agents.col.lastCheck': 'Last Check',
  'agents.col.actions': 'Actions',
  'agents.visibility.public': 'Public',
  'agents.visibility.private': 'Private',
  'agents.check.ok': 'Passed',
  'agents.check.fail': 'Failed',
  'agents.check.none': 'Not checked',

  // Groups extra
  'groups.loading': 'Loading groups…',
  'groups.mode.tools': 'Tools enabled',
  'groups.mode.text': 'Text only',
  'groups.state.archived': 'Archived',
  'groups.state.waiting': 'Waiting approval',
  'groups.state.running': 'Running',
  'groups.state.idle': 'Idle',

  // Projects extra
  'projects.loading': 'Loading project groups…',
  'projects.selectTitle': 'Select a project group or create one first.',
  'projects.modeBadge': 'Single Project · Multi-Repo',
  'projects.edit': 'Edit',
  'projects.archive': 'Archive',
  'projects.archived': 'Archived',
  'projects.delete': 'Delete',
  'projects.requirements': 'Requirements',
  'projects.selectRequirement': 'Select requirement',
  'projects.newReqTitle': 'Send first requirement to Leader',
  'projects.selectReqTitle': 'Select a requirement to view',
  'projects.sendToLeader': 'Send to Leader',
  'projects.sending': 'Sending…',
  'projects.reqPlaceholder': 'Describe the feature, scope, and expected outcome…',

  // Settings extra
  'settings.service.eyebrow': 'SERVICE',
  'settings.service.title': 'Runtime Status',
  'settings.remote.eyebrow': 'REMOTE PROFILES',
  'settings.remote.title': 'Saved Remote Connections',
  'settings.remote.add': 'Add Remote Connection',
  'settings.remote.empty': 'No remote connection profiles yet.',
  'settings.logs.eyebrow': 'RUNTIME LOGS',
  'settings.logs.title': 'Sidecar Runtime Logs',
  'settings.logs.empty': 'No logs yet',
}

const catalogs: Record<Locale, Record<I18nKey, string>> = {
  'zh-CN': zhCN,
  'en-US': enUS,
}

export function translate(
  locale: Locale | undefined,
  key: I18nKey,
  params?: Record<string, string | number>,
): string {
  const dict = catalogs[locale ?? 'zh-CN'] ?? zhCN
  let text = dict[key] ?? zhCN[key] ?? key
  if (params) {
    for (const [k, v] of Object.entries(params)) {
      text = text.replaceAll(`{${k}}`, String(v))
    }
  }
  return text
}
