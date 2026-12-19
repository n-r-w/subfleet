# Runtime delivery decisions

## Configuration names at the file boundary

For initial load and reload, a role selects a configured backend instance by name. The loader maps the `type` field of that instance, not its name, to domain driver and profile values. The domain owns the typed values, not the YAML spelling. Saved runtime state does not pass through this mapping. This keeps changes in file vocabulary out of the domain without adding a package, interface or compatibility layer. The accepted configuration and public behavior are unchanged.

## MCP tool descriptions

The [MCP tool contract](../../../mcp-contract.md) defines the wording shown to the agent and the public inputs and outputs. Detailed diagnostic facts belong to the operator; a failed task and a failed tool call have different public results.

For `wait`, field types and required fields are in the advertised schema. The controller checks the documented list, mode and duration limits so the caller can receive a specific correction such as `session_ids must not be empty`. Clients should not assume that every limit or default is also present as a JSON Schema keyword.

The SDK returns a formatted validation error rather than structured field details to the tool middleware. The public correction refers to the advertised arguments instead of parsing that diagnostic or repeating submitted values, which may contain a bearer token. Unknown tools remain protocol errors.

The SQLite rollback diagnostic test in `tests/session_diagnostics_test.go` calls the session service directly. It stays beside the public suite to reuse the private peer fixture while checking a live error that the orchestrator must not see. It does not stand in for a test of the Operator HTTP API.

## Operator history payload

The Operator API owns the public record carried by JSONL and SSE. Its TypeSpec contract must describe the event facts, not just an open JSON object. The repository reads the stored representation into serialization-neutral history facts, preserving the presence of values where absence differs from an empty string or `false`. The HTTP publisher maps those facts to the public payload, and watch uses that generated payload. This keeps stored and public names independent without a second journal, a migration or a separate event hierarchy. Preserve original operator diagnostics and separate pane data; the MCP result contract and session summary are unchanged.

An empty live-tail read still reserves a 64-record page. Typed history facts make that reservation larger than the earlier slice of raw payloads. No operator workload has demonstrated a memory or latency problem; keep the existing paging loop unless allocation measurements at the live tail justify a change.

## Watch screen and controls

In a wide terminal the session list and selected history sit side by side; in a narrow terminal they stack. Keep the selection and focused pane visible, distinguish session states with labels and color, and keep the controls discoverable. Render Markdown and code blocks as formatted history and let the reader fold or expand tool-call details. Support keyboard navigation, mouse focus and scrolling, and switching to terminal text selection. When a reader scrolls back, new events must not move the passage being read; returning to the bottom resumes live following. Exact color values and drawing primitives are not acceptance criteria.

On Linux, process-directed SIGHUP with a still-open terminal must restore the monitor's terminal modes just like quit, SIGINT and SIGTERM; this is a watch-only exit path. If both the selected journal stream breaks and list refreshes keep failing, the monitor waits for a successful scoped list before reopening the journal. This can delay fresh history when only the list remains unavailable. Keep that behavior rather than add a second retry loop: it rechecks the selection and its visibility before reopening. Long selected histories are not truncated; there is no measured workload that justifies trading away access to earlier entries. Inside a Git repository, the monitor scopes requests to the repository's Git common directory discovered at startup, so sessions from added or removed worktrees remain visible without reopening the monitor.

When a caller loses visibility, remove the no-longer-visible history from the monitor. Data already transmitted cannot be recalled.

### Review decisions for the monitor

