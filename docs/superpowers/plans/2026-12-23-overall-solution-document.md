# Overall Solution Document Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [x]`) syntax for tracking.

**Goal:** Add a human-confirmed overall solution document phase between requirement confirmation and task planning, and inject the confirmed document into planning, execution, and review prompts.

**Architecture:** Store the Markdown document and its confirmation metadata on `ProjectRequirement`; introduce solution-planning/pending workflow states and a `confirm-solution` API. After confirmation, the leader's plan turn and all developer/reviewer turns receive the confirmed document; each normalized task records the document version.

**Tech Stack:** Go, existing Hub/store/project service, React/TypeScript desktop UI, Vitest.

**Spec:** `docs/superpowers/specs/2026-12-23-overall-solution-document-design.md`

## Global Constraints

- New state names: `solution_planning`, `solution_pending`, phase `leader_solution`.
- Maximum confirmed document size: 64 KiB UTF-8 bytes.
- ConfirmSpec must start the solution stage, not the task plan stage.
- ConfirmPlan/UpdatePlan must require a confirmed non-empty solution document for new flow.
- Existing historical requirements without a solution document must still deserialize; old completed/executing requirements are not migrated.
- Business reviewers must still receive no Workdir and no filesystem access.
- Do not commit or push unless the user explicitly asks.

---

### Task 1: Add protocol, status, storage, and UI-facing types

**Files:**
- Modify: `internal/protocol/project.go`
- Modify: `internal/store/projects.go`
- Modify: `desktop/src/lib/projectGroups.ts`
- Test: `internal/store/projects_test.go`

**Interfaces:**
- Produces constants: `RequirementStatusSolutionPlanning`, `RequirementStatusSolutionPending`, `ProjectPhaseLeaderSolution`.
- Produces `ProjectRequirement.SolutionDocument string`, `SolutionVersion int`, `SolutionError string`, `SolutionConfirmedAt *time.Time`.
- Produces `ProjectTask.SolutionVersion int`.

- [x] **Step 1: Write a failing store clone test**

Add a test that saves a requirement with `SolutionDocument`, `SolutionVersion`, and `SolutionConfirmedAt`, reloads it, mutates the returned document, and verifies the stored copy is unchanged.

- [x] **Step 2: Run the focused store test**

Run: `GOCACHE=/tmp/zinta-go-cache go test ./internal/store -run TestProjectRequirementClonesSolutionDocument -count=1`
Expected: compile failure because the fields do not exist.

- [x] **Step 3: Add fields and deep-copy pointer semantics**

Add the new protocol/status fields. In `cloneProjectRequirement`, copy `SolutionConfirmedAt` by value. Add the matching optional fields and status labels in `desktop/src/lib/projectGroups.ts`.

- [x] **Step 4: Run the focused store test**

Run: `GOCACHE=/tmp/zinta-go-cache go test ./internal/store -run TestProjectRequirementClonesSolutionDocument -count=1`
Expected: PASS.

---

### Task 2: Implement the solution stage in the project service

**Files:**
- Modify: `internal/project/requirements.go`
- Modify: `internal/project/service_test.go`
- Modify: `internal/project/requirements.go` prompt helpers

**Interfaces:**
- Produces: `Service.ConfirmSolution(ctx, user, requirementID, document) (protocol.ProjectRequirement, error)`
- Consumes: `ProjectRequirement.SolutionDocument`, `SolutionVersion`, `SolutionConfirmedAt`

- [x] **Step 1: Write failing service tests**

Add tests that prove:

1. `ConfirmSpec` now enters `solution_planning` / `leader_solution` and starts `[PROJECT_STAGE:solution]`;
2. after a successful solution turn, the requirement is `solution_pending` and contains the document;
3. `ConfirmPlan` fails before solution confirmation;
4. `ConfirmSolution` rejects an empty or oversized document;
5. `ConfirmSolution` increments `solutionVersion`, records confirmation time, starts `[PROJECT_STAGE:plan]`, and the plan prompt contains the document;
6. normalized tasks receive the solution version.

- [x] **Step 2: Run the focused tests and observe failure**

Run: `GOCACHE=/tmp/zinta-go-cache go test ./internal/project -run 'Solution|ConfirmSpec' -count=1`
Expected: failure on missing stage/method/fields.

- [x] **Step 3: Change ConfirmSpec to start the solution stage**

After successfully confirming spec and criteria:

- reset solution fields;
- set `status = solution_planning`, `phase = leader_solution`;
- start `stageSolution` with empty extra context;
- on start failure, set `status = solution_pending` and `solutionError`.

- [x] **Step 4: Implement leader solution completion**

In `finishLeaderTurn`, add `stageSolution`:

- store `strings.TrimSpace(outcome.Text)` in `solutionDocument`;
- set `status = solution_pending`, `phase = leader_solution`;
- record `solutionError` when the turn did not finish successfully;
- do not parse JSON or create team/tasks in this stage.

- [x] **Step 5: Implement ConfirmSolution**

Add `ConfirmSolution`:

- lock the service and load the owned requirement;
- require status `solution_pending` and empty `LeaderTurnID`;
- trim and validate document; reject empty or `len([]byte(document)) > 64<<10`;
- set `solutionDocument`, `solutionVersion++`, `solutionConfirmedAt = now`;
- clear old plan summary, plan error, team proposals, and tasks;
- set `status = planning`, `phase = leader_plan`;
- start `stagePlan`;
- persist with the existing optimistic version pattern.

- [x] **Step 6: Enforce confirmed solution before plan operations**

