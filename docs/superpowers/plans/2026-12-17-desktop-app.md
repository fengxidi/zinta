# Agent Registry Desktop Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [x]`) syntax for tracking.

**Goal:** Build a Linux MVP desktop app that automatically runs a local Hub/Runner or connects to a remote Hub, launches local agents, and chats with them.

**Architecture:** Tauri 2 supervises one Go `agentctl desktop-service` sidecar. The sidecar runs either local Hub+SQLite+Runner or remote Hub Runner. React talks REST/NDJSON to the active Hub and uses Tauri commands for sidecar/profile/control operations.

**Tech Stack:** Go 1.26, Tauri 2, Rust, React, TypeScript, Vite, Zustand, SQLite.

**Spec:** `docs/superpowers/specs/2026-12-17-desktop-app-design.md`

## Global Constraints

- Linux first; do not add Windows/macOS-specific runner behavior.
- Remote UI auth is API Token; no GitHub/OIDC login in this MVP.
- Runner Key is profile-level; auto mode reuses or mints `scope=runner`, manual mode accepts a supplied key.
- Local service binds only `127.0.0.1:<ephemeral-port>`.
- Never pass tokens in process argv; temp sidecar config is mode `0600`.
- Do not reuse the Vue UI; React UI is independent.
- Do not modify existing protocol semantics or database schema unless required.

---

### Task 1: Go desktop sidecar and bootstrap

**Files:**
- Create: `internal/desktop/config.go`
- Create: `internal/desktop/bootstrap.go`
- Create: `internal/desktop/service.go`
- Create: `internal/desktop/service_test.go`
- Create: `internal/cli/desktop.go`
- Modify: `internal/cli/cli.go`

**Interfaces:**
- `desktop.LoadConfig(path string) (Config, error)`
- `desktop.Run(ctx context.Context, cfg Config, out io.Writer, log *slog.Logger) error`
- CLI command: `agentctl desktop-service --config <path> [--parent-stdin]`

- [x] Add config validation tests and local-service integration test.
- [x] Implement config loading, local token bootstrap with `0600`, HTTP server + Runner, remote-runner mode, and ready JSON output.
- [x] Wire the hidden `desktop-service` Cobra command and stdin-EOF cancellation.
- [x] Run `go test ./internal/desktop ./internal/cli -count=1`.

### Task 2: Tauri shell and sidecar supervision

**Files:**
- Create: `desktop/package.json`, `desktop/tsconfig.json`, `desktop/vite.config.ts`, `desktop/index.html`
- Create: `desktop/scripts/build-sidecar.mjs`
- Create: `desktop/src-tauri/Cargo.toml`, `desktop/src-tauri/build.rs`, `desktop/src-tauri/tauri.conf.json`
- Create: `desktop/src-tauri/src/main.rs`, `desktop/src-tauri/src/lib.rs`
- Create: `desktop/src-tauri/capabilities/default.json`

**Interfaces:**
- Commands: `start_local_service`, `start_remote_runner`, `stop_service`, `service_status`, `runner_control`, `load_profiles`, `save_profiles`, `pick_directory`.
- Sidecar config JSON matches `internal/desktop.Config`.

- [x] Implement secure config/profile writes (`0600`) and ready-line parsing.
- [x] Implement child process lifecycle, stdin keepalive, stdout/stderr event forwarding, and Unix-socket runner control.
- [x] Add Rust unit tests for ready parsing and profile serialization.
- [x] Run `cargo fmt --check`; run `cargo check` when Linux Tauri system dependencies are available.

### Task 3: React API layer and state

**Files:**
- Create: `desktop/src/types.ts`
- Create: `desktop/src/lib/api.ts`, `desktop/src/lib/ndjson.ts`, `desktop/src/lib/tauri.ts`, `desktop/src/lib/agentPresets.ts`
- Create: `desktop/src/store/useAppStore.ts`
- Create: `desktop/src/lib/ndjson.test.ts`, `desktop/src/lib/agentPresets.test.ts`

