import usageGuide from '../../docs/usage.md?raw'

export type FeatureDocId = 'chat' | 'groups' | 'projects' | 'compare' | 'workspace' | 'agents' | 'settings'

export interface FeatureDoc {
  id: FeatureDocId
  title: string
  summary: string
  content: string
}

const FEATURE_META: ReadonlyArray<Omit<FeatureDoc, 'content'>> = [
  { id: 'chat', title: '对话', summary: '选择 Agent、管理会话、工具审批与模型切换' },
  { id: 'groups', title: '群聊', summary: '创建多 Agent 讨论、轮次评议与结论追问' },
  { id: 'projects', title: '项目组', summary: '负责人拆解需求、Git Worktree 实施、双层审查与人工验证' },
  { id: 'compare', title: '并行对比', summary: '同一提示并行运行多个 Agent 并比较结果' },
  { id: 'workspace', title: '工作区', summary: '本地 Git Worktree、Diff、文件浏览与终端' },
  { id: 'agents', title: 'Agents', summary: '快捷启动本机 Agent、筛选列表与编辑配置' },
  { id: 'settings', title: '设置与 API Keys', summary: '主题、连接、凭证和本地服务日志' },
]

const SECTION_HEADINGS: Record<string, FeatureDocId> = {
  '对话': 'chat',
  '群聊': 'groups',
  '项目组': 'projects',
  '并行对比': 'compare',
  '工作区': 'workspace',
  'Agents': 'agents',
  '设置与 API Keys': 'settings',
}

/** Split the bundled Markdown guide by its feature H2 headings. */
export function parseFeatureSections(markdown: string): Record<string, string> {
  const matches = [...markdown.matchAll(/^##\s+(.+?)\s*$/gm)]
  const sections: Record<string, string> = {}
  for (let index = 0; index < matches.length; index += 1) {
    const match = matches[index]
    const id = SECTION_HEADINGS[match[1].trim()]
    if (!id) continue
    const start = (match.index ?? 0) + match[0].length
    const end = matches[index + 1]?.index ?? markdown.length
    sections[id] = markdown.slice(start, end).trim()
  }
  return sections
}

const sections = parseFeatureSections(usageGuide)

export const featureDocs: FeatureDoc[] = FEATURE_META.map((meta) => ({
  ...meta,
  content: sections[meta.id] ?? '',
}))

/** Resolve a page name; legacy keys route to the combined Settings & API Keys guide. */
export function getFeatureDoc(page: string): FeatureDoc {
  const normalized = page === 'keys' ? 'settings' : page
  return featureDocs.find((doc) => doc.id === normalized) ?? featureDocs[0]
}