In `ConfirmPlan`, `UpdatePlan`, and plan-normalization call sites, reject when `SolutionVersion == 0 || strings.TrimSpace(SolutionDocument) == ""`. Stamp every normalized task with `SolutionVersion = req.SolutionVersion`.

- [x] **Step 7: Add prompt helpers**

Add a helper that renders:

```text
已确认整体方案文档（vN，必须遵守）：
<document>
```

Include it in:

- leader plan and rework-plan prompts;
- developer prompts;
- leader/reviewer review prompts;
- solution-stage prompt instructions require Markdown only, with software/business template guidance.

- [x] **Step 8: Update existing service fixtures and tests**

Update the shared `startConfirmedRequirement` helper to confirm a solution before expecting `plan_pending`. Update the deterministic turn starter to respond to `[PROJECT_STAGE:solution]` with a short Markdown document.

Run: `GOCACHE=/tmp/zinta-go-cache go test ./internal/project -count=1`
Expected: PASS.

---

### Task 3: Add the Hub API endpoint and client method

**Files:**
- Modify: `internal/hubapi/projects.go`
- Modify: `internal/hubapi/server.go`
- Modify: `internal/hubapi/projects_test.go`
- Modify: `desktop/src/lib/api.ts`
- Modify: `desktop/src/lib/projectGroupsApi.test.ts`

**Interfaces:**
- Produces route: `POST /api/v1/project-requirements/{id}/confirm-solution`
- Produces client method: `HubClient.confirmProjectSolution(id, document)`

- [x] **Step 1: Add a failing API test**

Add a handler test that creates a requirement, moves it to `solution_pending`, posts `{"document":"# Plan\n..."}`, and asserts status `planning`/the returned document or a conflict before `solution_pending`.

- [x] **Step 2: Run the focused API test and observe failure**

Run: `GOCACHE=/tmp/zinta-go-cache go test ./internal/hubapi -run TestConfirmProjectSolution -count=1`
Expected: 404 or missing method.

- [x] **Step 3: Add handler, route, and desktop client call**

Implement `handleConfirmProjectSolution`, register the route, and add:

```ts
confirmProjectSolution(id: string, document: string): Promise<ProjectRequirement>
```

using the same request helper style as `confirmProjectSpec`.

- [x] **Step 4: Run API and desktop API tests**

Run: `GOCACHE=/tmp/zinta-go-cache go test ./internal/hubapi -count=1`
Run: `npm test -- --run src/lib/projectGroupsApi.test.ts` in `desktop/`
Expected: PASS.

---

### Task 4: Add the solution editor and read-only document view to RequirementPanel

**Files:**
- Modify: `desktop/src/components/project/RequirementPanel.tsx`
- Modify: `desktop/src/components/project/projectUI.test.tsx`
- Modify: `desktop/src/components/project/project.css`

**Interfaces:**
- Consumes: `ProjectRequirement.solutionDocument`, `solutionVersion`, `solutionError`, `leaderTurnId`
- Consumes: `HubClient.confirmProjectSolution`

- [x] **Step 1: Add failing UI tests**

Add tests that verify:

1. `solution_pending` shows an editable `整体方案文档` textarea and `确认整体方案并生成计划` button;
2. while `leaderTurnId` is present, the document editor is disabled;
3. after plan generation, the confirmed solution version and document text are visible in read-only form;
4. `solutionError` is displayed;
5. business task cards continue to show no Git concepts.

- [x] **Step 2: Run the focused UI tests and observe failure**

Run: `npm test -- --run src/components/project/projectUI.test.tsx` in `desktop/`
Expected: missing textarea/button/document view.

- [x] **Step 3: Add solution state and editor**

Initialize `solutionDocument` state from `req.solutionDocument`, sync it when the requirement changes, and render an editor in the solution stages. On confirm call:

```ts
client.confirmProjectSolution(req.id, solutionDocument.trim())
```

Disable editing/confirmation while `req.leaderTurnId` is non-empty or `busy` is true.

- [x] **Step 4: Add read-only document view**

For any requirement with a non-empty `solutionDocument` after solution confirmation, render a read-only section showing the Markdown text and version:

```text
整体方案文档 · v<solutionVersion>
```

- [x] **Step 5: Add CSS for the document section and run UI tests/build**

Run: `npm test` and `npm run build` in `desktop/`
Expected: all tests pass and TypeScript/Vite build passes.

---

### Task 5: Update documentation and verify

**Files:**
- Modify: `desktop/README.md`
- Modify: `desktop/docs/usage.md`
- Modify: `docs/superpowers/specs/2026-12-19-project-group-orchestration-design.md`

- [x] **Step 1: Document the new workflow**

Describe the new flow: confirm spec → leader drafts overall solution document → human confirms → leader generates tasks → execute. Mention that developers and reviewers receive the confirmed document.

- [x] **Step 2: Run formatting and focused tests**

```bash
gofmt -w internal/project internal/store internal/protocol internal/hubapi
git diff --check
GOCACHE=/tmp/zinta-go-cache go test ./internal/project ./internal/store ./internal/hubapi ./internal/protocol -count=1
```

Expected: PASS.

- [x] **Step 3: Run desktop verification**

```bash
cd desktop
npm test
npm run build
```

Expected: PASS.

- [x] **Step 4: Run full Go verification with localhost escalation if needed**

```bash
GOCACHE=/tmp/zinta-go-cache go test ./internal/... -count=1
```

Expected: PASS. If the sandbox blocks localhost listeners, rerun the same command with escalation rather than treating it as a code failure.