**Interfaces:**
- `HubClient` supports agents, sessions, turn events/cancel, streaming messages, and API keys.
- Store supports local activation, remote profile activation, quick-start creation, chat send/cancel, and key operations.

- [x] Implement NDJSON parser and test chunk boundaries/end frame.
- [x] Implement Agent presets and native config conversion with tests.
- [x] Implement typed Hub client and Zustand actions.
- [x] Run `npm test` and `npm run build`.

### Task 4: React MVP screens

**Files:**
- Create: `desktop/src/main.tsx`, `desktop/src/App.tsx`, `desktop/src/styles.css`
- Create: `desktop/src/components/Sidebar.tsx`, `TopBar.tsx`, `ChatView.tsx`, `AgentsView.tsx`, `KeysView.tsx`, `SettingsView.tsx`, `QuickStartDialog.tsx`, `ConnectionDialog.tsx`, `Markdown.tsx`, `Modal.tsx`

**Interfaces:**
- Uses the store in `useAppStore.ts`.
- Chat renders Markdown safely and exposes cancel/new/session history.

- [x] Build the mode-aware shell and local/remote status.
- [x] Build quick-start form for five agent types, auto/manual Runner Key, workdir picker, detect, create, reconcile and open chat.
- [x] Build chat history/streaming/cancel UI.
- [x] Build Agents, Keys, Settings and remote connection dialogs.
- [x] Run `npm test && npm run build`.

### Task 5: Integration verification and documentation

**Files:**
- Create/modify: `desktop/README.md`
- Modify: root `README.md`, `README.en.md`
- Add build targets to `Makefile` as needed.

- [x] Document `npm install`, `npm run tauri dev`, sidecar build, and Linux system dependencies.
- [x] Run Go tests, frontend tests/build, `gofmt`, `go vet`, `git diff --check`.
- [x] Smoke-test `agentctl desktop-service` with SQLite and the Tauri static frontend build.
- [x] Report any unavailable native build dependency explicitly.

## Completion Criteria

- `go test ./internal/... -count=1` passes.
- `go vet ./internal/... ./cmd/...` passes.
- `CGO_ENABLED=0 go build ./cmd/agentctl` passes.
- `npm test` and `npm run build` pass under `desktop/`.
- Tauri Rust code is formatted; native check is documented if WebKitGTK is unavailable.


## Completion Record

Implemented the Linux desktop MVP in the current workspace:

- Go sidecar: local Hub+SQLite+MCP+Runner, remote Hub Runner, local credential bootstrap, ready JSON Lines and parent-stdin shutdown.
- Tauri shell: single sidecar lifecycle, ready parsing, profile persistence, Runner control over Unix socket, Tauri HTTP plugin for CORS-free streaming requests, directory picker, single-instance handling.
- React UI: local/remote mode, Agent management, quick-start for five Agent types with automatic/manual Runner Key, chat/streaming/sessions/cancel, personal API Key management, settings and logs.
- Documentation: desktop README, root README links, design spec, this implementation plan, Makefile targets, and ignore rules.

Validation completed:

- `go test ./internal/... -count=1` passed.
- `go vet ./internal/... ./cmd/...` passed.
- `CGO_ENABLED=0 go build ./cmd/agentctl` passed.
- `npm test` and `npm run build` passed under `desktop/`.
- `cargo fmt --check` passed.
- Rust was upgraded to 1.100.1; Tauri Rust `2.13.1`, `@tauri-apps/api` `2.13.0`, and `@tauri-apps/cli` `2.13.1` are aligned. Repository-level `.cargo/config.toml` uses a sparse mirror instead of the broken global USTC source.
- Rust/Tauri sources type-checked with `cargo check --tests` using a temporary pkg-config shim because this container lacks GTK/WebKit development packages.
- Real `agentctl desktop-service --parent-stdin` smoke test passed: ready event, SQLite auth, mock Agent creation, Runner reconcile, streaming chat, and stdin-EOF shutdown.

Remaining environment dependency:

- Full native Tauri packaging (`npm run tauri build`) still requires Linux WebKitGTK/GTK/RSSVG development packages on the build host. No system packages were installed because this environment has no privilege escalation for apt.
