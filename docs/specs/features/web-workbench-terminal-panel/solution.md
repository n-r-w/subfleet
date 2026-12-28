# Technical Solution: Web Workbench Embedded Terminal Tab (RM13)

## Problem Statement
See [problem.md](problem.md), [terms.md](terms.md), [prd.md](prd.md), and the conceptual mockup [mockup.html](mockup.html).

Web Workbench needs a daemon-managed, multi-tab interactive PTY terminal mounted as the fourth tab (`Terminal`) in the right Inspector panel (`Activity | Changes | Files | Terminal`), scoped to `(task_id, verified cwd)`, with a wider shared horizontal resize limit for the right Inspector panel and lazy-loaded xterm.js rendering.

## Proposed Solution

The solution adds a focused vertical slice following Subfleet's Clean Architecture boundaries:

1. **Daemon PTY infrastructure (`internal/infra/ptyterm`)**: Wraps `github.com/creack/pty` to spawn the user's interactive shell (`$SHELL`, falling back to `/bin/bash` then `/bin/sh`) in a verified working directory with `TERM=xterm-256color` and `COLORTERM=truecolor`, decoupled from any HTTP request context. One internal wait goroutine owns `cmd.Wait()` so process exit is observed once and `-pid` is never signaled after reaping. `Close()` signals the shell process group (`SIGHUP` + `SIGTERM` to `-pid` while alive before reap), closes the PTY master FD, waits up to `1 s` for leader exit, and escalates to `SIGKILL` on `-pid` if the leader is still running (guaranteeing termination of the owned shell with best-effort hangup to background or uncooperative jobs).
2. **Terminal session use case (`internal/usecase/terminal`)**:
   - Separates **scope lookup** (finding the recorded `(task_id, physical_cwd)` for listing already-open sessions even after a worktree is removed) from **launch eligibility** (verifying canonical path equality, Antigravity auth protection, live linked worktree, and recorded Git identity — honoring a selected member's recorded `GitCommonDir` even when its path equals an unbound root's).
   - Manages in-memory sessions grouped by `(task_id, canonical_cwd)` using `github.com/armon/circbuf` (`256 KiB` per session, already in `go.mod`) for bounded output retention, synchronized under the session mutex with `bytes.Clone` replay snapshots.
   - Enforces **single active interactive attachment** per session: re-attaching atomically snapshots the ring buffer, registers the new attachment, invalidates any superseded prior attachment (blocking further `Write`/`Resize` calls and canceling both read/write bridge directions promptly), and checks attachment pointer identity on `Detach()`.
   - Orders final output before exit: once the shell exits, the session gives the PTY reader a brief grace window (`200 ms`) to drain buffered terminal bytes (then closes the master FD if still held by a stray child) before emitting a single `exit` event.
   - Enforces session limits (`16` per scope, `64` total including in-flight creates), registering the task-scoped pending create slot **before** the first directory lookup and coordinating against `CloseTasks` (permanent chat/project deletion) and `BeginShutdown` / `Close` (daemon shutdown) so a racing launch reaps its PTY instead of publishing into a deleted or shutting-down registry.
3. **TypeSpec contract & Web controller (`api/operator/main.tsp`, `internal/controller/web`)**: Declares REST endpoints (`GET /api/v1/web/tasks/{id}/terminals`, `POST /api/v1/web/tasks/{id}/terminals`, `DELETE /api/v1/web/terminals/{id}`) and the streaming WebSocket endpoint (`GET /api/v1/web/terminals/{id}/ws`, tagged `web` + `streaming`) in TypeSpec. The Web controller handles REST via generated strict handlers and upgrades WebSocket connections via `github.com/coder/websocket` (whose default Origin validation enforces same-authority `host:port` matching against `r.Host` before attaching or resizing, rejecting mismatched browser `Origin` headers with HTTP `403` in both local and LAN modes).
4. **Web Workbench UI (`web/src/`)**:
   - Removes the fixed `560 px` max width cap on `Activity` in `web/src/state/usePanels.ts`, relying on the existing dynamic center budget (`width - leftWidth - 360`) and double-click reset to `320 px`.
   - Adds `'terminal'` to `InspectorTab` in `web/src/state/useReview.ts`, preserving the subagent pathname when selecting `Terminal` from Subagent Detail, and carrying only `?panel=terminal` across explicit chat-to-chat selections in `Chats.tsx` / `BoardCard.tsx` when `Terminal` is already active.
   - Guards `MonitorShell.tsx`'s global `Escape` listener so `Escape` pressed inside the focused terminal viewport goes to the PTY instead of leaving Subagent Detail.
   - Mounts a lazy-loaded `TerminalPane` (`web/src/components/terminal/`) behind `ChunkErrorBoundary` as the fourth Inspector tab in `MonitorShell.tsx`, using `@xterm/xterm`, `@xterm/addon-fit`, and `@xterm/addon-web-links` with dark/light theme sync and `ResizeObserver`-driven PTY resizing.

