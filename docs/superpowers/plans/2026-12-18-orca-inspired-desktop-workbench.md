# Orca-inspired Desktop Workbench Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add local Git Worktree management, real PTY terminals, and multi-Agent parallel comparison to Agent Registry Desktop without changing Hub authority or protocols.

**Architecture:** Tauri/Rust commands own local Git and PTY operations; React views present worktrees, diffs, terminals, and concurrent agent runs. Agent execution continues through the existing Hub REST/NDJSON client, so local/remote permissions and approvals remain unchanged.

**Tech Stack:** Tauri 2, Rust, React 19, TypeScript, Zustand, xterm.js, Git CLI, Linux `script(1)`.

**Spec:** `docs/superpowers/specs/2026-12-18-orca-inspired-desktop-workbench.md`

## Global Constraints

- Linux only for this iteration; do not add macOS/Windows branches.
- Hub remains the only authority for Agents, Sessions, Turns, and approvals.
- Never send local filesystem paths, Diff content, or terminal output to the Hub.
- Git commands must not use shell interpolation.
- Worktree creation must stay under the app data directory.
- Merge must require a clean target and must never auto-commit or force overwrite.
- Preserve all existing uncommitted MCP and theme work; do not commit unless asked.

---

### Task 1: Rust Worktree and Diff Commands

**Files:**
- Create: `desktop/src-tauri/src/workspace.rs`
- Modify: `desktop/src-tauri/src/lib.rs`
- Test: inline `#[cfg(test)]` in `workspace.rs`

**Interfaces:**
- Produces:
  - `git_workspace_open(repo_path: String) -> Result<GitWorkspace, String>`
  - `git_worktree_create(app: AppHandle, repo_path: String, branch: String, base: Option<String>) -> Result<GitWorktree, String>`
  - `git_worktree_remove(path: String, force: bool) -> Result<(), String>`
  - `git_diff_snapshot(path: String) -> Result<GitDiffSnapshot, String>`
  - `git_merge_into(source_path: String, target_path: String) -> Result<GitMergeResult, String>`
  - `git_merge_abort(target_path: String) -> Result<(), String>`

- [ ] **Step 1: Define serializable response types and parsers**

Create `workspace.rs` with `GitWorktree`, `GitWorkspace`, `GitDiffFile`, `GitDiffSnapshot`, `GitMergeResult`, and pure parsers for `git worktree list --porcelain`, `git status --porcelain=v1 --branch`, and `git diff --numstat`.

- [ ] **Step 2: Add Rust parser tests**

Test porcelain worktree parsing with main + linked worktree entries, detached HEAD, branch names with slashes, and numstat binary files. Test branch validation rejects `-bad`, `a..b`, and empty values.

- [ ] **Step 3: Implement safe command execution**

Use `Command::new("git")`, canonicalize repo paths, run `git rev-parse --show-toplevel`, and pass arguments individually. For creation, validate with `git check-ref-format --branch`, derive a safe destination under `app_data_dir()/worktrees/<repo>/<slug>`, and run `git worktree add -b <branch> <dest> <base-or-HEAD>`.

- [ ] **Step 4: Implement Diff and Merge**

`git_diff_snapshot` combines `git status --porcelain=v1 --branch`, `git diff --numstat HEAD`, and `git diff --no-ext-diff --no-color --unified=3 HEAD`; cap patch at 2 MiB. `git_merge_into` checks target status is clean, resolves source branch, runs `git merge --no-edit <branch>`, and parses `git diff --name-only --diff-filter=U` on conflicts. `git_merge_abort` runs `git merge --abort`.

- [ ] **Step 5: Register commands**

Declare `mod workspace;` in `lib.rs` and add all six commands to `tauri::generate_handler!`.

- [ ] **Step 6: Verify**

Run: `cargo test --manifest-path desktop/src-tauri/Cargo.toml workspace::tests`
Expected: PASS.

---

### Task 2: Rust PTY Terminal Commands

**Files:**
- Create: `desktop/src-tauri/src/terminal.rs`
- Modify: `desktop/src-tauri/Cargo.toml`
- Modify: `desktop/src-tauri/src/lib.rs`

