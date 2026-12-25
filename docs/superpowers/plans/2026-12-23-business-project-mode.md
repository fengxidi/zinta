# Business Project Mode Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [x]`) syntax for tracking.

**Goal:** Add an explicit business project mode that runs tasks against a Runner-visible working directory, collects real deliverable paths, and reviews them without requiring a shared filesystem.

**Architecture:** Project groups select `software` or `business` explicitly. Business tasks receive a stable `workDir` and per-task `outputDir`; Runner sets the task process cwd to that output directory and scans regular files after a successful turn. The scanned paths travel back through the runner end frame, hubws, chatrunner, and project scheduler, where they are persisted as `deliverablePaths` and supplied to business reviewers without granting filesystem access.

**Tech Stack:** Go, WebSocket runner protocol, React/TypeScript desktop UI, Vitest.

**Spec:** `docs/superpowers/specs/2026-12-23-business-project-mode-design.md`

## Global Constraints

- Historical project groups without `projectType` must default to `software`.
- Business mode must never call Git for task branches, diff inspection, merge, or verification branches.
- Business mode reviewer turns must not receive a workspace `Workdir`.
- Runner artifact scans include only regular files under the task output directory; symlinks are ignored and paths are sorted, slash-separated relative paths.
- Existing software project mode behavior and tests must remain intact.
- No automatic commit or push is part of this plan.

---

### Task 1: Extend protocol and storage for business task context and deliverables

**Files:**
- Modify: `internal/protocol/project.go`
- Modify: `internal/store/projects.go`
- Modify: `internal/store/projects_test.go`

**Interfaces:**
- Produces: `ProjectTask.WorkDir string`, `ProjectTask.DeliverablePaths []string`
- Produces: cloned requirement tasks preserve `DeliverablePaths`
- Consumes: existing `ProjectGroup.ProjectType`, `ProjectTask.OutputDir`

- [x] **Step 1: Add failing serialization and clone tests**

In `internal/store/projects_test.go`, add a test that saves a requirement with a business task containing `WorkDir: "/work/business"`, `OutputDir: "outputs/req-1/T1"`, and `DeliverablePaths: []string{"report.xlsx", "charts/a.png"}`, then reloads and mutates the returned slice to prove store cloning does not share it.

- [x] **Step 2: Run the focused store test and observe failure**

Run: `GOCACHE=/tmp/zinta-go-cache go test ./internal/store -run TestProjectRequirementClonesBusinessDeliverables -count=1`
Expected: compile failure because `ProjectTask` lacks the new fields.

- [x] **Step 3: Add the protocol fields and deep-copy logic**

Add to `ProjectTask`:

```go
WorkDir          string   `json:"workDir,omitempty" gorm:"size:512"`
DeliverablePaths []string `json:"deliverablePaths,omitempty" gorm:"serializer:json;type:text"`
```

In `cloneProjectTask`, copy `DeliverablePaths` with `append([]string(nil), t.DeliverablePaths...)`.

- [x] **Step 4: Run the focused test**

Run: `GOCACHE=/tmp/zinta-go-cache go test ./internal/store -run TestProjectRequirementClonesBusinessDeliverables -count=1`
Expected: PASS.

---

### Task 2: Add a bounded, safe artifact scanner package

**Files:**
- Create: `internal/artifacts/scan.go`
- Create: `internal/artifacts/scan_test.go`

**Interfaces:**
- Produces: `artifacts.Scan(root string) ([]string, error)`
- Produces: `artifacts.MaxFiles = 1000`

- [x] **Step 1: Write failing scanner tests**

Cover:

1. nested regular files return sorted slash-separated relative paths;
2. symlinks to files or directories outside root are ignored;
3. a missing output directory returns an error;
4. scanning more than `MaxFiles` regular files returns an error.

- [x] **Step 2: Run scanner tests and observe failure**

Run: `GOCACHE=/tmp/zinta-go-cache go test ./internal/artifacts -count=1`
Expected: package or symbol missing.

