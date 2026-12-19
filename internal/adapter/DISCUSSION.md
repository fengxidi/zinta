# Pure discussion execution boundary (default group mode)

This document covers the default `allowTools=false` group mode. An explicitly
configured tool-enabled group (`allowTools=true`) intentionally uses the normal
execution path with tools, MCP and approvals; it is **not** constrained by the
pure-text checks below and is not a sandbox.

Reviewed 2026-12-18. `DiscussionSupport` is a static configuration check, not a
runtime availability probe. The Hub additionally requires the connected runner's
per-adapter `Caps.Discussion`; an omitted capability is false. The runner checks
its own current configuration, and direct adapter calls are checked as well.

| Adapter | Discussion support | Enforcement or rejection reason |
| --- | --- | --- |
| Claude Code | Conditional | Canonical `claude` executable, no custom arguments/unreviewed config; runtime major 2, version >= 2.1.92; bare mode, zero built-in tools, deny-all tools, strict empty MCP, only user provider settings, hooks/plugins/skills disabled |
| Mock | Yes | Built-in text echo, no process/tools/MCP |
| Codex | No | No verified public app-server/CLI control that disables every executable tool and static MCP |
| Pi | No | Tool/extension flags do not establish complete startup isolation from configured packages |
| oh-my-pi (`omp`) | Conditional | Canonical `omp`, no custom arguments, OMP 19.x >= 19.6.1; `omp acp` with `--no-tools`/`--tools=`, extensions/skills/rules/context/LSP/PTY/offline and empty client MCP |
| ACP / OpenCode / HTTP / unknown | No | No verified complete task-scoped tools/MCP isolation |

Claude Code and oh-my-pi are the two supported real agent types. Codex, Pi and
the generic ACP/OpenCode adapters remain fail-closed instead of claiming a
read-only sandbox is pure text. Ordinary private turns retain existing CLI flags,
MCP bindings, approval and session reuse.

No global configuration is rewritten and no credential environment allowlist is
introduced. Discussion prompts are sent on stdin to avoid option injection.

## Claude Code requirements

