import type { ReactNode, SVGProps } from 'react'

export type IconName =
  | 'chat'
  | 'agents'
  | 'key'
  | 'settings'
  | 'plus'
  | 'globe'
  | 'refresh'
  | 'search'
  | 'play'
  | 'edit'
  | 'trash'
  | 'close'
  | 'check'
  | 'terminal'
  | 'workspace'
  | 'folder'
  | 'file'
  | 'paperclip'
  | 'book'
  | 'git-branch'
  | 'chevron-right'
  | 'merge'
  | 'compare'
  | 'shield'
  | 'chevron-down'
  | 'send'
  | 'arrow-up'
  | 'sun'
  | 'moon'
  | 'star'
  | 'overview'
  | 'panel'

const paths: Record<IconName, ReactNode> = {
  chat: <><path d="M5 6.5A2.5 2.5 0 0 1 7.5 4h9A2.5 2.5 0 0 1 19 6.5v7a2.5 2.5 0 0 1-2.5 2.5H10l-4.2 3.2a.6.6 0 0 1-.96-.48V16.4A2.5 2.5 0 0 1 3 14V8" /><path d="M8 9h8M8 12h5" /></>,
  agents: <><rect x="4" y="4" width="6" height="6" rx="1.5" /><rect x="14" y="4" width="6" height="6" rx="1.5" /><rect x="9" y="14" width="6" height="6" rx="1.5" /><path d="M7 10v2h10v-2M12 12v2" /></>,
  key: <><circle cx="8" cy="15" r="3.2" /><path d="m10.4 12.6 8.1-8.1M15.5 7.5l2 2M13 10l1.8 1.8" /></>,
  settings: <><path d="M4 7h6M14 7h6M4 17h3M11 17h9M4 12h10M18 12h2" /><circle cx="12" cy="7" r="2" /><circle cx="9" cy="17" r="2" /><circle cx="16" cy="12" r="2" /></>,
  plus: <path d="M12 5v14M5 12h14" />,
  globe: <><circle cx="12" cy="12" r="8.5" /><path d="M3.8 12h16.4M12 3.5c2.4 2.3 3.6 5.1 3.6 8.5s-1.2 6.2-3.6 8.5c-2.4-2.3-3.6-5.1-3.6-8.5S9.6 5.8 12 3.5Z" /></>,
  refresh: <><path d="M19 7.5V4m0 0h-3.5M19 4l-3.1 3.1A7.5 7.5 0 1 0 19.3 13" /></>,
  search: <><circle cx="10.5" cy="10.5" r="6.5" /><path d="m15.5 15.5 4 4" /></>,
  play: <path d="m9 7 8 5-8 5V7Z" />,
  edit: <><path d="m5 16-.8 3.8L8 19l10.5-10.5-3-3L5 16Z" /><path d="m13.5 7.5 3 3" /></>,
  trash: <><path d="M5.5 7h13M9 7V4.5h6V7M7 7l.8 12h8.4L17 7M10 10.5v5M14 10.5v5" /></>,
  close: <path d="m6 6 12 12M18 6 6 18" />,
  check: <path d="m5 12.5 4.2 4.2L19 7" />,
  terminal: <><path d="m5 7 4.5 5L5 17M11 17h8" /></>,
  workspace: <><circle cx="6" cy="6" r="2" /><circle cx="6" cy="18" r="2" /><circle cx="18" cy="8" r="2" /><path d="M6 8v8M8 8h4a4 4 0 0 0 4-4" /><path d="M8 18h4a4 4 0 0 0 4-4v-4" /></>,
  folder: <><path d="M3.5 7.5A1.5 1.5 0 0 1 5 6h4l2 2h8a1.5 1.5 0 0 1 1.5 1.5v8A1.5 1.5 0 0 1 19 19H5a1.5 1.5 0 0 1-1.5-1.5v-10Z" /><path d="M3.5 10h17" /></>,
  file: <><path d="M6 3.5h7l5 5V20a.5.5 0 0 1-.5.5h-11A.5.5 0 0 1 6 20V3.5Z" /><path d="M13 3.5v5h5" /></>,
  paperclip: <path d="m8 12.5 6.2-6.2a2.5 2.5 0 0 1 3.5 3.5l-7.4 7.4a4 4 0 0 1-5.7-5.7l7.5-7.5" />,
  book: <><path d="M12 6.5C10.4 5.2 8.4 4.5 6 4.5H4v13h2c2.4 0 4.4.7 6 2 1.6-1.3 3.6-2 6-2h2v-13h-2c-2.4 0-4.4.7-6 2Z" /><path d="M12 6.5v13" /></>,
  'git-branch': <><circle cx="6" cy="5" r="2" /><circle cx="6" cy="19" r="2" /><circle cx="18" cy="7" r="2" /><path d="M6 7v10M8 8h4a4 4 0 0 0 4-4v1" /><path d="M18 9v2a4 4 0 0 1-4 4H8" /></>,
  'chevron-right': <path d="m9 6 6 6-6 6" />,
  merge: <><circle cx="7" cy="5" r="2" /><circle cx="7" cy="19" r="2" /><circle cx="17" cy="12" r="2" /><path d="M7 7v10M9 7h2a4 4 0 0 1 4 4v0M9 17h2a4 4 0 0 0 4-4v-1" /></>,
  compare: <><rect x="3.5" y="4" width="7" height="16" rx="1.5" /><rect x="13.5" y="4" width="7" height="16" rx="1.5" /><path d="M7 9h0M17 15h0" /></>,
  shield: <><path d="M12 3.5 19 6v5.4c0 4.4-2.8 7.7-7 9.1-4.2-1.4-7-4.7-7-9.1V6l7-2.5Z" /><path d="m9 12 2 2 4-4" /></>,
  'chevron-down': <path d="m7 9 5 5 5-5" />,
  send: <><path d="m4 12 15-7-4 15-4-6-7-2Z" /><path d="m11 14 8-9" /></>,
  'arrow-up': <path d="M12 19V5M6 11l6-6 6 6" />,
  sun: <><circle cx="12" cy="12" r="3.5" /><path d="M12 2.8v2M12 19.2v2M2.8 12h2M19.2 12h2M5.5 5.5l1.4 1.4M17.1 17.1l1.4 1.4M18.5 5.5l-1.4 1.4M6.9 17.1l-1.4 1.4" /></>,
  moon: <path d="M20 15.2A8.5 8.5 0 0 1 8.8 4 8.5 8.5 0 1 0 20 15.2Z" />,
  star: <path d="m12 3.6 2.6 5.3 5.8.8-4.2 4.1 1 5.8-5.2-2.7-5.2 2.7 1-5.8-4.2-4.1 5.8-.8L12 3.6Z" />,
  overview: <><rect x="4" y="4" width="16" height="16" rx="2" /><path d="M8 8h8M8 12h8M8 16h5" /></>,
  panel: <><rect x="4" y="4" width="16" height="16" rx="2" /><path d="M14.5 4v16" /></>,
}

interface IconProps extends SVGProps<SVGSVGElement> {
  name: IconName
  size?: number
}

export function Icon({ name, size = 18, ...props }: IconProps) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.8"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      {...props}
    >
      {paths[name]}
    </svg>
  )
}