- [x] **Step 3: Implement `artifacts.Scan`**

Use `filepath.WalkDir`, `os.Lstat`/`DirEntry.Type()` to ignore symlinks, collect only `d.Type().IsRegular()` entries, compute `filepath.Rel`, convert with `filepath.ToSlash`, sort, and enforce `MaxFiles`.

- [x] **Step 4: Run scanner tests**

Run: `GOCACHE=/tmp/zinta-go-cache go test ./internal/artifacts -count=1`
Expected: PASS.

---

### Task 3: Propagate artifact collection through runner, hubws, and chatrunner

**Files:**
- Modify: `internal/protocol/frame.go`
- Modify: `internal/runner/turns.go`
- Modify: `internal/runner/turns_test.go`
- Modify: `internal/hubws/stream.go`
- Modify: `internal/hubws/hub.go`
- Modify: `internal/hubws/discussion_test.go`
- Modify: `internal/chatrunner/chatrunner.go`
- Modify: `internal/chatrunner/chatrunner_test.go`

**Interfaces:**
- Produces: `Frame.CollectArtifacts bool`, `Frame.Artifacts []string`
- Produces: `hubws.ExecuteOptions.CollectArtifacts bool`
- Produces: `hubws.EndResult.Artifacts []string`
- Produces: `chatrunner.Request.CollectArtifacts bool`
- Produces: `chatrunner.EndState.Artifacts []string`

- [x] **Step 1: Add failing wire and end-state tests**

Add tests proving:

1. `ExecuteWithOptions(..., ExecuteOptions{Workdir: dir, CollectArtifacts: true})` sends `CollectArtifacts=true` to the peer;
2. a runner `FrameEnd` containing `Artifacts: []string{"report.xlsx"}` reaches `Stream.Wait().Artifacts`;
3. a chatrunner turn started with `CollectArtifacts: true` returns those artifacts in `Stream.Wait().Artifacts`.

- [x] **Step 2: Run focused tests and observe failure**

Run: `GOCACHE=/tmp/zinta-go-cache go test ./internal/hubws ./internal/chatrunner -run 'Artifacts|Collect' -count=1`
Expected: compile failures for missing fields or assertions fail.

- [x] **Step 3: Add frame and hubws fields**

Add `CollectArtifacts` to the execute portion of `protocol.Frame`, and `Artifacts []string` to the end portion. Add `CollectArtifacts` to `hubws.ExecuteOptions`, copy it into `FrameExecute`, add `Artifacts` to `hubws.endInfo` and `hubws.EndResult`, and pass `f.Artifacts` in `routeEnd`.

- [x] **Step 4: Implement runner scanning around execution**

In `runner.execTurn`, when `f.CollectArtifacts` is true:

- require non-empty `f.Workdir`;
- `os.MkdirAll(f.Workdir, 0o700)` before adapter execution;
- after a successful adapter stream and non-canceled context, call `artifacts.Scan(f.Workdir)`;
- send the returned list in the final `FrameEnd`.

If scanning fails, send `EndKindError` with `collect deliverables: ...`.

- [x] **Step 5: Propagate chatrunner end state**

Add `CollectArtifacts` to `chatrunner.Request` and `Artifacts` to `chatrunner.EndState`. Make `dispatch` return the hubws wait function. In `consume`, wait for the runner end result after the event channel closes, map runner end errors into turn failure, and copy `EndResult.Artifacts` into `EndState.Artifacts`. For HTTP-direct turns with `CollectArtifacts`, call `artifacts.Scan(req.Workdir)` directly.

- [x] **Step 6: Run focused tests**

Run: `GOCACHE=/tmp/zinta-go-cache go test ./internal/runner ./internal/hubws ./internal/chatrunner -run 'Artifacts|Collect|Workdir' -count=1`
Expected: PASS.

---

### Task 4: Persist and expose business deliverables in project orchestration