### Folder structure
```text
api/operator/
  main.tsp                               # Modified: add WebTerminal* models, REST routes, and WS streaming route
internal/
  infra/ptyterm/                         # New: creack/pty process-group adapter + integration tests
    service.go
    service_integration_test.go
  usecase/terminal/                      # New: session registry, circbuf replay, single-attachment handoff, lifecycle cleanup
    interfaces.go
    interfaces_mock_test.go
    service.go
    session.go
    scope.go
    service_test.go
  usecase/workspace/
    task_directory.go                    # Modified: implement terminal.DirectoryResolver with shared checkout verification
  usecase/lifecycle/
    interfaces.go, service.go, delete.go # Modified: optional Terminals cleanup hook on committed task/project deletion
  repository/inspection/
    review.go                            # Modified: add TaskSessionOrigin implementing terminal.SessionOriginReader
  controller/web/
    interfaces.go                        # Modified: add TerminalUsecase + TerminalAttachment contracts
    service.go                           # Modified: wire terminal use case and register WS route
    terminal.go                          # New: terminal REST handlers
    terminal_socket.go                   # New: coder/websocket streaming bridge
    terminal_types.go                    # New: controller-owned terminal contract types & sentinel errors
    terminal_test.go                     # New: unit tests for REST and Origin rejection before attachment
  app/
    service.go                           # Modified: construct ptyterm + terminal usecase, wire web/lifecycle, BeginShutdown + Close on shutdown
    web_terminal_integration_test.go     # New: daemon-level integration tests (PTY, replay, Origin 403, delete, shutdown)
web/
  package.json, package-lock.json        # Modified: add @xterm/xterm, @xterm/addon-fit, @xterm/addon-web-links
  vite.config.ts                         # Modified: add lazy vendor-xterm chunk group (dev proxy unchanged)
  build/startupPolicy.ts                 # Modified: enforce lazy isolation for xterm packages and TerminalPane module/CSS
  src/api/client.ts, types.ts            # Modified: typed helpers for list/create/close terminal endpoints
  src/state/usePanels.ts                 # Modified: remove fixed 560px Activity ceiling; clamp stored width dynamically
  src/state/useReview.ts                 # Modified: add 'terminal' tab; preserve session pathname when selecting Terminal
  src/components/chats/Chats.tsx         # Modified: preserve ?panel=terminal when switching chats while Terminal is active
  src/components/workstages/BoardCard.tsx # Modified: preserve ?panel=terminal when opening a chat while Terminal is active
  src/components/shell/
    TopBar.tsx                           # Modified: update inspector toggle label to include Terminal (no new button)
    MonitorShell.tsx                     # Modified: add 4th Inspector tab, lazy TerminalPane behind ChunkErrorBoundary, Escape guard
  src/components/terminal/               # New: lazy-loaded terminal tab UI and xterm viewport
    TerminalPane.tsx
    TerminalViewport.tsx
    TerminalPane.css
    theme.ts
    TerminalPane.test.tsx
tests/
  web_terminal_test.go                   # New: full daemon E2E test (REST + live WebSocket PTY + replay + close + delete cleanup)
```

