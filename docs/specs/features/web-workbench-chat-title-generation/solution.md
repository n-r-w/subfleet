# Technical Solution: Automatic Chat Title Generation in Web Workbench (RM52)

## Problem Statement

See [problem.md](problem.md), [terms.md](terms.md), [prd.md](prd.md), and [mockup.html](mockup.html).

Constraints applied:
- Backward compatibility of config, API, indexes, and DB schema is not required, except existing session rows and titles must be preserved via SQLite migration.
- Do not modify `Composer` or chat-start / launch logic.
- Edits to `api/operator/main.tsp` must be strictly additive.
- Place new UI styles in local CSS files and respect `web/build/startupPolicy.ts`.
- Never access Antigravity authentication tokens outside a standard `agy acp` launch.

## Proposed Solution

1. **Shared Stateless One-Shot Text Generation Runner (`domain/textgen` + `usecase/textgen` + `pi`/`codex`/`acp`)**:
   Extract the one-shot CLI generation engine out of `usecase/gitops` into `internal/usecase/textgen` (owning single-consumer driver/catalog port types) and `internal/domain/textgen` (owning cross-consumer generation prompt/completion values, backend status, `CommandError`, `ErrNoBackend`, and `CleanOutput`). Each consumer constructs its own stateless `usecase/textgen.Service` instance with its own explicit driver registrations: RM46 Git drafting keeps `[pi, codex]` (preserving RM46 `DEC.02`), while RM52 chat title generation registers `[pi, codex, acp]`. Drivers optionally implement `EligibilityChecker.CheckTextGen(backend config.Backend) error`, used uniformly for listing, RM50 validation, `Auto` selection, and dispatch so incompatible backend configurations (such as Antigravity with native `--agent` or `--dangerously-skip-permissions` in `extra_args`) are excluded from one-shot generation without affecting ordinary chats. `Generate` returns the selected backend installation name alongside output or error so callers retain actionable attribution even under `Auto`.
2. **Single-Owner Title Provenance and Post-Commit Trigger (`039_chat_title_provenance.sql` + `repository/execution` + `execution` notifier)**:
   Add `title_source TEXT NOT NULL DEFAULT ''` to `managed_chats` (migrating existing non-NULL titles to `'manual'`), using one typed provenance vocabulary in `internal/domain/chat` (`TitleSourceNone`, `TitleSourceFallback`, `TitleSourceGenerated`, `TitleSourceManual`). Keep `internal/repository/execution` as the sole writer for `managed_chats.title` and `title_source`: `storeChat` writes `'manual'` on rename, `persistAttempt` writes `'fallback'` guarded by `WHERE orchestrator_id = ? AND title IS NULL`, and a focused `title.go` file on `repository/execution.Service` implements `usecase/chattitle.Repository` (reading position 0 of the exact committed `(owner, attempt_id)` with image manifest count and canonical `projectid.Key` plus visible project display label matching `workspace.Project.Label()`, and applying generated titles via atomic CAS `WHERE orchestrator_id = ? AND title_source = 'fallback'` without advancing execution revision). Return `InitialTitleAttempt` on `chat.Receipt` (internal commit fact only, not a client or replay field) when `persistAttempt` affected a row, and publish via one execution-owned helper wired with `executor.ConfigureTitleNotifier` from live actor commits (`publishCommit`) and actorless stop commits (`stop.go`), keeping startup recovery fallback-only and leaving `CreateChat`, `startChat`, `ReserveChat`, and `Composer` untouched.
3. **Background Chat Title Service and Standalone Diagnostics State (`domain/chattitle` + `usecase/chattitle`)**:
   Construct a standalone mutex-protected `chattitle.Diagnostics` state before `settingsuc.New` so the `chat.title` RM50 namespace registration clears stale failures after successful PATCH/DELETE commits without any circular constructor or import dependency. `usecase/chattitle.Service` owns daemon-scoped background execution with bounded concurrency (2 slots), a 45-second per-run timeout, per-task registration/cancellation (canceled on successful new manual rename commits and daemon shutdown), and shutdown draining before SQLite closes. Before acquiring a worker slot or loading prompts from SQLite, the worker performs a fast global `enabled` preflight check; after acquiring a slot and loading the prompt record, it discards preflight values and re-resolves effective project-scoped settings once (rechecking `enabled`, without introducing cross-scope SQLite transactions).
