export type ImagePathConverter = (path: string) => string

const REMOTE_OR_INLINE = /^(?:https?:|data:|blob:|asset:|\/\/)/i

/** Resolve Markdown image sources, including absolute/local paths returned by coding agents. */
export function resolveImageSource(
  src: string,
  baseDir = '',
  convert: ImagePathConverter = (path) => path,
): string {
  const value = src.trim()
  if (!value || REMOTE_OR_INLINE.test(value)) return value

  let path = value
  if (/^file:/i.test(value)) {
    try {
      const url = new URL(value)
      path = decodeURIComponent(url.pathname)
      if (/^\/[A-Za-z]:\//.test(path)) path = path.slice(1)
    } catch {
      return value
    }
  } else if (/^[A-Za-z]:[\\/]/.test(value) || value.startsWith('/')) {
    path = value
  } else if (baseDir && !value.startsWith('#') && !value.startsWith('?')) {
    path = `${baseDir.replace(/[\\/]+$/, '')}/${value.replace(/^\.?[\\/]+/, '')}`
  } else {
    return value
  }

  return convert(path)
}