**Files:**
- Modify: `internal/project/service.go`
- Modify: `internal/project/scheduler.go`
- Modify: `internal/project/validation.go`
- Modify: `internal/project/requirements.go`
- Modify: `internal/project/service_test.go`

**Interfaces:**
- Consumes: `chatrunner.Request.CollectArtifacts`, `chatrunner.EndState.Artifacts`
- Produces: business tasks with `WorkDir`, `OutputDir`, `DeliverablePaths`
- Produces: business review prompts without filesystem access

- [x] **Step 1: Add failing business-flow tests**

Add `TestBusinessProjectRunsWithoutGitAndCollectsDeliverables` using a business group with `WorkspaceRoot: "/work/business"` and no repositories. The deterministic turn starter should return a business plan with one task and should record every `chatrunner.Request`. The test must assert:

- plan task has `WorkDir == "/work/business"`, `OutputDir == "outputs/<req>/T1"`, and no branch/worktree fields;
- developer request has `Workdir == "/work/business/outputs/<req>/T1"` and `CollectArtifacts == true`;
- the fake turn end carries `Artifacts: []string{"report.xlsx"}` and the persisted task has `DeliverablePaths == []string{"report.xlsx"}`;
- leader review and reviewer review requests both have empty `Workdir`;
- review prompts contain `report.xlsx` and explicitly say no shared directory access is needed;
- fake Git has zero create/inspect/merge/verify calls.

- [x] **Step 2: Run the business test and observe failure**

Run: `GOCACHE=/tmp/zinta-go-cache go test ./internal/project -run TestBusinessProjectRunsWithoutGitAndCollectsDeliverables -count=1`
Expected: failure on missing task fields/request flags/review prompt behavior.

- [x] **Step 3: Add artifact outcome to project turn collection**

Add `Deliverables []string` to `turnOutcome`. In `collectTurn`, copy `end.Artifacts` into `turnOutcome.Deliverables`. In `finishDeveloperTurn`, for business projects set `task.DeliverablePaths` from the outcome before saving.

- [x] **Step 4: Normalize business task context**

In `normalizeBusinessPlan`:

- reject unsafe task IDs that contain `/`, `\`, NUL, or equal `.`/`..`;
- set `WorkDir = normalizeWorkspaceRoot(g.WorkspaceRoot)`;
- set `OutputDir = "outputs/" + requirementID + "/" + task.ID`;
- clear `WorktreePath`, `BaseBranch`, `BranchName`, `RepositoryID`.

Add matching task-ID validation in the structured plan parser where task IDs are normalized.

- [x] **Step 5: Update business dispatch and review prompts**

In `startTaskTurnLocked`, for business tasks set the runner `Workdir` to `joinWorkspacePath(group.WorkspaceRoot, task.OutputDir)` and `CollectArtifacts: true`. Keep `task.WorkDir` as the logical input root.

In `startLeaderTurnLocked`, do not pass `Workdir` for business projects. In `startReviewTurnLocked`, keep `Workdir` empty for business projects.

Update `developerPrompt` to present `workspaceRoot` as the input directory and the absolute output directory as the task-owned write target. Update `reviewPrompt` for business projects to say there is no Git diff and no filesystem access requirement, then include the actual `task.DeliverablePaths` list. Do not ask the review Agent to inspect files.

- [x] **Step 6: Keep active-group edits coherent**

In `validateGroupChangeDuringActive`, reject `projectType` changes and business `workspaceRoot` changes while a requirement is active. For business tasks, verify only that the assignee remains a developer, not that a repository exists.

- [x] **Step 7: Run project tests**

Run: `GOCACHE=/tmp/zinta-go-cache go test ./internal/project -count=1`
Expected: PASS, including the new business-flow test and existing software-flow tests.

---

### Task 5: Update desktop project configuration and requirement UI

**Files:**
- Modify: `desktop/src/lib/projectGroups.ts`
- Modify: `desktop/src/lib/projectGroups.test.ts`
- Modify: `desktop/src/components/project/ProjectGroupDialog.tsx`
- Modify: `desktop/src/components/project/RequirementPanel.tsx`
- Modify: `desktop/src/components/project/projectUI.test.tsx`

**Interfaces:**
- Consumes: `ProjectType`, `ProjectTask.workDir`, `ProjectTask.deliverablePaths`
- Produces: business-mode project dialog and task/verification presentation

- [x] **Step 1: Extend TypeScript types and add failing UI tests**

Add `workDir?: string` and `deliverablePaths?: string[]` to `ProjectTask`. Add tests that:

1. `ProjectGroupDialog` renders a `projectType` selector and defaults to `software`;
2. selecting `business` shows `业务工作目录` and hides `远程地址`, `默认分支`, `集成分支` and `最终 worktree`;
3. a business requirement task card shows `outputDir` and `report.xlsx` and does not show a repository or branch;
4. the verifying panel for a business requirement lists output directories and deliverables without a verification branch.

- [x] **Step 2: Run desktop tests and observe failure**

Run: `npm test -- --run src/components/project/projectUI.test.tsx src/lib/projectGroups.test.ts` in `desktop/`
Expected: failing assertions for missing project type UI and business fields.

- [x] **Step 3: Make project type explicit in the dialog**

Initialize `projectType` from `group?.projectType || 'software'`, include it in `ProjectGroupConfig`, render the selector in section 01, and when saving business groups send `repositories: []`, `environments: []`, and no developer repository bindings.

For business mode:

- hide the repository section;
- label the workspace input `业务工作目录`;
- remove repository, project-subpath, and worktree controls from developer assignments;
- keep only Agent selection/creation controls for developers.

- [x] **Step 4: Adapt plan editing and task rendering**

In `RequirementPanel`, define `business = group.projectType === 'business'`. For business:

- developer options come from all developer members/proposals, not repository bindings;
- plan tasks have no repository selector and initialize with empty `repositoryId`;
- task cards show `workDir`, `outputDir`, and `deliverablePaths`;
- hide repository, branch, worktree, commit, and diff facts.

In the verifying section, for business projects list each task's output directory and deliverables. Do not render verification branches.

- [x] **Step 5: Run desktop tests and build**

Run: `npm test` and `npm run build` in `desktop/`
Expected: all tests and TypeScript/Vite build pass.

---

### Task 6: Update focused documentation and run full verification

**Files:**
- Modify: `desktop/README.md`
- Modify: `desktop/docs/usage.md`
- Modify: `docs/superpowers/specs/2026-12-19-project-group-orchestration-design.md` (add extension link only)
- Tests: all Go and desktop tests

- [x] **Step 1: Document the two modes in user-facing docs**

Add a concise section describing software vs business project mode, business directory/output behavior, remote reviewer behavior, and manual verification. Update the existing project-group spec with a link to the new business-mode spec.

- [x] **Step 2: Run formatting and focused Go tests**

Run:

```bash
gofmt -w internal/cmd internal 2>/dev/null || gofmt -w internal
GOCACHE=/tmp/zinta-go-cache go test ./internal/project ./internal/runner ./internal/hubws ./internal/chatrunner ./internal/store ./internal/protocol -count=1
```

Expected: all packages pass.

- [x] **Step 3: Run desktop verification**

Run:

```bash
cd desktop
npm test
npm run build
```

Expected: all 175+ tests pass and production build succeeds.

- [x] **Step 4: Run full Go verification**

Run: `GOCACHE=/tmp/zinta-go-cache go test ./internal/... -count=1`
Expected: PASS. If the sandbox blocks localhost test listeners, rerun with escalation rather than treating it as a code failure.

- [x] **Step 5: Check the final diff**

Run:

```bash
git diff --check
git status --short
git diff --stat
```

Expected: no whitespace errors; only intended project-mode, runner artifact, store, protocol, and desktop changes plus the new design and plan documents.
