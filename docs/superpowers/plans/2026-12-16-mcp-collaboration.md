# MCP Collaboration Implementation Plan

> **For agentic workers:** Use superpowers:executing-plans to implement this plan task-by-task. The user approved direct implementation in the current session.

**Goal:** Enable any authorized MCP client to discuss and delegate work to registered agents and collect results asynchronously.

**Architecture:** Extend the existing MCP handlers over durable turns. Use cancellable per-agent Runner gates for concurrent work across agents. Keep coordination decisions in the caller.

**Tech Stack:** Go 1.26.2, existing MCP Go SDK, WebSocket Runner, existing MySQL and memory stores.

**Spec:** `docs/superpowers/specs/2026-12-16-mcp-collaboration-design.md`

## Global Constraints

- No new database tables or external dependencies.
- Keep synchronous `chat` compatible.
- All conversation lifecycle tools require `mcp:chat` and session ownership.
- Prompts are limited to 1 MiB; idempotency keys to 128 bytes.
- Results are limited to 64 KiB with explicit truncation; event pages default to 100 and cap at 500.
- Different agents may execute concurrently; same-agent invocations remain serialized.

## Task 1: MCP turn lifecycle

Files: `internal/hubmcp/mcp.go`, new `internal/hubmcp/turns.go`, `internal/chatrunner/chatrunner.go`, `internal/protocol/protocol.go`, new `internal/e2e/mcp_turns_test.go`.

Interfaces: use `Service.Start`, `Service.Cancel`, `Store.TurnByID`, `Store.SessionByID`, and `Store.ListTurnEvents`. Register four tools using existing `mcp.AddTool` conventions.

- [x] Add failing integration tests that call `start_chat`, close the MCP connection, reconnect, query `get_turn`, and continue with the returned `sessionId`. Assert the returned IDs refer to a running turn before its result exists.
- [x] Add tests for cursor pagination, ownership, metadata-only tokens, chat-only tokens, cancellation, malformed prompts/cursors, and idempotent submissions.
- [x] Run `go test ./internal/e2e -run 'TestMCP(Async|Turn)' -count=1`; expect unknown-tool failures before implementation.
- [x] Implement shared submission validation and four typed MCP handlers. For pagination, read turn status before events; request `limit+1` events and return the last emitted sequence as `nextAfter`.

```go
stream, replayed, err := h.chat.Start(ctx, chatrunner.Request{
    User: user, Agent: agent, Prompt: in.Prompt,
    SessionID: in.SessionID, IdempotencyKey: in.IdempotencyKey,
})
```

- [x] Run targeted tests and existing MCP/OAuth/policy tests. Correct failures before proceeding.

## Task 2: Concurrent Runner agents

Files: `internal/runner/runner.go`, new `internal/runner/turns.go`, new `internal/e2e/runner_collaboration_test.go`, new `internal/runner/turns_test.go`.

Interfaces: `FrameExecute` schedules execution with cancellation registered synchronously; per-agent gates are acquired using a context-aware channel select. Keep existing frame and adapter interfaces unchanged.

- [x] Write a failing integration test with a test adapter that calls a second registered agent through synchronous MCP `chat` while both share a Runner.
- [x] Write gated-adapter tests for same-agent serialization and cancellation while queued. Assert that canceled queued work never invokes `ChatStream`.
- [x] Run `go test ./internal/e2e -run 'TestRunner' -count=1`; expect blocked cross-agent calls and queued cancellation failures before implementation.
- [x] Replace the global lock with per-agent gates; start the turn context and register cancellation before dispatching its goroutine. Clean up gates after their last waiter exits.

```go
select {
case gate <- struct{}{}:
    defer func() { <-gate }()
case <-ctx.Done():
    return
}
if ctx.Err() != nil {
    return
}
```

- [x] Cancel active and queued work at connection shutdown. Run Runner and MCP integration tests together.

## Task 3: Documentation and verification

Files: `README.md`, `README.en.md`, `docs/usage.md`, `docs/usage.en.md`, relevant sections of `docs/technical-design.md`.

- [x] Document discovery, multi-round discussion, asynchronous submission, polling, event pagination, cancellation, scopes, and Runner concurrency. Show tool arguments and results using the implemented contract.
- [x] Run `gofmt` on changed Go files, `go test ./internal/... -count=1`, and `go vet ./internal/... ./cmd/...`.
- [x] Run `go test -race ./internal/e2e ./internal/runner ./internal/hubmcp -count=1` and review the complete diff for cancellation, output, compatibility, and authorization regressions.
- [x] Record completed validation and report any remaining limits without claiming live external-agent testing.


## Completion record

Implemented in the current workspace after explicit approval of direct implementation. No schema or dependency changes.

Validation:
- `go test ./internal/... -count=1` passed.
- `go vet ./internal/... ./cmd/...` passed.
- `go test -race ./internal/e2e ./internal/runner ./internal/hubmcp -count=1` passed.
- `git diff --check` and formatting checks passed.
- Eleven new tests cover MCP submission/reconnect/continuation, pagination, scopes and ownership, cancellation, validation, session-bound idempotency, large UTF-8 output and recovery, text-only results across pages, OAuth callers, nested MCP calls on one Runner, same-agent serialization/queued cancellation, and connection-loss cleanup.

Regression evidence before fixes: new tools were unknown; NUL prompts were accepted; same-Runner nested calls timed out; queued cancellation waited ten seconds for forced cancellation; large result reads stopped at the store's 200-event cap; mismatched explicit sessions silently replayed an older request. Targeted tests passed after the corresponding fixes.

Limits: tests use the real MCP/HTTP/WebSocket layers with deterministic test adapters. External model services were not invoked. MySQL integration tests were skipped because `AGENTREGISTRY_TEST_MYSQL_DSN` is not configured. Completion uses polling; it does not wake a stopped client. Synchronous call cycles remain bounded by timeout. Changes are local and have not been deployed.