- Record the tool arguments supplied by the backend and show a useful subject in the folded row. Expansion shows the arguments, not guessed values from the prompt or result. Older records without arguments remain unchanged. Tool argument numbers use ordinary JSON v2 decoding; exact JSON-RPC ID forwarding is a separate protocol obligation. Do not use the legacy JSON package in project-owned Go code, including test support.
- A stop after an answer needs only the suspension row. Mark an interrupted request at its prompt; distinguish cancellation before acceptance from interruption of running work. Do not hide actual failures or discard journal events to simplify the screen. If a Codex interrupt reaches an already settled turn, show the natural answer or primary failure; the Operator history retains the redundant interrupt diagnostic. An independent interrupt failure remains visible.
- In navigation mode a left click anywhere inside a pane should focus it. Only a session-row click changes selection. Wheel routing stays independent of keyboard focus; text-selection mode yields mouse input to the terminal.
- The heading should identify the selected session, role, backend, full model specified for that launch (when known), and current state without redundant field labels. Use the driver's saved launch arguments or RPC settings, not the current role: extra arguments can specify a different model. If the saved selectors conflict or do not establish a model, omit the model rather than guessing CLI precedence or provider defaults. The named backend agent and the explicitly requested model are independent facts about the original launch. Show both as `backend [agent, model]`, agent first; with only one known, show that value alone. For example, `behavior-assessment · pi [SubAgentAnalyst]` identifies the Pi agent without claiming a model. The same rule applies to a named Antigravity agent. Omit the brackets when neither is known. An explicit Pi provider and bare model together identify the requested selector. A Codex RPC model takes precedence over a CLI configuration override; in its absence, an unambiguous original model override is sufficient. Keep the follow/scroll badge on the right and the task description on its own line. Focus, state and badge use semantic colors; the task is normal text and the backend, backend agent, and model are muted. At the minimum 24×12 terminal size, a history read error can occupy the last transcript row and clip the cause. The transcript remains intact; enlarging the terminal makes more of it visible.
- `terminal_monitor.theme` selects the palette for the entire interface, including Markdown. Default to `terminal` (the terminal's own colors) when no theme is set or no default config exists. Offer `tokyo-night`, the bundled Chroma palettes, and the bundled light, dark and pink color schemes by name. List the available names with `sfw --list-themes`; routine launches require no flag. Do not infer a background from a Chroma preset's name: `hrdark` in v2.27.0 specifies a dark foreground and no background, so the monitor uses its light fallback. The `terminal` palette uses the terminal's own ANSI slots, whose actual contrast depends on the user's terminal settings.

## First-run documentation

The example catalog must let a user delegate a real task and watch its session. The quickstart connects the MCP clients and project monitor to one running daemon. Development checks use their own listener and state directory. Empty catalogs used for transport checks belong in tests, not in `docs/examples/`.

## Stdio bridge connection lifetime

Closing the host connection abandons its pending RPCs, not the underlying turns. For a known HTTP session the bridge makes a bounded attempt to cancel outstanding host calls by their original IDs, then attempts to delete the transport session even if cancellation failed. It does not issue the `stop` tool or replay a request on ambiguous transport failures. If a negotiated `Mcp-Session-Id` receives a confirmed unknown-session rejection before dispatch (`HTTP 404` `text/plain` `session not found`), the bridge coordinates a single upstream reinitialization (preserving caller, depth, initialization parameters, and GET event stream admission) and retries that undelivered request once on the replacement session. A call that has not yet reached the daemon cannot be guaranteed to receive a cancellation, and a session ID never received cannot be used for deletion. If an individual POST fails while stdio is still connected, the bridge reports the error and retires its ID. The daemon may still be observing that call; later disconnect does not guarantee its prompt release. There is no replay or separate tracker for ambiguous transport failures.

After initialization, establish the standalone event stream before forwarding the first ordinary call, so that call's first progress update has a reader. Wait for stream admission, not for an event; HTTP 405 means the daemon does not provide this stream. Bound establishment, not the lifetime of an admitted stream. Later calls remain concurrent. This does not promise event replay, automatic reconnection or bounded writes to a host that leaves stdout open without reading. The deadline tests exercise actual transport expiry, not a particular number of seconds. Keep the public control timeout unchanged. The review found no misplaced package responsibility that would justify moving the existing handshake and teardown helpers solely to regroup files.

## Integration test support packages

The suite imports helpers under `tests/internal/`, so those helpers use ordinary `.go` files with the `integration` build tag. They use the same test lint rules as `_test.go` files. Production packages neither import these helpers nor share their lint exceptions.

## Discovery is not a launch

Discovery checks a configured CLI's version and, for Antigravity, whether `tmux` resolves to an executable on that backend's PATH. It does not open a socket or pane. A broken executable wrapper can pass lookup and fail later during launch; health is not proof of terminal readiness. The nesting limit applies to starting work, not listing available roles. There is no measured need for a separate concurrency limit on version probes for this local catalog.

## Log rotation

Use `log/slog` for structured records and `gopkg.in/natefinch/lumberjack.v2` for file rotation and archive retention. The size setting uses whole MiB; both the size and archive count must be positive so that zero cannot enable unlimited archive retention. Use the library's archive naming rather than reproducing a separate naming scheme.

## SQLite migrations

Use Goose as a Go library on the existing SQLite writer pool. The only schema history is Goose's own version table; the daemon compares its current version with the embedded migrations and never attempts a downgrade. Adding a numbered SQL file does not require adding a Go branch. There is no conversion path for unreleased development databases. Refusing a newer database preserves the schema, application data and Goose history. A database externally switched out of WAL mode can return to WAL when the connection opens, before the version check. Byte-for-byte preservation is not part of the refusal contract.

## Pi continuation and queued input

A cold `send` continues an existing native conversation; the same UUID alone is not proof because Pi can create a new conversation with that UUID. Before writing the prompt, the driver checks the loaded state and the existing project transcript. If the conversation was nonpersistent or cannot be verified, the request fails without replay and the previous result remains readable. This is an identity check, not an integrity guarantee for manually replaced transcripts.

Pi 1.7.0 reports queue changes and user-message delivery without an RPC command ID. Queue insertion acknowledges a busy `send`, but does not transfer ownership of assistant or tool output. The driver accepts one outstanding steering input on an otherwise empty queue and correlates its removal with the delivered native message. If these events cannot be attributed, it does not guess, clear unrelated input, or replay the prompt. An indistinguishable sequence injected outside Subfleet cannot be identified separately.

If Pi exits just as a warm follow-up is written, the broken-pipe report can reach the session actor before the exit event. In that ordering the active turn may report `turn_failed` rather than `backend_exited`. Both orders preserve the original exit diagnostic, mark only the unconfirmed follow-up as uncertain, and do not replay it. No ordering guarantee between those two reports is required for this delivery.

If two faults coincide during explicit stop and cleanup leaves the session in the same final state, the caller's internal error retains both causes, but the history may lack a separate entry for the secondary cleanup diagnostic. No extra lifecycle transition is required solely for that duplicate state.

## Codex answers, steering and failure details

A Codex native turn can span several local prompts. Its turn ID confirms the target, not delivery of a particular follow-up. For steering, require both the matching RPC reply and the live user item carrying the submitted `clientUserMessageId`. Do not replay a follow-up when delivery cannot be confirmed. A completed native turn with no attributable answer yields an empty response, not commentary or an earlier prompt's text. A loaded whole-turn summary alone cannot establish which follow-up produced it.

The `rust-v0.136.0` and `rust-v0.172.0` release sources confirm `app-server --stdio`, `thread/resume` with `excludeTurns`, and the steering client ID. This is source verification, not a native runtime test. For operator diagnostics the driver preserves `message`, `additionalDetails` and `codexErrorInfo`. It does not import the optional 0.172 misalignment review payload into history or act on its suggested continuation. Upstream's `codex-rs/app-server/tests/suite/v2/misalignment_policy.rs` explicitly checks that the extra explanation, steer text and review target are absent from its rollout file. The primary error and the public MCP outcome remain available.

## Terminal pane ownership and turn results

During live Antigravity delegation, terminal input, screen capture and cleanup target the pane and process identified at creation, not the current selection in tmux. If that identity is unavailable or no longer matches, the driver does not choose another pane or signal a group solely from a dead pane's historical PID. Only an available screen of the verified pane can be retained as operator history; it is not error text for logs or MCP.

Only a complete explicit user-input record in the identified conversation after the pre-input transcript boundary establishes acceptance. After that, an attributable terminal answer or error and a fresh full-idle sample after draining the transcript can establish settlement even if the native step counter did not advance. Idle without a result is not an answer. Failure to load the paste buffer proves non-delivery; a failed paste or Enter does not. None of these failures causes automatic replay.

If the pinned pane changes after the buffer is loaded and the tmux identity guard declines the paste, the driver may still report uncertain delivery even though no paste took place. It neither redirects input nor retries. If graceful shutdown fences a worker after it captures a pre-acceptance exit screen but before the actor receives the result, history may record shutdown without that screen. Exit-screen capture is best effort; the overlap does not replace an earlier committed answer.

## Recovery before acknowledgment

A durable marker written before terminal input records uncertainty, not acceptance. A saved marker after restart rules out adoption of that turn: the daemon reports the failure and releases the owned resource without typing or replay. Previously committed turns are unaffected. When the backend acknowledges input, the actor records acceptance, saves the new observer checkpoint, and clears only the pending-input marker in the same transaction. After a restart, the observer continues from that checkpoint as described in the [technical solution](technical-solution.md#durable-state-and-recovery-frq02-frq03-frq04-scn02-scn04).

If the daemon dies after creating a tmux pane but before committing its creation identity, the saved reservation proves only the intended target name. Recovery records the missing evidence and leaves the pane untouched rather than adopting it or killing it by name. When observation can resume, progress records and their transcript checkpoint commit together so a second restart cannot repeat an already recorded output.

An unsuccessful restore is not a request to stop surviving work. On startup failure, discard local observers without terminating recoverable panes, and leave unprocessed resources for a later restart. A resource must not be released as a consequence of a recovery decision that failed to commit. Terminal recovery must use the recorded socket endpoint, not reinterpret a socket label under the new launcher's temporary directory.

When the daemon is interrupted while stopping a turn, restart must not send another Escape or turn an idle screen into proof of success. Keep the actual terminal outcome if it can be established; otherwise expose failed observation rather than waiting indefinitely. A successful verified release can unblock a later explicit continuation when cleanup was the only obstacle and the saved binding is still eligible. It does not retry prior input or make every failed session resumable.

The saved handler must match the handler selected for the persisted CLI version, even if the pane and native evidence are valid. A mismatch is not evidence that a different handler can continue the conversation. The [recovery gate](plan.md#crash-recovery-gate) checks this combination before the first post-restart submission. The follow-up also clarifies the two binding events (reservation and confirmed creation) and removes fixture expectations on incidental wording and sequence numbers. No new cleanup abstraction is required: live and recovered handles already call the same pane-close and log-removal functions, with separate ownership of observer shutdown and deadlines.

## Project identity for execution and inspection

Keep the path supplied to `start` for display. Resolve the physical workspace once for the launch and save it: process creation, native workspace requests and later turns must use that workspace rather than follow a retargeted alias. Resolve Operator project filters through the same filesystem lookup used at session creation, so aliases that resolve to the same spelling select the same sessions. Preserve distinct names on a case-sensitive volume. Compare the resolved paths using binary comparisons in SQLite; the casefolded ext4 exception is described below. There is no migration of earlier development databases or reassignment of their history to another project.

Linux resolves the path of an open directory through procfs. On casefolded ext4 a cold lookup after a reboot can give that descriptor a different spelling of the same directory than the one saved at session creation. If no other supplied root admits the session, scoped listing can omit it and scoped history can return 404. Unscoped history is unchanged. This limitation follows from kernel source, not a local reproduction. Do not fold all paths, which would merge distinct case-sensitive projects, or require read access to enumerate ancestor directories that only need search permission. Native case-insensitive macOS execution remains unverified.

The project listing applies the inactive window to committed status before adding live write faults; a fault can therefore make another row look inactive in the response. A policy change can stop subsequent SSE records but cannot recall a frame already handed to the network. The unscoped archive has no session-count limit, and history page sizes bound record counts, not bytes. No stronger memory or delivery guarantees are made for this local tool.

## Cleanup after configuration publication

A published candidate remains active even when obsolete managed files cannot be pruned. The reload success response includes the original cleanup warning; validation or materialization failure before publication remains a rejection. This gives the operator the active policy and the cause without a rollback mechanism. The warning in the response does not depend on log level. The same warning is logged at warning severity under the active threshold; raising the threshold to error suppresses that log entry.

Reload rejects statically forbidden driver arguments before publication; it does not require the executable or provider to be online. On a new Operator request a replay cursor determines the starting event, not caller admission. A new named request follows current strict/default policy; a reader already open under a bound name must not fall back if that caller disappears. This distinction also applies when two requests have the same URL.

A generated-looking filename alone is not proof of ownership. Pruning must leave unrelated or edited files alone and protect active, selected and saved native references, including explicit agent names, across aliases for the same directory. A disconnected client cannot be guaranteed a reply. During graceful shutdown, however, the ordinary HTTP timeout must not be the reason an admitted reload loses its reply while still connected. Only files installed by this daemon process are eligible for pruning. After a restart a matching pre-existing file can be reused, but the new process does not claim it for deletion. This can leave an unused file behind; it avoids deleting user files. Identity and content checks do not lock out external filesystem changes. Reader revocation checks the current policy before the next record, not every intermediate revision. A reload reply has a bounded write time, not a deadline on local filesystem work. No additional limit on the local selection queue or archive follows from this change.

The HTTP reload response wrapper keeps compile-time assertions for both `http.ResponseWriter` and `io.Writer`. The former includes the latter in Go, but the project's full `ifaceguard` check requires the explicit writer assertion. This does not change the transport or add a runtime wrapper. Reload reuses the configured log-level representation; it does not introduce a separate logging interface.

## Wait queries in the local workload

A wait currently selects the requested IDs from an owner-scoped snapshot. A wakeup can therefore reread other sessions belonging to that owner. No measured latency problem or large-history target justifies a new query or notification index for this delivery. The wait deadline limits observation, not the backend's work.

## Interrupted requests during shutdown

If another process holds a SQLite write lock, shutdown can cancel the MCP response before the write returns. The client can observe a disconnect, not a JSON result. The daemon still drains admitted work before closing the database and never returns a token before commit. No additional response-delivery protocol or database-lock override is required for shutdown.

The MCP SDK handles incomplete HTTP bodies before JSON-RPC parsing. An isolated run on the supported SDK v1.9.0 returned HTTP 400 `failed to read body` for a stalled partial body, without the underlying timeout cause. Do not duplicate its HTTP parser to enrich that diagnostic. This does not relax the requirement to preserve original tool and storage errors.

No retention cap or automatic expiry for orchestrator identities is introduced without a demonstrated capacity problem; expiry would invalidate saved tokens. There is also no measured need for an additional timeout for abandoned transport sessions.

## YAML root sections

Keep extra top-level keys available for YAML anchors and merge helpers. This means a misspelling of the entire `server` section, unlike a misspelled field inside `server`, does not produce a validation error: an absent effective `server` selects the documented defaults. Do not start a smoke test with unverified effective port and state settings. A separate root-key allowlist or custom alias parser is not part of this delivery.