**Interfaces:**
- Consumes: existing Tauri `AppHandle` and `Emitter`.
- Produces:
  - `terminal_start(app: AppHandle, manager: State<'_, TerminalManager>, cwd: String) -> Result<TerminalStartResult, String>`
  - `terminal_write(manager: State<'_, TerminalManager>, id: String, data: String) -> Result<(), String>`
  - `terminal_resize(manager: State<'_, TerminalManager>, id: String, cols: u16, rows: u16) -> Result<(), String>`
  - `terminal_stop(manager: State<'_, TerminalManager>, id: String) -> Result<(), String>`
  - event name `terminal-output` with `{ id, data }`.

- [ ] **Step 1: Implement terminal manager**

Add `base64 = "0.22"` to `Cargo.toml`. The manager stores child, stdin, cwd, cols, and rows in `Arc<Mutex<HashMap<String, TerminalSession>>>`. Generate IDs with process id + monotonic counter.

- [ ] **Step 2: Start a real PTY through Linux `script`**

Resolve `$SHELL` only when it is an existing absolute executable, otherwise `/bin/bash`. Spawn `script -qfec "<shell> -il" /dev/null` with `current_dir(cwd)` and piped stdin/stdout/stderr. Read stdout in chunks and emit base64 `terminal-output` events. Ensure `Drop`/app exit calls `stop_all`.

- [ ] **Step 3: Raw input, resize bookkeeping, and stop**

`terminal_write` decodes UTF-8 and writes exact bytes to stdin. `terminal_resize` validates non-zero bounds and records size. `terminal_stop` removes and kills/waits child.

- [ ] **Step 4: Register state and commands**

Manage `TerminalManager` in `lib.rs`, register commands, and stop all terminals on app exit.

- [ ] **Step 5: Verify**

Run: `cargo test --manifest-path desktop/src-tauri/Cargo.toml terminal::tests`
Expected: PASS. Then `cargo check --manifest-path desktop/src-tauri/Cargo.toml`.

---

### Task 3: Frontend Tauri Bindings and Types

**Files:**
- Modify: `desktop/src/types.ts`
- Modify: `desktop/src/lib/tauri.ts`
- Create: `desktop/src/lib/workspace.ts`
- Test: `desktop/src/lib/workspace.test.ts`

**Interfaces:**
- Produces TypeScript types `GitWorkspace`, `GitWorktree`, `GitDiffSnapshot`, `GitMergeResult`, `TerminalStartResult`.
- Produces wrappers:
  - `openGitWorkspace(repoPath)`
  - `createGitWorktree(repoPath, branch, base?)`
  - `removeGitWorktree(path, force?)`
  - `loadGitDiff(path)`
  - `mergeGitWorktree(sourcePath, targetPath)`
  - `abortGitMerge(targetPath)`
  - `startTerminal(cwd)`, `writeTerminal(id, data)`, `resizeTerminal(id, cols, rows)`, `stopTerminal(id)`, `onTerminalOutput(callback)`

- [ ] **Step 1: Add response types and pure display helpers**

Add `displayBranch`, `shortHead`, `changeSummary`, and `splitPatch` helpers in `workspace.ts`; test branch/HEAD formatting and empty diff behavior.

- [ ] **Step 2: Add Tauri wrappers**

Wrap all Rust commands using `invoke` and `listen`; require desktop runtime only for terminal/worktree commands.

- [ ] **Step 3: Verify**

Run: `npm test -- --run desktop/src/lib/workspace.test.ts` from `desktop`.
Expected: PASS.

---

### Task 4: Workspace Page and Terminal Pane

**Files:**
- Create: `desktop/src/components/WorkspaceView.tsx`
- Create: `desktop/src/components/TerminalPane.tsx`
- Modify: `desktop/src/components/QuickStartDialog.tsx`
- Modify: `desktop/src/components/Sidebar.tsx`
- Modify: `desktop/src/components/TopBar.tsx`
- Modify: `desktop/src/App.tsx`
- Modify: `desktop/src/styles.css`
- Modify: `desktop/package.json`

**Interfaces:**
- Consumes: Task 3 wrappers; existing `pickDirectory`, `useAppStore`, and `QuickStartDialog`.
- Produces: `WorkspaceView({ onQuickStart })`, `TerminalPane({ cwd, active })`.

- [ ] **Step 1: Add xterm dependencies**

Add `@xterm/xterm` and `@xterm/addon-fit`; render terminal with a theme derived from current CSS variables.

- [ ] **Step 2: Implement Worktree workflow**

