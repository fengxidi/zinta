#!/usr/bin/env node
import { execFileSync } from 'node:child_process'
import { mkdirSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { dirname, join, resolve } from 'node:path'

const here = dirname(fileURLToPath(import.meta.url))
const desktopDir = resolve(here, '..')
const repoDir = resolve(desktopDir, '..')
const rustInfo = execFileSync('rustc', ['-vV'], { encoding: 'utf8' })
const target = rustInfo.match(/^host:\s*(.+)$/m)?.[1]?.trim()
if (!target) throw new Error('could not determine Rust host target triple')
const version = process.env.ZINTA_VERSION || process.env.VERSION || '0.1.0-dev'

const outDir = join(desktopDir, 'src-tauri', 'binaries')
mkdirSync(outDir, { recursive: true })
const out = join(outDir, `zinta-${target}`)
execFileSync('go', [
  'build',
  '-trimpath',
  '-ldflags', `-s -w -X zinta/internal/protocol.Version=${version}`,
  '-o',
  out,
  './cmd/zinta',
], {
  cwd: repoDir,
  stdio: 'inherit',
  env: { ...process.env, CGO_ENABLED: '0' },
})
console.log(`built sidecar: ${out}`)