The official [CLI reference](https://code.claude.com/docs/en/cli-reference) states
that `--tools ""` removes built-in tools, but not MCP. The invocation therefore
also supplies an empty `--mcp-config` with `--strict-mcp-config`, `--bare`, and
`--disallowedTools=*`. Project/local settings and slash commands are disabled.
User settings are retained only through Claude's bare-mode path so provider
configuration written by tools such as CC-Switch (including `env` credentials
and base URLs) continues to work. Bare mode still suppresses user hooks,
plugins, skills and helper execution; the native isolation test verifies those
side effects do not run.
Custom binaries, arguments and unreviewed native configuration keys are rejected.
A trusted canonical CLI installation on the runner's PATH remains a prerequisite;
this is not an OS sandbox for a malicious replacement executable.

The **installed 2.1.92** is now the oldest verified runtime. The earlier 2.1.286
cutoff was overbroad: the official [headless documentation](https://code.claude.com/docs/en/headless#start-faster-with-bare-mode)
identifies pre-2.1.286 limitations in *interactive* bare-mode MCP loading, system
reminders and background tasks. This adapter only uses print mode, supplies
strict empty MCP independently, removes all tools, and explicitly disables
background tasks. It does not depend on those newer bare-mode defaults.
Unknown older versions and future major versions still fail closed.

Bare mode is already implemented in 2.1.92 and remains necessary for the verified
path. The proposed non-bare flags suppress ordinary hooks in the local probe,
but `--settings '{"disableAllHooks":true}'` does **not** disable managed hooks.
The official [settings reference](https://code.claude.com/docs/en/settings-reference#disableallhooks)
and the installed 2.1.92 implementation both retain managed hooks in this case;
its bare-mode hook entry points return before running them. A temporary cwd or
HOME alone cannot remove machine/organization-managed settings. We do not offer
an unverified non-bare/subscription fallback.

Per-process environment overrides are limited to these documented
[environment variables](https://code.claude.com/docs/en/env-vars):

- `CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=1` closes the older bare-mode task gap.
- `CLAUDE_CODE_DISABLE_GIT_INSTRUCTIONS=1` skips startup Git context collection.
  Actual tracing found `git status` even with an empty tool set; Git can invoke a
  configured `core.fsmonitor` command. The native test verifies its suppression.
- `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1` disables nonessential startup work,
  including automatic updates. `--no-chrome` explicitly disables that integration.

These overrides preserve every other environment entry, including provider
credentials, HOME and CLAUDE_CONFIG_DIR. No credentials are copied or extracted,
and no settings files are rewritten. Bare mode itself uses `ANTHROPIC_API_KEY`
or provider credentials (Bedrock/Vertex/Foundry), not subscription/OAuth login.
The runtime version blocker is removed; an OAuth-only setup still needs a
supported credential source. Authentication helpers that execute commands are
not imported from user settings.

### Native 2.1.92 verification

`TestNativeDiscussionIsolation` invokes the actual installed CLI against a
localhost fake Anthropic endpoint using a dummy key and temporary HOME/config.
The positive control executes seeded user/project hooks, an explicit plugin
hook, a static MCP startup command and Git fsmonitor. Discussion mode executes
none of those. Each request advertises an empty tools array; text completes;
forced `Bash`, `Write`, `Agent` and MCP tool calls produce error tool results
without executing or creating the marker. The plugin is explicitly supplied
only by this adversarial native test; production rejects custom CLI arguments.

Run this opt-in test with:

```sh
AGENT_REGISTRY_TEST_NATIVE_CLAUDE=1 GOCACHE=/tmp/agent-registry-go-cache \
  go test ./internal/adapter/claudecode -run '^TestNativeDiscussionIsolation$' -count=1 -v
```

This is a real-runtime protocol test, not an authenticated live-model smoke
test. Separate fixture tests cover adapter argv/environment propagation, private
chat regression and credential-environment preservation. The trusted CLI still
performs internal runtime discovery (`npm root -g` was observed); this is not a
zero-subprocess OS sandbox. No model tool, configured hook/MCP process or Git
fsmonitor executes in the verified discussion mode.

## Codex investigation

Checked the installed **0.166.0** app-server's generated experimental JSON schema
(`codex app-server generate-json-schema --experimental`) and official
[configuration reference](https://developers.openai.com/codex/config-reference/).
`ThreadStartParams.dynamicTools` adds client tools; an empty array does not remove
built-ins. `TurnStartParams` exposes no `allowed_tools`/empty built-in tool allowlist.
`features.shell_tool=false` and `web_search="disabled"` are individual controls.
A read-only sandbox still permits executable reads and is insufficient.

The official [tool registration source](https://github.com/openai/codex/blob/main/codex-rs/core/src/tools/spec_plan.rs)
checks `Feature::ShellTool` in `add_shell_tools`, but separately registers
`ApplyPatchHandler` based on model metadata. It also contains an internal
`ToolPolicy.dynamic_tools_only` path, which was not found in the public CLI config
or generated app-server request schema. Do not invent an ignored config key for it.
Disabling particular MCP servers/skills and denying approval does not prove the
whole executable-tool set is empty. Codex remains unsupported until a public,
verified enforcement contract is available.

## Pi investigation

The official [CLI docs](https://github.com/badlogic/pi-mono/blob/main/packages/coding-agent/docs/cli.md)
document `--no-tools`, `--no-extensions`, `--no-mcp`, `--no-skills` and
`--no-prompt-templates`. The current source maps no-tools to an empty selection,
and no-extensions filters configured/built-in extensions. However,
[`DefaultResourceLoader.reload`](https://github.com/badlogic/pi-mono/blob/main/packages/coding-agent/src/core/resource-loader.ts)
calls `packageManager.resolve()` before applying the no-extensions filter.
[`resolvePackageSources`](https://github.com/badlogic/pi-mono/blob/main/packages/coding-agent/src/core/package-manager.ts)
can install missing configured npm/git packages during that resolution. Tool
removal alone therefore does not guarantee no startup subprocesses or writes.
The installed **0.87.0** help also lacks the current docs' `--no-mcp` option.
No complete isolated startup contract was verified, so Pi remains unsupported.

## oh-my-pi investigation

oh-my-pi (`omp`, verified 19.6.1) has a native ACP entrypoint, so this adapter
uses `omp acp` instead of the JSON print mode. That keeps real bidirectional
`session/request_permission` approvals, `session/load` continuation and
client-supplied HTTP MCP servers. The installed ACP initialize response reports
`loadSession: true`; `--approval-mode always-ask` produces permission requests
and `--approval-mode yolo` executes the same forced command without one.

OMP's help documents `--no-tools` as allowing only built-in tools named by
`--tools` and loading no MCP, LSP, extensions, custom tools or memory. Pure
discussion turns pass `--no-tools --tools=` together with `--no-extensions`, `--no-skills`,
`--no-rules`, `--no-context-files`, `--no-lsp`, `--no-pty` and `--offline`.
The ACP handshake receives `mcpServers: []`, and the normal Runner MCP binding is
cleared before the adapter. A local fake-provider positive control loaded an
`~/.omp/agent/extensions/*.ts` marker in ordinary mode; the isolated invocation
did not execute it and still completed `session/new`.

The static support check rejects custom binaries and arguments and accepts only
`model`, `provider`, `thinking`, `workdir`, `timeout` and `approvalPolicy`.
`ChatStream` additionally checks `omp --version`; discussion requires major 19
and at least 19.6.1, the oldest combination verified here. Private chat remains
available on older ACP-capable releases but has no discussion capability. As
with Claude Code, this is protocol/flag isolation, not a zero-subprocess OS
sandbox for a malicious replacement executable.

## Protocol and session guarantees

Pure discussion requests clear dynamic MCP at chatrunner, Hub and runner
boundaries. The executor flag reaches the adapter. The Hub checks capabilities
before queue allocation/send; an old runner cannot silently ignore the flag.
Runner runtime rejections are surfaced as error events and stored as failed
turns, not success. Pure discussion turns expose no approval callback through
chatrunner; runner-side approval requests are always declined independently of
saved session approvals.

Tool-enabled discussions keep the group-owned `Discussion` session restriction
but set `AllowTools=true`. They use the ordinary Hub/Runner execution path: the
request-scoped MCP binding is retained, the Runner receives a normal execute
frame, and native approval requests flow to the existing child-Turn approval
endpoint. `Discussion.AllowTools` is immutable; switching the group mode only
affects later discussions.

Private `Start` calls check `Store.DiscussionSession` before idempotency lookup or
session resolution and reject linked sessions with `ErrConflict`; lookup failure
also fails closed. Discussion and private idempotency fingerprints are distinct.
The coordinator must persist the execution's session association before `Start`.