4. **Settings UI, Single-Source Prompt Preview, and Additive Status API (`api/operator/main.tsp` + lazy settings tabs)**:
   Register RM50 namespace `chat.title` (`enabled` bool off by default, global `backend`/`model`/`thinking`, global + per-project `instructions`). Add one strictly additive endpoint `GET /api/v1/web/chat-titles/status` returning eligible backends, optional `last_failure` (mapped to plain-language + verbatim CLI stderr at the web controller boundary), and `prompt_template` (pre-framed template segments and project placeholder produced directly by `domain/chattitle`'s prompt builder so the UI inserts edits without duplicating separator/framing rules). Add a `Chat titles` tab to global `SettingsModal` (mounted lazily on first activation, preserved across tab switches, refetching status on tab reactivation without disturbing unsaved edits) and a lazy-loaded `ProjectChatTitleSettingsTab` to `ProjectSettingsModal` gated on `registered` for both Git and non-Git projects, using RM50 `source`/`explicit`/`inherited_value`, `ReadIssue` error recovery, local `chat-title-settings.css`, and `web/build/startupPolicy.ts` guards.

```mermaid
flowchart LR
    Exec["usecase/execution (publishCommit + actorless stop + Rename)"] -->|TitleNotifier| TitleUC["usecase/chattitle"]
    TitleUC -->|Repository| ExecRepo["repository/execution (sole title writer)"]
    TitleUC -->|SettingsReader| SettingsUC["usecase/settings (RM50)"]
    SettingsUC -->|OnChanged -> Clear| Diag["chattitle.Diagnostics"]
    TitleUC --> Diag
    TitleUC -->|TextRunner [pi,codex,acp]| TextGenTitle["usecase/textgen (title instance)"]
    GitOps["usecase/gitops (RM46)"] -->|TextRunner [pi,codex]| TextGenGit["usecase/textgen (git instance)"]
    TextGenTitle -->|CatalogReader| Catalog["usecase/catalog"]
    TextGenGit -->|CatalogReader| Catalog
    TextGenTitle -->|Generator| DriversAll["infra/driver/{pi,codex,acp}"]
    TextGenGit -->|Generator| DriversGit["infra/driver/{pi,codex}"]
    TitleUC -->|NotifyTasksChanged| Live["usecase/live -> SSE fleet_changed/task_changed"]
    WebUI["SettingsModal / ProjectSettingsModal"] -->|RM50 settings + GET /chat-titles/status| WebCtrl["controller/web"]
    WebCtrl --> SettingsUC
    WebCtrl --> TitleUC
```

### Folder structure

```txt
- internal/pkg/texthygiene (new) - shared pure binary/data-URI/JSON-media/protocol redaction extracted from usecase/memory
- internal/domain/textgen (new) - cross-consumer Backend, CommandError, ErrNoBackend, CleanOutput
- internal/usecase/textgen (new) - consumer-owned Generator/Request/CatalogReader/CatalogBackend ports, stateless Service (eligibility, priority selection, Generate returning selected backend)
- internal/domain/chat (existing) - add TitleSource constants and internal Receipt.InitialTitleAttempt field
- internal/domain/chattitle (new) - RM50 chat.title NamespaceSpec/decoder, prompt template builder, head+tail PreparePrompt, 80-rune NormalizeTitle, typed FailureKind/Failure
- internal/repository/sqlite/migrations/039_chat_title_provenance.sql (new) - managed_chats.title_source column + legacy backfill to 'manual'
- internal/repository/execution (existing) - update persistAttempt/storeChat for title_source + Receipt.InitialTitleAttempt; add title.go implementing usecase/chattitle.Repository
- internal/usecase/chattitle (new) - standalone Diagnostics, background worker (enabled check, concurrency cap 2, 45s timeout, per-task cancel, shutdown drain)
- internal/infra/driver/pi (existing) - update textgen.go to usecase/textgen.Request and domain/textgen.CommandError
- internal/infra/driver/codex (existing) - update textgen.go to usecase/textgen.Request, domain/textgen.CommandError, and 64 KiB cap on out.txt reads
- internal/infra/driver/acp (existing) - add isolated one-shot textgen.go, Eligible launch check, and optional TextGenProfile hook
- internal/infra/driver/acp/antigravity (existing) - implement TextGenProfile (launch eligibility rejecting extra_args --agent/--dangerously-skip-permissions, private temp log file, disjoint unique ephemeral tools:[] agent file removed on close with no wildcard sweep)
- internal/usecase/memory (existing) - delegate shared redaction helpers to internal/pkg/texthygiene
- internal/usecase/catalog (existing) - return []usecase/textgen.CatalogBackend from Backends (replacing gitopsuc.CatalogBackend)
- internal/usecase/gitops (existing) - consume usecase/textgen via consumer-owned TextRunner interface, mapping ErrNoBackend -> gitops.ErrNoWritingBackend
- internal/usecase/settings (existing) - add optional post-commit OnChanged hook on NamespaceRegistration invoked after commit (including reset) regardless of re-read failure
- internal/usecase/execution (existing) - add TitleNotifier / ConfigureTitleNotifier, notify post-commit on InitialTitleAttempt > 0 (publishCommit + actorless stop), CancelTask on committed non-replayed Rename
- internal/controller/web (existing) - own ChatTitleUsecase/ChatTitleStatus (carrying domain/chattitle.Template and domain/chattitle.Failure), format user-facing failure diagnostics, project DisplayDiagnostic with raw fallback, add GetChatTitleStatus handler, map domain/textgen.CommandError in gitops_errors.go
- internal/app (existing) - construct textgen instances, titleDiag before settings, wire chat.title namespace, chattitle.Service, ConfigureTitleNotifier before Restore, and drain before db.Close
- api/operator/main.tsp (existing) - additively append WebChatTitleFailure, WebChatTitlePromptTemplate, WebChatTitleStatusResponse, and GET /api/v1/web/chat-titles/status
- web/src/api/chatTitles.ts (new) - typed fetch helper for GET /api/v1/web/chat-titles/status
- web/src/components/settings/ChatTitlesForm.tsx (new) - global and project chat title preferences editor (imports chat-title-settings.css)
- web/src/components/settings/ProjectChatTitleSettingsTab.tsx (new) - lazy project settings tab wrapper
- web/src/components/settings/chat-title-settings.css (new) - local deferred CSS for chat title settings
- web/src/components/settings/settings-tabs-overflow.css (new) - shared local deferred CSS for scrollable settings dialog tab strips
- web/src/components/settings/SettingsModal.tsx (existing) - add Chat titles tab (lazy-mounted on first visit, kept mounted across tabs)
- web/src/components/settings/settings-modal.css (existing) - keep modal-specific panel and slot rules
- web/src/components/projects/ProjectSettingsModal.tsx (existing) - add lazy Chat titles tab (kept mounted after first visit) for registered Git and non-Git projects + shared tab overflow styles
- web/build/startupPolicy.ts (existing) - guard .sf-chat-title-settings, .sf-settings-dialog, .sf-project-settings-dialog, ChatTitlesForm, and ProjectChatTitleSettingsTab
- docs/roadmap.md (existing) - mark RM52 Implemented and link specification documents
```

### Data Models

- **`managed_chats` table (`039_chat_title_provenance.sql`)**:
  - Adds `title_source TEXT NOT NULL DEFAULT ''`.
  - Migration sets `title_source = 'manual'` for all existing rows where `title IS NOT NULL`, preserving existing session rows and titles unconditionally.
- **Title Provenance Vocabulary (`internal/domain/chat`)**:
  - `TitleSourceNone = ""`, `TitleSourceFallback = "fallback"`, `TitleSourceGenerated = "generated"`, `TitleSourceManual = "manual"`.
- **RM50 Namespace `chat.title` (`internal/domain/chattitle/settings.go`)**:
  - `enabled` (`KindBool`, default `false`, `AllowProjectOverride: false`).
  - `backend` (`KindString`, default `""`, `AllowProjectOverride: false`, `AllowEmpty: true`, `MaxLength: 128`).
  - `model` (`KindString`, default `""`, `AllowProjectOverride: false`, `AllowEmpty: true`, `MaxLength: 256`).
  - `thinking` (`KindString`, default `""`, `AllowProjectOverride: false`, `AllowEmpty: true`, `MaxLength: 64`).
  - `instructions` (`KindString`, default `DefaultInstructions`, `AllowProjectOverride: true`, `AllowEmpty: true`, `MaxLength: 16384`).
- **First-Prompt Record (`internal/usecase/chattitle/interfaces.go`)**:
  - `PromptRecord`: `TitleSource string`, `Body string`, `ImageCount int`, `ProjectKey mo.Option[string]`, `ProjectName string`.
- **Typed In-Memory Failure State (`internal/domain/chattitle/status.go`)**:
  - `FailureKind`: `FailureNoBackend`, `FailureTimedOut`, `FailureEmptyOutput`, `FailureCommand`.
  - `Failure`: `Kind FailureKind`, `Backend mo.Option[string]`, `Detail string` (external stderr or underlying diagnostic), `Timeout time.Duration`, `OccurredAt time.Time`.

### Programming Interfaces

All interfaces belong to their consuming packages (`ifaceguard`-compliant, acyclic import graph):
- `internal/usecase/textgen`:
  - `Request` (`Backend config.Backend`, `Model mo.Option[string]`, `Thinking mo.Option[string]`, `SystemPrompt string`, `Prompt string`).
  - `Generator` (`GenerateText(ctx, Request) (string, error)`).
  - Optional `EligibilityChecker` (`CheckTextGen(backend config.Backend) error`) checked uniformly by `usecase/textgen.Service` for listing, validation, `Auto` selection, and dispatch (separating launch configuration eligibility from current availability).
  - `Registration` (`Driver driver.Kind`, `Generator Generator`).
  - `CatalogBackend` (`Name`, `Config`, `Available`, `Diagnostic`, `Failure`) + `CatalogReader` (`Backends(ctx) []CatalogBackend`, `LookupBackend(name) (config.Backend, bool)`), provided by `usecase/catalog` so settings validation checks the active snapshot without probing CLI availability.
- `internal/domain/textgen`:
  - Cross-consumer domain values shared by callers and the runner: `Backend` (`Name`, `Available`, `Diagnostic`, `DisplayDiagnostic`), `Prompt` (`Backend`, `Model`, `Thinking`, `SystemPrompt`, `Input`), `Completion` (`Text`, `Backend`), `CommandError`, `ErrNoBackend`, `CleanOutput`.
- `internal/usecase/gitops`:
  - `TextRunner` (`Backends(ctx) []domaintextgen.Backend`, `Generate(ctx, domaintextgen.Prompt) (domaintextgen.Completion, error)`), asserted directly on `usecase/textgen.Service`.
- `internal/usecase/chattitle`:
  - `Repository` (`LoadFirstPrompt(ctx, taskID, attemptID) (PromptRecord, bool, error)`, `ApplyGeneratedTitle(ctx, taskID, title) (bool, error)`), provided by `repository/execution.Service`.
  - `SettingsReader` (`Resolve(ctx, ns, projectKey) (settings.ResolvedNamespace, error)`), provided by `usecase/settings`.
  - `TextRunner` (`Backends(ctx) []domaintextgen.Backend`, `Generate(ctx, domaintextgen.Prompt) (domaintextgen.Completion, error)`), asserted directly on `usecase/textgen.Service`.
  - `LiveNotifier` (`NotifyTasksChanged(taskIDs []string)`), provided by `usecase/live`.
- `internal/usecase/execution`:
  - `TitleNotifier` (`TriggerInitialTitle(taskID string, attemptID int64)`, `CancelTask(taskID string)`), wired via `ConfigureTitleNotifier`, provided by `usecase/chattitle`.
- `internal/usecase/settings`:
  - `NamespaceRegistration.OnChanged func(context.Context, settings.Scope)`: optional post-commit callback invoked after `ApplyPatch` commits (including full reset) regardless of any subsequent re-read error.
- `internal/controller/web`:
  - `ChatTitleUsecase` (`ChatTitleStatus(ctx) ChatTitleStatus`), provided by `usecase/chattitle` (returning `web.ChatTitleStatus` directly or mapping `domain/chattitle.Failure` inside `controller/web` — putting `ChatTitleStatus` in `controller/web` and asserting `_ web.ChatTitleUsecase = (*Service)(nil)` in `usecase/chattitle` matches `gitops`, `quota`, `memory`, `workstage`, and `projectgroup` across the codebase!).
- `internal/infra/driver/acp`:
  - Optional `TextGenProfile` interface (`ValidateTextGen(backend config.Backend) error`, `PrepareTextGen(ctx LaunchContext) (Session, error)`), implemented by `infra/driver/acp/antigravity`.

### Contracts

- **Shared Settings API (unchanged)**:
  - `GET /api/v1/web/settings?namespace=chat.title`, `PATCH /api/v1/web/settings/chat.title`, `DELETE /api/v1/web/settings/chat.title`.
  - `GET /api/v1/web/projects/{projectKey}/settings?namespace=chat.title`, `PATCH /api/v1/web/projects/{projectKey}/settings/chat.title`, `DELETE /api/v1/web/projects/{projectKey}/settings/chat.title`.
  - Validation rejects unknown or textgen-ineligible non-empty `backend` names with `400 validation_failed` on field `backend`.
- **Chat Title Status API (strictly additive in `api/operator/main.tsp`)**:
  - `GET /api/v1/web/chat-titles/status` -> `200 WebChatTitleStatusResponse`:
    - `backends: WebWritingBackend[]` (eligible configured `pi`, `codex`, `acp` backends with `name`, `available`, `diagnostic?`).
    - `prompt_template: WebChatTitlePromptTemplate` (`before_instructions: string`, `after_instructions: string`, `empty_instructions_prompt: string`, `project_placeholder: string`, all rendered from `domain/chattitle`'s prompt builder).
    - `last_failure?: WebChatTitleFailure` (`backend?: string`, `error: string`, `occurred_at_ms: int64`).
- **Git Writing Backends API (unchanged)**:
  - `GET /api/v1/web/git/writing-backends` stays unchanged and serves RM46's `[pi, codex]` runner.
- **Task Projections and SSE (unchanged)**:
  - `GET /api/v1/web/tasks` and `GET /api/v1/web/tasks/{id}` continue serving `managed_chats.title` as `WebTask.title`.
  - `live.NotifyTasksChanged([]string{taskID})` wakes fleet and watched-task subscribers without clearing execution write faults.

### Behavior and Configuration

1. **First-Prompt Trigger & Execution Lifecycle**:
   - `persistAttempt` sets `title = r.Messages[0].Title(), title_source = 'fallback'` guarded by `WHERE orchestrator_id = ? AND title IS NULL`. When `RowsAffected() == 1`, `ChangeChat` returns `receipt.InitialTitleAttempt = v.Version.AttemptID`.
   - `execution.Service` notifies `TitleNotifier.TriggerInitialTitle(taskID, receipt.InitialTitleAttempt)` after successful commits in `chatActor.publishCommit` and actorless stop (`stop.go`) when `receipt.InitialTitleAttempt > 0`. Startup recovery (`restoreChats`) remains fallback-only.
   - `CommandChat` notifies `TitleNotifier.CancelTask(i.Target)` after a successful, non-replayed `chat.Rename` commit.
   - `chattitle.Service.TriggerInitialTitle(taskID, attemptID)`:
     - Under mutex, rejects triggers if shutting down or if `taskID` is already registered; otherwise registers a cancellable child context and increments `sync.WaitGroup` atomically before spawning the goroutine.
     - Inside the goroutine (always removing `taskID` from the map and calling `wg.Done()` on exit):
       1. Resolve global `chat.title` settings first (`projectKey = mo.None[string]()`). If `!prefs.Enabled`, return immediately with zero prompt DB reads and zero semaphore waits!
       2. Acquire one slot from the concurrency semaphore (capacity 2), exiting quietly if canceled while waiting.
       3. Load `(PromptRecord, ok)` via `Repository.LoadFirstPrompt(ctx, taskID, attemptID)`. Exit quietly if `!ok` or `TitleSource != chat.TitleSourceFallback`.
       4. Discard preflight values and re-resolve effective `chat.title` settings once for `record.ProjectKey` (yielding `enabled`, `backend`, `model`, `thinking`, `instructions` from one `Resolve` call without cross-scope transactional reads); if `!prefs.Enabled`, exit quietly.
       5. Sanitize `record.Body` with `texthygiene.SanitizeEmbedded` (single embedded structured-media scan -> URI/token substitution -> long raw base64 redaction) and strip producer-owned markers via `texthygiene.StripPlaceholders`, then call `domain/chattitle.PreparePrompt(sanitized, usabilityText, sanitized != record.Body, record.ImageCount)`:
          - Skip if raw text is whitespace-only or if placeholder-stripped text leaves only whitespace (or empty JSON/wrapper punctuation when redaction occurred).
          - Reserve space for any image marker (`\n\n[image attached]` or `\n\n[N images attached]`) **inside** the 8,000-rune budget, applying head+tail truncation around `\n\n[... content truncated ...]\n\n` (snapping cleanly to nearby whitespace/newline boundaries when possible) so the combined prepared input never exceeds 8,000 runes.
       6. Build system prompt via `domain/chattitle.BuildSystemPrompt(record.ProjectName, prefs.Instructions)` (where `record.ProjectName` uses the visible `workspace.Project.Label()` display name) and user input wrapped in `<first_user_prompt>\n...\n</first_user_prompt>`.
       7. Invoke `TextRunner.Generate` under a 45-second timeout child context.
       8. On error: if the task context was canceled (manual rename or daemon shutdown), exit silently without recording a failure; otherwise log `slog.WarnContext` with full error chain/stderr and record typed `Failure` (preserving `res.Backend` when selected, distinguishing `ErrNoBackend` with structured `CommandError.Diagnostic` detail, timeout, and command failure) in `Diagnostics`.
       9. Normalize via `domain/chattitle.NormalizeTitle(res.Text)` (owning `domaintextgen.CleanOutput` inside `NormalizeTitle`, repeating at most once if the first pass removed an outer wrapper, followed by JSON `{"title":...}` unwrap, first non-empty line, iterative strip of headings/bullets/labels/quotes/emphasis, whitespace collapse, trailing `.`/`:`/`;`/`,` trim, placeholder echo rejection, 80-rune word-boundary cap with `…`). If empty, log warning, record `FailureEmptyOutput` with `res.Backend`, and exit quietly.
       10. Persist via `Repository.ApplyGeneratedTitle(ctx, taskID, title)`. If `applied == true`, call `Diagnostics.Clear()` and `LiveNotifier.NotifyTasksChanged([]string{taskID})`. If `applied == false`, manual rename or deletion won; log debug and leave state unchanged.
2. **ACP One-Shot Isolation and Profile Outcome Classification (`internal/infra/driver/acp/textgen.go`)**:
   - `CheckTextGen(backend)`: looks up profile; if profile implements `TextGenProfile`, delegates eligibility validation to `ValidateTextGen(backend)` (for Antigravity: rejects `extra_args` containing `--agent` or `--dangerously-skip-permissions` before `--`, without breaking ordinary chats; validates backend settings).
   - `GenerateText(ctx, req)`:
     - Checks eligibility, merges profile env, resolves executable via `proc.LookPath`, creates isolated empty temp dir `dir`.
     - For Antigravity (`TextGenProfile.PrepareTextGen`): creates a private temp log file under `p.logsDir`, creates a disjoint unique agent definition file in `agents_dir` (`os.CreateTemp(agentsDir, "subfleet-titlegen-*.md")`) rendered with `infraag.RenderAgentDefinition` and `Tools: &[]string{}` (`tools: []`), launches `agy acp --disable-telemetry --log-file <logPath> --agent <agentName>` plus validated `ExtraArgs` (never `--dangerously-skip-permissions`), forwards `SessionValidator` readiness checks, and removes ONLY its own created `.md` file and log file on close (no wildcard glob sweep of `agents_dir`), logging any non-nil teardown error without altering the primary outcome.
     - For generic ACP: reuses generic profile session launch with `backend.Bin` and `backend.ExtraArgs`.
     - Initializes ACP with `handshake.HeadlessCapabilities()`, opens session with zero `mcpServers` (using profile/ACP native system prompt delivery when supported, else prepending system prompt), invokes optional `SessionValidator` readiness validation before applying options, applies `Model`/`Thinking` via `handshake.ApplyOptions` with `OptionFallbackIDs`, sends one `session/prompt` via shared `submission.NewTextPromptParams` / `submission.DecodeStopReason`, correlates the prompt response requiring `end_turn` completion, collects assistant output through the session's `updates.Coalescer` / `StreamFilter` (capped at 64 KiB), runs `sess.ClassifyTurn(...)` BEFORE closing/deleting the private diagnostic log so in-band provider errors (such as quota exhaustion or verification failures) return `*domaintextgen.CommandError` rather than becoming a chat title, immediately cancels any `session/request_permission` reverse request and fails, rejects any other reverse request with `-32601` and fails, fails on any `tool_call`/`tool_call_update` notification, sends `session/cancel` briefly on context cancellation, tears down the process group via `proc.WithLaunchMarkerTeardown()`, and logs any non-nil teardown errors (`process.Close`, `closeSession`, `os.RemoveAll`).
3. **Web Workbench Settings UI**:
   - Uses `['settings', project]` query key (full namespace list, matching `GitWritingForm` so RM50 cache invalidations remain coherent) and `['settings', 'chatTitleStatus']` (with `<ReadIssue />` on both queries so failed reads never impersonate an empty backend list).
   - Uses RM50 `field.source`, `field.explicit`, and `field.inherited_value` (together with local unsaved edits) for badges (`Project`, `Global`, `Default`, `Inherited`, `Custom`), sparse edits (`PATCH` values/reset), and `Reset` vs explicit empty `Clear`.
   - Renders the live full-prompt preview directly from `status.prompt_template` (`before_instructions`, `after_instructions`, `empty_instructions_prompt`, `project_placeholder`) + unsaved `instructions` edits (substituting the project's visible display name in Project Settings, or `project_placeholder` globally).
   - Global `SettingsModal`: adds `Chat titles` tab (lazy-mounted on first visit, kept mounted across tab switches, refetching `chatTitleStatus` whenever reactivated without disturbing unsaved edits), with enable/disable `Switch` (off by default), conditional `last_failure` banner (shown only when present), Backend/Model/Thinking grid (editable even while off, rendering daemon-formatted `diagnostic` text directly), Instructions textarea, and prompt preview.
   - `ProjectSettingsModal`: accepts `registered` from `ProjectDialogs` and renders the lazy `Chat titles` tab (kept mounted after first visit while reusing its initial `chatTitleStatus` read across tab switches) for registered projects (**both Git and non-Git**; omitted for observed-only unregistered projects), editing per-project `instructions` override with inline `Reset`/`Clear`, prompt preview, and a compact note when global automatic chat titles are off.

## Performance and Resource Considerations

- Disabled by default: one lightweight in-memory/SQLite global settings check when a first turn is acknowledged; zero prompt reads, zero subprocesses, zero token spend.
- Enabled: bounded to at most 2 concurrent daemon-wide 45-second runs, 8,000-rune combined input cap, and 64 KiB output cap across `pi`, `codex` (including `out.txt`), and `acp`.
- Startup bundle budgets (`<= 140 KiB` entry, `<= 600 KiB` total Brotli) preserved: `ChatTitlesForm`, `ProjectChatTitleSettingsTab`, and `chat-title-settings.css` are exclusively inside lazy modals and guarded in `web/build/startupPolicy.ts`.

## Release Process and Data Migration

- Prerequisites, compatibility, and migrations: Goose migration `039_chat_title_provenance.sql` adds `managed_chats.title_source` and backfills `'manual'` for all existing rows with non-NULL `title`. Existing sessions and titles are preserved intact.
- Release order: single local binary (`task build-web` then Go build); SQLite migration runs automatically at daemon startup.
- Rollback: Goose down migration drops `title_source`; Subfleet's migration runner applies upward migrations only and rejects newer schema versions on older binaries, so rolling back to an older binary requires running the down migration explicitly first.

## Security Considerations

- Auxiliary invocations cross an external model-provider boundary with user-supplied prompt text.
- Binary/base64 payloads and Subfleet internal tokens (`orchestrator_token`, `sfo_...`) are redacted prior to model submission.
- Prompt injection is bounded by `<first_user_prompt>` delimiters, empty temp working directories, disabled MCP/tools on `pi`, built-in `tools: []` plus zero session-injected MCP servers and client-side refusal of permissions/tool RPCs/notifications on Antigravity `acp` (note: this does not override arbitrary pre-existing peer-side local MCP server configs), read-only sandbox on `codex`, and client-side refusal on generic `acp`.
- Antigravity authentication tokens are never read, copied, or passed separately (`AGENTS.md`).

## Overengineering and Overspecification Considerations

- Complexity:
  - Sharing `usecase/textgen` removes existing Git-specific coupling from `pi`/`codex` drivers and `catalog.Backends` while keeping RM46 and RM52 driver registration sets cleanly separate.
  - Keeping title persistence inside `repository/execution` maintains one authority owner for `managed_chats.title` and `title_source` instead of splitting writes across two stores.
  - Standalone `chattitle.Diagnostics` breaks settings/worker construction coupling cleanly without adding a new DB table or observer port.
  - Accepted limitations (documented, proportionate to single-owner local v1): abrupt daemon crash between committed fallback and worker completion may leave the fallback title (no restart replay to avoid duplicate spend); deleting a chat after dispatch may finish the bounded in-flight call while CAS prevents resurrection; startup recovery remains fallback-only.
- Overall assessment: Lean, strictly Clean Architecture compliant, and proportionate.
- Implementation discretion: Internal helper decomposition within packages, exact CSS spacing matching `GitWritingForm`, and fake-CLI test harness structure.

## Open Questions

None.

## References

- [problem.md](problem.md) - Observed problem and boundary
- [terms.md](terms.md) - Feature glossary
- [prd.md](prd.md) - Requirements and critical scenarios
- [mockup.html](mockup.html) - Interactive target UI mockup
- [RM46 Architecture](../web-workbench-git-operations/architecture.md) - Existing Git writing runner design (`DEC.02`)
- [RM50 Solution](../shared-settings/solution.md) - Shared SQLite settings mechanism
- `pingdotgg/t3code` (`packages/provider-core/src/server/textGenerationPrompts.ts`, `textGenerationUtils.ts`, `threadTitleContext.ts`, `apps/server/src/textGeneration/AntigravityTextGeneration.ts`) - External reference
