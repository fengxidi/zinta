import { describe, expect, it } from 'vitest'
import { shouldShowChatSidePanel } from './layout'

describe('chat side panel visibility', () => {
  it('hides the panel on narrow windows instead of squeezing the conversation', () => {
    expect(shouldShowChatSidePanel(1280, 292)).toBe(false)
    expect(shouldShowChatSidePanel(1100, 292)).toBe(false)
    expect(shouldShowChatSidePanel(960, 240)).toBe(false)
  })

  it('keeps the panel visible when the conversation still has room', () => {
    expect(shouldShowChatSidePanel(1281, 292)).toBe(true)
    expect(shouldShowChatSidePanel(1600, 480)).toBe(true)
  })

  it('hides a widened panel when the remaining conversation width is too small', () => {
    expect(shouldShowChatSidePanel(1400, 720)).toBe(false)
    expect(shouldShowChatSidePanel(1600, 720)).toBe(true)
  })
})

import {
  clampChatSidePanelWidth,
  clampWorkspaceRightPanelWidth,
  canShowWorkspaceRightPanel,
  shouldExpandWorkspaceLeftPanel,
  shouldShowChatSidePanel as shouldShowChatSidePanel2,
} from './layout'

describe('responsive layout limits', () => {
  it('clamps the chat side panel instead of letting it squeeze the conversation', () => {
    expect(clampChatSidePanelWidth(1400, 720)).toBe(546)
    expect(shouldShowChatSidePanel2(1400, clampChatSidePanelWidth(1400, 720))).toBe(true)
    expect(shouldShowChatSidePanel2(1280, 240)).toBe(false)
    expect(clampChatSidePanelWidth(2560, 2000)).toBe(1706)
  })

  it('auto-collapses the workspace project panel on narrow windows', () => {
    expect(shouldExpandWorkspaceLeftPanel(1099)).toBe(false)
    expect(shouldExpandWorkspaceLeftPanel(1100)).toBe(true)
  })

  it('hides or clamps the workspace right panel based on remaining conversation width', () => {
    expect(canShowWorkspaceRightPanel(1280, true)).toBe(false)
    expect(clampWorkspaceRightPanelWidth(1280, 480, true)).toBe(0)
    expect(canShowWorkspaceRightPanel(1440, true)).toBe(true)
    expect(clampWorkspaceRightPanelWidth(1440, 480, true)).toBe(412)
    expect(clampWorkspaceRightPanelWidth(1440, 700, false)).toBe(618)
    expect(clampWorkspaceRightPanelWidth(1600, 480, true)).toBe(480)
    expect(clampWorkspaceRightPanelWidth(1720, 760, true)).toBe(692)
    expect(clampWorkspaceRightPanelWidth(1280, 480, false)).toBe(458)
    expect(clampWorkspaceRightPanelWidth(1400, 480, false)).toBe(480)
    expect(clampWorkspaceRightPanelWidth(1200, 480, false)).toBe(378)
    expect(clampWorkspaceRightPanelWidth(2560, 1600, false)).toBe(1600)
  })
})
