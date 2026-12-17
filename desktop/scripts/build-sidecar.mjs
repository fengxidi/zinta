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

const outDir = join(desktopDir, 'src-tauri', 'binaries')
mkdirSync(outDir, { recursive: true })
const out = join(outDir, `agentctl-${target}`)
execFileSync('go', ['build', '-trimpath', '-o', out, './cmd/agentctl'], {
  cwd: repoDir,
  stdio: 'inherit',
  env: { ...process.env, CGO_ENABLED: '0' },
})
console.log(`built sidecar: ${out}`)