Repository picker; persisted recent repo path; worktree list; create form; delete confirm; diff file list and patch; merge-to-main confirm; conflict banner and abort; “在此启动 Agent” sets Quick Start workdir.

- [ ] **Step 3: Implement terminal pane**

Start PTY for selected worktree, fit xterm to container, send `onData` to `terminal_write`, subscribe to `terminal-output`, and stop on unmount/cwd change.

- [ ] **Step 4: Wire navigation and Quick Start prefill**

Add `workspace` page to Sidebar/TopBar/App and optional `initialWorkdir` prop to QuickStartDialog. Preserve current quick-start flow.

- [ ] **Step 5: Add responsive styles**

Follow existing theme tokens; no hard-coded theme-specific colors except xterm ANSI palette. Ensure 1024px layout and keyboard focus states.

- [ ] **Step 6: Verify**

Run: `npm test -- --run`, `npm run build` from `desktop`.
Expected: PASS.

---

### Task 5: Multi-Agent Parallel Compare

**Files:**
- Create: `desktop/src/components/CompareView.tsx`
- Modify: `desktop/src/store/useAppStore.ts`
- Modify: `desktop/src/lib/api.ts`
- Modify: `desktop/src/App.tsx`
- Modify: `desktop/src/components/Sidebar.tsx`
- Modify: `desktop/src/components/TopBar.tsx`
- Modify: `desktop/src/styles.css`
- Test: `desktop/src/lib/compare.test.ts`

**Interfaces:**
- Consumes: `HubClient.streamAgentMessage`, `HubClient.decideApproval`, `HubClient.cancelTurn`, `applyChatEvent`.
- Produces: `CompareRun` state type and `createCompareRun(agentId)` pure helper; `hubClientForCurrentState()` exported from store; `CompareView({ onOpenAgentSession, onOpenWorkspace })`.

- [ ] **Step 1: Add compare state helpers and tests**

Create pure helper that initializes an empty assistant message for each selected agent and apply events through `applyChatEvent`. Test event application, approval resolution, and independent pane updates.

- [ ] **Step 2: Implement concurrent runs**

On submit, require at least two selected online agents and a non-empty prompt. Start one `streamAgentMessage` per selected agent concurrently, each with its own session. Update only that pane using `applyChatEvent`; store turn/session IDs from `onMeta`.

- [ ] **Step 3: Add pane controls and approvals**

Each pane has its own stop button and inline `ApprovalDialog`. Submit decisions through the corresponding client and Turn ID. Show elapsed time and terminal status.

- [ ] **Step 4: Connect result actions**

Expose `hubClientForCurrentState` for the component. Add store method `openAgentSession(agentId, sessionId)` that selects the Agent, loads its sessions, and opens the session. Add `openWorkspacePath(path)` to set the workspace selection and navigate to the workspace page.

- [ ] **Step 5: Add responsive grid styles**

Use 2 columns above 1180px, 1 column below 900px. Preserve existing theme tokens and reduced-motion behavior.

- [ ] **Step 6: Verify**

Run: `npm test -- --run`, `npm run build` from `desktop`.
Expected: PASS.

---

### Task 6: Documentation and End-to-End Verification

**Files:**
- Modify: `README.md`
- Modify: `README.en.md`
- Modify: `desktop/README.md`
- Modify: `docs/technical-design.md`
- Modify: `docs/usage.md`
- Modify: `docs/usage.en.md`

- [ ] **Step 1: Document the new local workspace workflow**

Describe repo selection, worktree creation, quick start, diff/merge, terminal, and parallel compare, explicitly noting that workspace operations remain local in remote mode.

- [ ] **Step 2: Run formatting and static checks**

Run:
- `cargo fmt --manifest-path desktop/src-tauri/Cargo.toml -- --check`
- `cargo test --manifest-path desktop/src-tauri/Cargo.toml`
- `cargo check --manifest-path desktop/src-tauri/Cargo.toml`
- `cd desktop && npm test -- --run && npm run build`
- `GOCACHE=/tmp/agent-registry-go-cache go test ./... -count=1`
- `git diff --check`

- [ ] **Step 3: Manual smoke test**

Open the Tauri app, select this repository, create a temporary worktree, open the terminal, run `pwd`, inspect a modified file Diff, start a two-Agent comparison, verify each pane streams and approvals stay local, then remove the temporary worktree.
