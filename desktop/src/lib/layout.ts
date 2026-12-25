import { useEffect, useRef, useState, type RefObject } from 'react'

export const FALLBACK_VIEWPORT_WIDTH = 1440
export const FALLBACK_VIEWPORT_HEIGHT = 900

export const APP_SIDEBAR_WIDE = 256
export const APP_SIDEBAR_MEDIUM = 228
export const APP_SIDEBAR_COMPACT = 72
export const PAGE_PADDING_WIDE = 60
export const PAGE_PADDING_MEDIUM = 40
export const PAGE_PADDING_COMPACT = 30

export function appSidebarWidth(viewportWidth: number): number {
  if (viewportWidth <= 860) return APP_SIDEBAR_COMPACT
  if (viewportWidth <= 1080) return APP_SIDEBAR_MEDIUM
  return APP_SIDEBAR_WIDE
}

export function pagePaddingWidth(viewportWidth: number): number {
  if (viewportWidth <= 860) return PAGE_PADDING_COMPACT
  if (viewportWidth <= 1080) return PAGE_PADDING_MEDIUM
  return PAGE_PADDING_WIDE
}

export function contentWidth(viewportWidth: number): number {
  return Math.max(0, viewportWidth - appSidebarWidth(viewportWidth) - pagePaddingWidth(viewportWidth))
}

// Chat side panel -----------------------------------------------------------
export const CHAT_SIDE_MIN_VIEWPORT_WIDTH = 1280
export const CHAT_SIDE_MIN_WIDTH = 240
export const CHAT_SIDE_GAP = 18
export const CHAT_MAIN_MIN_WIDTH = 520

export function maxChatSidePanelWidth(viewportWidth: number): number {
  return Math.max(0, contentWidth(viewportWidth) - CHAT_SIDE_GAP - CHAT_MAIN_MIN_WIDTH)
}

export function clampChatSidePanelWidth(viewportWidth: number, width: number): number {
  const max = maxChatSidePanelWidth(viewportWidth)
  if (max < CHAT_SIDE_MIN_WIDTH) return max
  return Math.max(CHAT_SIDE_MIN_WIDTH, Math.min(width, max))
}

export function shouldShowChatSidePanel(viewportWidth: number, sidePanelWidth: number): boolean {
  if (viewportWidth <= CHAT_SIDE_MIN_VIEWPORT_WIDTH) return false
  return contentWidth(viewportWidth) - CHAT_SIDE_GAP - sidePanelWidth >= CHAT_MAIN_MIN_WIDTH
}

export function canShowChatSidePanel(viewportWidth: number): boolean {
  return viewportWidth > CHAT_SIDE_MIN_VIEWPORT_WIDTH
    && maxChatSidePanelWidth(viewportWidth) >= CHAT_SIDE_MIN_WIDTH
}

// Workspace panels ----------------------------------------------------------
export const WORKSPACE_LEFT_MIN_EXPANDED_VIEWPORT_WIDTH = 1100
export const WORKSPACE_LEFT_WIDE_WIDTH = 260
export const WORKSPACE_LEFT_MEDIUM_WIDTH = 220
export const WORKSPACE_LEFT_RAIL_WIDTH = 54
export const WORKSPACE_CENTER_MIN_WIDTH = 420
export const WORKSPACE_RIGHT_MIN_WIDTH = 320

export function workspaceGapWidth(viewportWidth: number): number {
  return viewportWidth <= 1180 ? 12 : 16
}

export function shouldExpandWorkspaceLeftPanel(viewportWidth: number): boolean {
  return viewportWidth >= WORKSPACE_LEFT_MIN_EXPANDED_VIEWPORT_WIDTH
}

export function workspaceLeftPanelWidth(viewportWidth: number, expanded: boolean): number {
  if (!expanded) return WORKSPACE_LEFT_RAIL_WIDTH
  return viewportWidth <= 1180 ? WORKSPACE_LEFT_MEDIUM_WIDTH : WORKSPACE_LEFT_WIDE_WIDTH
}

export function maxWorkspaceRightPanelWidth(viewportWidth: number, leftExpanded: boolean): number {
  const available = contentWidth(viewportWidth)
    - workspaceLeftPanelWidth(viewportWidth, leftExpanded)
    - workspaceGapWidth(viewportWidth) * 2
    - WORKSPACE_CENTER_MIN_WIDTH
  return Math.max(0, available)
}

export function clampWorkspaceRightPanelWidth(
  viewportWidth: number,
  width: number,
  leftExpanded: boolean,
): number {
  const max = maxWorkspaceRightPanelWidth(viewportWidth, leftExpanded)
  if (max < WORKSPACE_RIGHT_MIN_WIDTH) return 0
  return Math.max(WORKSPACE_RIGHT_MIN_WIDTH, Math.min(width, max))
}

export function canShowWorkspaceRightPanel(viewportWidth: number, leftExpanded: boolean): boolean {
  return maxWorkspaceRightPanelWidth(viewportWidth, leftExpanded) >= WORKSPACE_RIGHT_MIN_WIDTH
}

// Viewport hooks ------------------------------------------------------------
export function useViewportWidth(fallback: number = FALLBACK_VIEWPORT_WIDTH): number {
  const [width, setWidth] = useState(() => (typeof window === 'undefined' ? fallback : window.innerWidth))
  useEffect(() => {
    const update = () => setWidth(window.innerWidth)
    update()
    window.addEventListener('resize', update)
    return () => window.removeEventListener('resize', update)
  }, [])
  return width
}

export function useViewportHeight(fallback: number = FALLBACK_VIEWPORT_HEIGHT): number {
  const [height, setHeight] = useState(() => (typeof window === 'undefined' ? fallback : window.innerHeight))
  useEffect(() => {
    const update = () => setHeight(window.innerHeight)
    update()
    window.addEventListener('resize', update)
    return () => window.removeEventListener('resize', update)
  }, [])
  return height
}

export function useElementWidth<T extends HTMLElement>(): [RefObject<T | null>, number] {
  const ref = useRef<T | null>(null)
  const [width, setWidth] = useState(0)
  useEffect(() => {
    const node = ref.current
    if (!node) return
    const update = () => setWidth(node.getBoundingClientRect().width)
    update()
    if (typeof ResizeObserver === 'undefined') {
      window.addEventListener('resize', update)
      return () => window.removeEventListener('resize', update)
    }
    const observer = new ResizeObserver(update)
    observer.observe(node)
    return () => observer.disconnect()
  }, [])
  return [ref, width]
}