### Data Models
- **In-memory `terminal.session`** (daemon memory only; no SQLite migration because PTY processes do not survive daemon restarts):
  - `id string`: opaque random identifier (`term_<hex>`).
  - `taskID string`: owning task/chat ID.
  - `cwd string`: recorded canonical physical working directory for the scope.
  - `title string`: display label derived from shell basename with monotonic per-scope index when >1 (`zsh`, `zsh 2`, ...).
  - `shell string`: executable path used to launch the shell.
  - `createdAt time.Time`: creation timestamp.
  - `status web.TerminalStatus` (`running` | `exited`) and `exitCode mo.Option[int]`.
  - Synchronized `circbuf.Buffer` (`256 KiB`) and single active attachment slot (`active *attachment`).
- **OpenAPI / TypeSpec DTOs (`api/operator/main.tsp`)**:
  - `WebTerminalStatus`: `"running" | "exited"`.
  - `WebTerminalSession`: `{ id, task_id, cwd, title, shell, status, exit_code?, created_at }`.
  - `WebTerminalErrorCode`: `"unknown_task" | "unknown_session" | "unknown_terminal" | "no_working_directory" | "missing_directory" | "protected_path" | "stale_checkout" | "limit_reached" | "invalid_input"`.
  - `WebTerminalError`: `{ code: WebTerminalErrorCode, error: string }`.
  - `WebTerminalListResponse`: `{ cwd?: string, sessions: WebTerminalSession[], launch_error?: WebTerminalError }`.
  - `WebTerminalCreateRequest`: `{ session_id?: string, cols?: int32, rows?: int32 }`.

### Programming Interfaces
Every interface belongs to its consumer package, and every concrete implementation declares a compile-time interface assertion directly under its struct (including returned handle types):

- `internal/controller/web/interfaces.go`:
  - `TerminalUsecase`:
    - `ListTerminals(ctx, target TerminalTarget) (TerminalList, error)`
    - `CreateTerminal(ctx, req CreateTerminalRequest) (TerminalSession, error)`
    - `AttachTerminal(ctx, id string, size mo.Option[TerminalSize]) (TerminalAttachment, error)`
    - `CloseTerminal(ctx, id string) error`
  - `TerminalAttachment`:
    - `Replay() []byte`
    - `Events() <-chan TerminalEvent` (ordered live output, followed by the single exit event if the shell exits or has already exited)
    - `Write(ctx, data []byte) error`
    - `Resize(ctx, size TerminalSize) error`
    - `Done() <-chan struct{}` (closed on replacement, overflow, explicit close, or shutdown so both bridge directions exit promptly)
    - `Detach()`
  - Implemented by `internal/usecase/terminal.Service` (`var _ web.TerminalUsecase = (*Service)(nil)`) and private `attachment` (`var _ web.TerminalAttachment = (*attachment)(nil)`).
- `internal/usecase/lifecycle/interfaces.go`:
  - `Terminals`: `CloseTasks(ctx context.Context, taskIDs []string)`
  - Implemented by `internal/usecase/terminal.Service` (`var _ lifecycle.Terminals = (*Service)(nil)`).
