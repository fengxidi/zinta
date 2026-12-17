# MCP agent collaboration

Approved scope: any authorized MCP client can discover registered agents, discuss work through persistent sessions, submit asynchronous work, inspect output, and cancel work. The caller decides how to coordinate agents. An agent must also be registered to receive calls.

## Architecture

Reuse the existing Hub, Runner, `chatrunner.Service`, sessions, turns, and persisted events. Keep synchronous `chat` compatible. Add `start_chat`, `get_turn`, `get_turn_events`, and `cancel_turn`; no new database tables or external dependencies.

`start_chat` accepts `agent`, `prompt`, optional `sessionId`, and optional `idempotencyKey` (at most 128 bytes). It returns `turnId`, `sessionId`, `status`, and `replayed`, without waiting for execution. Reusing an idempotency key with another prompt or an explicitly different session fails.

`get_turn` returns status, identifiers, error, and the terminal result. Results are limited to 64 KiB, with an explicit `resultTruncated` flag; callers can retrieve full persisted output through events. Prefer the last result event, falling back to text events. Running turns return promptly without waiting.

`get_turn_events` accepts `turnId`, optional nonnegative `after` sequence, and `limit` (default 100, maximum 500). It returns an immediate persisted snapshot: `events`, `nextAfter`, `hasMore`, `status`, and both identifiers. `hasMore` describes the current page; a running turn can produce more output later. Terminal status must not race ahead of unread final events.

`cancel_turn` returns `canceling` after requesting cancellation; callers query the actual terminal status. Completed work reports a conflict. Caller disconnection leaves submitted work running, subject to existing execution timeouts. Hub restart preserves stored output and marks interrupted work failed; it does not resume processes.

## Permissions and validation

Keep `mcp:read` for registry metadata. All conversation lifecycle tools require `mcp:chat`, including reads of conversation output, so a metadata-only token does not gain transcript access. Turn lookup and cancellation require session ownership; agent visibility alone never grants access to another user's conversations. Validate nonempty prompts, valid UTF-8, absence of NUL, and the existing 1 MiB prompt limit. Share existing turn rate limits and execution policy. Audit tool calls.

## Runner concurrency

Replace the Runner-wide execution lock with a cancellable per-agent gate. Different agents on one Runner can execute concurrently; one agent's invocations stay serialized and the Hub retains its same-session lock and per-agent queue bound. Register cancellation before launching the execution goroutine, so cancellation of queued work cannot be lost. Expired or canceled queued work must never invoke its adapter. Cancel connection-owned work when its WebSocket closes. Recursive call cycles are still subject to timeout; this change does not add cycle detection or automatic client wakeup.

## Validation

Use the real MCP SDK client, HTTP server, Hub, and Runner in integration tests, with deterministic test adapters in place of external model services. Cover asynchronous return, reconnect/result replay, native session continuation, event pagination, cancellation, scope/ownership boundaries, idempotent submission, validation and policy. Exercise a Runner-hosted agent calling another agent on the same Runner through MCP. Test queued cancellation and same-agent serialization. Run all Go tests, vet, formatting checks, and targeted race tests.

## Delivery

Update Chinese and English usage guides and READMEs with the generic MCP workflow and precise polling/permission semantics. No client-specific configuration changes, schema migration, or new dependency is needed.
