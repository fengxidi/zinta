export interface ComposerKeyEventLike {
  key: string
  shiftKey?: boolean
  isComposing?: boolean
  keyCode?: number
}

export function isImeComposing(event: ComposerKeyEventLike, composing: boolean): boolean {
  return composing || event.isComposing === true || event.keyCode === 229
}

export function shouldSubmitOnComposerKey(event: ComposerKeyEventLike, composing: boolean): boolean {
  return event.key === 'Enter' && !event.shiftKey && !isImeComposing(event, composing)
}