- `internal/usecase/terminal/interfaces.go`:
  - `DirectoryResolver`:
    - `VerifyTaskTerminalDirectory(ctx context.Context, taskID string, gitCommonDir mo.Option[string]) (string, error)` (verifies the registered task root and any shared-root member identity)
    - `TaskTerminalScope(ctx context.Context, taskID string) (string, error)` (returns recorded task `PhysicalCWD` even when the worktree was removed, failing only on unknown task or missing recorded cwd)
    - `VerifySessionDirectory(ctx context.Context, physicalCWD string, gitCommonDir mo.Option[string]) (string, error)` (verifies canonical equality, host protection, existence, and optional recorded Git common-dir identity)
    - Implemented by `internal/usecase/workspace.Service` (`var _ terminal.DirectoryResolver = (*Service)(nil)`).
  - `SessionOriginReader`:
    - `TaskSessionOrigin(ctx context.Context, taskID, sessionID string) (SessionOrigin, error)` (joins `taskroot.VisibleRootsCTE` + `task_owners` + `sessions`, returning recorded `PhysicalCWD` and optional `GitCommonDir`, or the terminal port's `ErrUnknownTask` / `ErrUnknownSession`)
    - Implemented by `internal/repository/inspection.Service` (`var _ terminal.SessionOriginReader = (*Service)(nil)`).
  - `PTYRunner` and `PTYProcess`:
    - `Start(ctx context.Context, spec PTYSpec) (PTYProcess, error)`
    - `PTYProcess`: `Shell() string`, `Read([]byte) (int, error)`, `Write(ctx context.Context, data []byte) (int, error)`, `Resize(cols, rows uint16) error`, `Wait() (int, error)`, `Close() error`
    - Implemented by `internal/infra/ptyterm.Service` (`var _ terminal.PTYRunner = (*Service)(nil)`) and private `process` (`var _ terminal.PTYProcess = (*process)(nil)`).
- Daemon lifecycle methods on concrete `*terminal.Service` (wired directly in `internal/app/service.go`, not via an app-only interface):
  - `BeginShutdown()` (stops new launches and closes active attachments immediately so hijacked WebSockets unblock before HTTP drain)
  - `Close(ctx context.Context) error` (waits for any racing in-flight launches to reap and terminates all remaining PTY processes)

Dependency direction verification (DAG, zero cycles):
- `controller/web` ← `usecase/terminal`
- `usecase/lifecycle` ← `usecase/terminal`
- `usecase/terminal` ← `usecase/workspace`, `repository/inspection`, `infra/ptyterm`
- `app` wires concrete implementations.

### Contracts
1. **REST endpoints (`/api/v1/web/...`)**:
   - `GET /api/v1/web/tasks/{id}/terminals?session_id=<optional>`: resolves the recorded scope (returning `404` only on unknown task/session), lists existing sessions matching `(task_id, cwd)`, and checks launch eligibility to populate optional `launch_error` when creation is currently unavailable (for example, removed worktree or protected path) so existing tabs stay discoverable and closable.
   - `POST /api/v1/web/tasks/{id}/terminals`: verifies live directory eligibility (rejecting removed/stale/protected directories with `403`/`409`/`422`), checks session caps (`409` with `limit_reached`), starts a PTY with clamped initial `cols`/`rows` (default `80×24`, bounds `10..500` × `2..200`), and returns `201 WebTerminalSession`.
   - `DELETE /api/v1/web/terminals/{id}`: terminates the PTY process group and removes the session, returning `204` (`404` if unknown).
2. **WebSocket stream (`GET /api/v1/web/terminals/{id}/ws?cols=<optional>&rows=<optional>`)**:
   - Upgraded via `coder/websocket.Accept` with default same-authority `Origin` validation against `r.Host` **before** attaching or resizing (rejecting mismatched browser `Origin` headers with `403` in both local and LAN modes).
   - Attaches using a context tied to daemon shutdown (not solely `r.Context()` after hijack) plus connection cancellation.
   - Applies optional valid `cols`/`rows` resize before replaying the ring buffer.
   - **Server → Client**: Binary frames carry raw PTY bytes. After the optional binary replay chunk, the server always sends the text frame `{"type":"replay_end"}` before any live binary output or `{"type":"exit","exit_code":<int>}`. The viewport gates stdin until xterm finishes parsing replay so historical terminal enquiries cannot write to the shell. Attachment errors use `{"type":"error","error":"<msg>"}`.
   - **Client → Server**: Binary frames carry raw stdin bytes written to the PTY; Text frames carry JSON control messages `{"type":"resize","cols":<int>,"rows":<int>}`.
   - Server enforces bounded write deadlines (`5 s`), sets WebSocket incoming message read limit to `256 KiB` (accommodating large pastes), and sends periodic WebSocket pings (`20 s`); write/ping failure or superseding attachment closes the socket cleanly without killing the PTY.

### Behavior and Configuration
- **Directory resolution & safety**:
  - When `session_id` is omitted, `VerifyTaskTerminalDirectory` runs the same root policy as the file browser's `ResolveTaskDirectory`; `TaskTerminalScope(ctx, taskID)` supplies the recorded `PhysicalCWD` for listing existing sessions even if the checkout was removed.
  - When `session_id` is provided, `TaskSessionOrigin(ctx, taskID, sessionID)` verifies real membership via `task_owners` and returns recorded `(PhysicalCWD, GitCommonDir)`. Launch uses `VerifyTaskTerminalDirectory` for a member at the recorded root, checking both root eligibility and any member Git identity against one directory verification and, when needed, one checkout observation. A distinct member directory uses `VerifySessionDirectory` (canonical path equality, host protection, and Git common-dir match when recorded).
- **Atomic replay + single attachment replacement**:
  - `AttachTerminal` acquires the session mutex once, copies `bytes.Clone(ring.Bytes())`, invalidates the previous attachment (closing its `Done()` and event channels), and installs the new attachment with a bounded event channel (`64` chunks). If the exit code is already known, it queues the exit event before releasing the mutex. The bridge sends replay, then `replay_end`, then queued events. `Write`, `Resize`, and `Detach` compare the attachment pointer with the active slot before acting.
  - The PTY read loop writes to `circbuf` and delivers to the single active attachment; if the attachment channel is full (stalled viewer), the session invalidates and closes the active attachment so the PTY reader never blocks and the viewer can reconnect with fresh replay.
- **In-flight admission, task deletion, and daemon shutdown**:
  - `CreateTerminal` checks `shuttingDown` and total cap and registers a task-scoped pending create slot under the registry lock **before** the first directory lookup, reserving the per-scope cap once the canonical `cwd` is resolved and before spawning the PTY. Admission is cancelable by the request; the spawned shell and published output reader are not request-bound.
  - `CloseTasks(ctx, taskIDs)` (called from `lifecycle.delete` after commit and before `live.ForgetTasks`, never on archive or rollback) cancels any in-flight launches for those `taskIDs`, removes matching sessions, and terminates their PTYs. Any racing launch that finishes after cancellation sees its canceled flag under the lock and closes the PTY immediately without publishing it.
  - Daemon shutdown calls `s.terminals.BeginShutdown()` alongside `s.workspaces.BeginShutdown()` (stopping admission and invalidating all active attachments before HTTP drain) and calls `s.terminals.Close(shutdownCtx)` after HTTP drain and before workspace/database close.
- **Inspector resize (`web/src/state/usePanels.ts`)**:
  - `sizes.Activity` removes the fixed `560 px` ceiling (keeping `min: 240`, `initial: 320`); dynamic `limit = Math.max(min, budget - leftWidth)` where `budget = width - 360`.
  - Stored `subfleet:activity-width` accepts any finite number `>= min` on read; `rightWidth` clamps dynamically to `Math.min(activityWidth, Math.max(min, budget - leftWidth))`.
- **Frontend route preservation, visibility gating & auto-start flow**:
  - `useReview.ts` adds `'terminal'` to `InspectorTab` plus a shared helper beside `taskPath` carrying `?panel=terminal` across explicit chat-to-chat navigation (`Chats.tsx`, `BoardCard.tsx`) only when `Terminal` is already active (stripping `session`, `diff`, `file`, and `worktree`). Selecting `Terminal` while viewing a subagent detail route preserves `location.pathname`.
  - `MonitorShell.tsx` mounts the lazy `TerminalPane` only when `activity.visible && route.panel === 'terminal'` (so a collapsed Inspector never loads xterm, spawns a shell, or supersedes another tab's attachment; collapsing detaches the WebSocket while keeping the daemon PTY running).
  - `TerminalPane` keys queries by `[taskId, sessionId]`, passing `session_id` to both `GET` and `POST`, tracks explicit last-tab closure by canonical returned `(task_id, cwd)` scope, and guards async auto-start results against stale scope transitions.
  - Opening `Terminal` with `sessions.length === 0` and no `launch_error` auto-starts one shell once per canonical scope; explicitly closing the last tab shows a quiet empty state (`New terminal`) rather than immediately respawning.
  - `MonitorShell.tsx` skips its global `Escape` close/back handler when `event.target` is inside the terminal viewport so `Escape` reaches interactive terminal programs.
  - Plain HTTP LAN clipboard fallback: if `navigator.clipboard` is unavailable, copy/paste falls back cleanly to browser native selection/paste events without breaking key input.
- **No new configuration keys** are required. Development Vite proxy (`web/vite.config.ts`) is left untouched; local verification runs against the embedded daemon.

## Performance and Resource Considerations
- **Cold-load transfer**: The lazy `TerminalPane` dependency graph includes `TerminalPane.css` and a separate `vendor-xterm` group for xterm and its add-ons. `web/build/startupPolicy.ts` enforces exclusion from the initial Workbench load.
- **Memory & FDs**: Bounded at `256 KiB` ring buffer × `64` max sessions (`<= 16 MiB` ring memory) plus at most one active WebSocket attachment and one PTY master FD per session.
- **Latency**: Binary WebSocket frames forward PTY reads directly without JSON escaping or base64 overhead.

## Rollout and Data Migration
No database migrations or configuration changes. Existing `subfleet:activity-width` values stored in `localStorage` remain valid and compatible.

## Security Considerations
- **Origin enforcement (local & LAN)**: Browser WebSocket handshakes use `GET`, which Go's `http.CrossOriginProtection` allows as a safe method. `coder/websocket.Accept` enforces same-authority (`host:port`) browser `Origin` matching against `r.Host` before session attachment, blocking cross-site WebSocket hijacking (`CSWSH`) with HTTP `403` on both local and LAN listeners while allowing non-browser same-host clients without an `Origin` header.
- **Antigravity auth protection**: All terminal working directories pass through `workspace.Service`'s existing host-file protection (`antigravity.NewAuthPathDenier`), preventing shell launches inside protected auth directories.
- **CSP compatibility**: Existing `connect-src 'self'` allows same-authority `ws:`/`wss:` upgrades under CSP Level 3; `style-src 'self' 'unsafe-inline'` already permits xterm.js inline styles.
- **Trust boundary note**: See [Trusted LAN access](../../../operation.md#trusted-lan-access) for the risks of exposing an interactive shell with the operator's host permissions.

## Overengineering and Overspecification Considerations
- **Complexity**:
  - Reusing `github.com/armon/circbuf` (already in `go.mod`) and single-attachment replacement eliminates a custom ring buffer and multi-writer conflict logic.
  - Reusing `workspace.Service` and `inspection.Service` keeps directory/auth/worktree verification in its single owning layer.
  - Intentionally omitted: multi-writer collaborative PTY input, `/proc` process-tree scanning for detached background jobs, persistent tmux-backed terminal survival across daemon restarts, Vite dev-server origin-rewriting proxy, split-pane terminals, global keyboard shortcuts, and context-menu entries.
- **Accepted limitations**:
  - Raw `256 KiB` ring-buffer replay may start mid-escape-sequence or omit earlier full-screen TUI state (not a full server-side terminal emulator).
  - Direct-listener WebSocket Origin validation compares browser authority (`host:port`) via `coder/websocket`'s default check (sufficient for HTTP direct listeners; no TLS/mixed-scheme reverse-proxy auth is assumed).
  - Closing a tab guarantees terminating the owned shell leader with group `SIGHUP`/`SIGTERM` → `SIGKILL` while ownership is known before reaping; detached or uncooperative background jobs receive best-effort kernel hangup rather than a `/proc` process-tree reaper.
  - Managed worktree removal does not inspect or block on open operator terminal tabs (same as external terminals); existing tabs remain discoverable and closable via `GET`/`DELETE` while new launches are rejected.
- **Overall assessment**: Minimal, idiomatic vertical slice matching every existing Subfleet architecture convention.
- **Implementation discretion**: Exact ANSI color hex values within Subfleet's dark/light palette, exact WebSocket ping interval (`15–30 s`), `ResizeObserver` debounce (`50–100 ms`), and internal helper splits within `internal/usecase/terminal` and `web/src/components/terminal`.

## Open Questions
None.

## References
- [problem.md](problem.md) - Observed problem and boundary
- [terms.md](terms.md) - Feature terminology
- [prd.md](prd.md) - Requirements and critical scenarios
- [mockup.html](mockup.html) - Conceptual UI mockup
- [ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md) - Web Workbench controls and layout guidelines
