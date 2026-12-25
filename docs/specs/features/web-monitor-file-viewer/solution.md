# Technical Solution: Viewing and Downloading Transcript-Referenced Files in Web Monitor

## Problem Statement

See [problem.md](problem.md) (`PRM.01`, `PRB.01`-`PRB.03`), [terms.md](terms.md), [prd.md](prd.md) (`FRQ.01`-`FRQ.07`, `NRQ.01`-`NRQ.06`, `SCN.01`-`SCN.08`), and the conceptual UI layout [mockup.html](mockup.html).

Summary of the engineering challenge:
- Allow operators in both local-only and unauthenticated LAN modes to open, preview, and download host files referenced in Web Monitor session transcripts (Markdown file links in answers, bare and backticked paths and `file://` URIs in answers and prompts, and tool file-path arguments), including files located outside `session.cwd`.
- Authorize host file access strictly via daemon-issued, bounded-lifetime opaque grants derived from served transcripts, rejecting unreferenced or tampered targets uniformly without disclosing host path existence and never reading or serving Antigravity authentication token files.
- Render formatted Markdown (with raw toggle), offline syntax-highlighted text/code (with line numbers and `#L` navigation), inline images (including isolated SVG), separate-tab native PDF viewing, oversized/binary metadata fallbacks, and unrestricted streaming downloads without weakening Web Monitor origin security, LAN isolation of MCP/hooks, or `sfw` compatibility.

## Proposed Solution

### Overview

When `internal/usecase/webmonitor` maps projected transcript entries (for both `GET /api/v1/sessions/{id}` snapshots and live `/api/v1/web/stream` `transcript_patches`), it extracts transcript file references (Markdown links in answers, recognizable bare and backticked paths and explicit `file://` URIs in both answers and prompts, and tool path arguments), resolves relative paths against the session working directory, and registers each path through a consumer-owned `FileGrantIssuer` interface. A dedicated usecase (`internal/usecase/webfile`) stores cryptographically random, bounded-lifetime, deduplicated grants in memory, classifies files for preview or download, and reads host files exclusively through a consumer-owned `HostFileReader` adapter (`internal/infra/hostfile`) that enforces symlink resolution, non-blocking regular-file checks with `O_NOFOLLOW | O_NONBLOCK`, and injected path-denial predicates. The Web Monitor controller (`internal/controller/web`) exposes two additive TypeSpec-declared endpoints (`GET /api/v1/web/files/{token}` for JSON metadata/text preview and `GET /api/v1/web/files/{token}/content` for streaming images, separate-tab PDFs, and arbitrary-format attachment downloads), while the React SPA rewrites matched transcript links to `/files/{token}#L...` to support both an inline Ant Design `Drawer` overlay (preserving transcript state) and a dedicated `/files/:token` browser tab, automatically refreshing cached session grants after daemon restarts or grant expiry.

```mermaid
---
config:
  layout: elk
  flowchart:
      wrappingWidth: 700
      htmlLabels: true
---
flowchart TD
  subgraph frontend["Web SPA (web/)"]
    direction TB
    transcript_ui["`Transcript View
    Rewrites matched refs to /files/token`"]
    drawer_ui["`Inline Drawer & /files/:token Tab
    Preview, highlight.js, Download`"]
    transcript_ui --> drawer_ui
  end

  subgraph controller["internal/controller/web"]
    direction TB
    web_handlers["`Strict webapi Handlers
    /sessions/{id}, /web/files/{token}`"]
    web_stream["`Streaming Handlers
    /web/stream, /web/files/{token}/content`"]
  end

  subgraph usecases["internal/usecase"]
    direction TB
    webmonitor["`webmonitor
    Extract links, call FileGrantIssuer`"]
    webfile["`webfile
    LRU+TTL grants, classify, open`"]
  end

  subgraph infra["internal/infra"]
    direction TB
    hostfile["`hostfile
    EvalSymlinks, Lstat, OpenFile, PathDenier`"]
    ag_policy["`antigravity
    Fail-closed AuthPathDenier (lexical)`"]
  end

  transcript_ui --> web_handlers
  transcript_ui --> web_stream
  drawer_ui --> web_handlers
  drawer_ui --> web_stream
  web_handlers --> webmonitor
  web_handlers --> webfile
  web_stream --> webmonitor
  web_stream --> webfile
  webmonitor --> webfile
  webfile --> hostfile
  ag_policy -.->|wired by internal/app| hostfile
```

### Key Architectural Choices and Trade-offs

#### 1. Backend-Issued Opaque Capability Grants vs Path-Based API (`FRQ.03`)
- **Decision:** The daemon extracts transcript file references server-side and returns opaque random grant tokens (`TranscriptFileLink`) alongside unmodified transcript text and tool arguments; the file endpoints accept only `{token}`, never raw filesystem paths.
- **Reason:** Agents routinely reference artifacts outside `session.cwd` (such as scratch directories and generated reports), so a `cwd`-only sandbox would break core scenarios (`ASM.03`). Accepting raw paths from the browser without server-side authorization would expose arbitrary host files in unauthenticated LAN mode (`ASM.02`).
- **Consequence:** Unknown, expired, evicted or denied grants return `grant_invalid` without disclosing path or session. Opening a Markdown document extends the same session's grants by one hop; it does not read or scan linked files.

#### 2. In-Memory Bounded LRU+TTL Grant Store with Stdlib `container/list` and Live Tab Grant Refresh (`FRQ.03`, `NRQ.03`, `SCN.05`)
- **Decision:** Store grants inside `internal/usecase/webfile` using a single-mutex `grantStore` built on Go standard library `container/list` + two maps (`byToken` and reverse-dedup `byKey{sessionID, path}`) with injected clock `func() time.Time`, default capacity `10_000` entries, and default TTL `24h`. On the frontend, invalidate cached `sessionDetail` queries on SSE reconnect after a disconnect (re-fetching the active session unconditionally) and perform a single automatic `sessionDetail` refresh + retry when an inline Drawer click hits `grant_invalid`.
- **Reason:**
  - Avoids SQLite schema migrations and background disk-cleanup jobs: opening or refreshing a session re-projects its transcript from SQLite and automatically re-issues valid grants.
  - Existing `MonitorShell.tsx` sets `staleTime: Infinity` and `refetchOnReconnect: false`, and `useWebStream.ts` previously refetched `sessionDetail` on SSE reconnect only when its query status was `'error'`. Without reconnect invalidation and one-shot `grant_invalid` refresh, open browser tabs would show a healthy `Live` indicator while every file link stayed dead after a daemon restart or 24h TTL expiry.
  - Compared to `hashicorp/golang-lru/v2/expirable` (which runs a background ticker goroutine using real wall-clock `time.Now()` and invokes `onEvict` under its internal lock, creating lock-ordering hazards with a secondary deduplication map), a ~70-line stdlib `container/list` store has zero background goroutines, zero deadlock surface, O(1) lookup/refresh/eviction, and deterministic mock-clock testing without sleeps.
- **Consequence:** Open Web Monitor tabs recover file links automatically across daemon restarts and long-lived sessions without manual page reloads or loss of expanded transcript entries/scroll position, while stale standalone `/files/:token` tabs display the explicit expired-link card directing the operator back to the session transcript (`SCN.05`).

#### 3. Separate `internal/usecase/webfile` Usecase Leaving `internal/usecase/transcript` Untouched (`NRQ.06`)
- **Decision:** Keep `internal/usecase/transcript` (shared with `sfw`) completely unchanged. Perform transcript link extraction inside `internal/usecase/webmonitor`, delegating grant issuance through a consumer-owned `webmonitor.FileGrantIssuer` interface implemented by a new `internal/usecase/webfile` package, which in turn delegates OS file I/O through a consumer-owned `webfile.HostFileReader` interface implemented by `internal/infra/hostfile`.
- **Reason:** File grant management, file classification, and host filesystem access are independent of session/project listing and SSE multiplexing (`webmonitor`) and must not pollute the TUI-shared `transcript.Projector` (`sfw`). Consumer-owned interfaces preserve strict Clean Architecture dependency direction and `ifaceguard` compliance with zero import cycles.
- **Consequence:** `sfw`, MCP, and hooks remain completely untouched; `webfile` and `webmonitor` are unit-testable in isolation with `mockgen`-generated mocks.

#### 4. Frontend Offline Syntax Highlighting with `highlight.js/lib/core` (`FRQ.05`, `NRQ.04`, `NRQ.05`)
- **Decision:** Add `highlight.js` to `web/package.json`, importing `highlight.js/lib/core` and registering a curated set of ~25 common programming, config, markup, and shell languages bundled locally by Vite, with a synchronous frontend highlighting cap (`256 KiB` / `10_000` lines) above which valid text files up to `2 MiB` render as safely escaped monospace with line numbers.
- **Reason:** Keeps presentation concerns on the frontend, avoids inflating JSON API payloads with server-rendered HTML or token arrays, guarantees zero external CDN requests (`NRQ.04`), keeps the embedded bundle compact (~40-60 KB gzipped), and prevents main-thread UI stalls on large minified/generated files on narrow mobile LAN devices.
- **Consequence:** Adds one runtime npm dependency in `web/package.json`; oversized-for-highlighting text files (256 KiB..2 MiB) remain fast and fully readable with line numbers and `#L` highlighting.

#### 5. Safe Link Rewriting Inside `marked` and Stripping Unmatched Root-Relative Paths (`FRQ.01`, `FRQ.04`, `NRQ.01`)
- **Decision:** Keep `entry.text` completely unrewritten on the backend (so `CopyButton` always copies original Markdown). In `web/src/markdown/render.ts`, pass the entry's `file_links` lookup table into a per-render `marked` renderer override that rewrites matched link destinations, prose tokens and inline-code paths to `/files/{token}#L...` before passing HTML through `DOMPurify`. Tighten anchor `href` sanitization so unrewritten single-leading-slash paths that do not match valid Web Monitor SPA routes (`/^\/(?:files|projects|sessions)\//` in transcript answers, and only granted viewer routes when rendering Markdown file previews) have their `href` stripped to inert text.
- **Reason:**
  - `/files/{token}` satisfies strict URI sanitization without allowing `file://`, `javascript:`, or untrusted relative targets.
  - Using standard `<a href="/files/{token}#L...">` anchors makes `Ctrl+click`, `Cmd+click`, middle-click, and browser context-menu "Open link in new tab" work natively, while a delegated unmodified primary-click handler opens the inline `Drawer` without navigating away.
  - Stripping unrewritten `/...` host-path links in Markdown file previews and denied-path agent answers prevents clicking an ungranted `/home/...` link from triggering React Router's catch-all `<Navigate to="/" replace />` redirect (`PRB.01`, `FRQ.01`, `FRQ.04`).
- **Consequence:** Zero security regression in Markdown sanitization, zero accidental `/` redirects from ungranted absolute paths, and full native browser link ergonomics.

#### 6. Strict Per-Content-Type Isolation on `/content` Streaming (`FRQ.05`, `FRQ.06`, `NRQ.01`)
- **Decision:** The raw streaming endpoint `GET /api/v1/web/files/{token}/content` allows `Content-Disposition: inline` **only** for an explicit allowlist of safe inline categories (raster images, sandboxed SVG, and PDFs for separate-tab native viewing) when `download` is false. Every other file type (including `.html`, `.xhtml`, `.xml`, `.js`, `.txt`, and binaries) and every request with `download=true` forces `Content-Disposition: attachment`, `Content-Type: application/octet-stream`, `X-Content-Type-Options: nosniff`, and `Content-Security-Policy: default-src 'none'; sandbox`.
- **Reason:** Prevents navigating directly to `/api/v1/web/files/{token}/content` on an `.html` or `.svg` artifact and executing JavaScript in the Web Monitor origin (`SCN.07`).
- **Consequence:** The main SPA keeps its existing strict `object-src 'none'; frame-ancestors 'none'` CSP everywhere; only top-level PDF content responses use `default-src 'none'; script-src 'none'; style-src 'unsafe-inline'; object-src 'self'; frame-ancestors 'none'` so Chromium/Firefox/Safari built-in PDF viewers render reliably in a separate tab with zero script execution.

#### 7. Fail-Closed Provider-Isolated Path-Denial Injection for Antigravity Auth Protection (`NRQ.02`)
- **Decision:** `internal/infra/hostfile` accepts injected `PathDenier func(path string) bool` predicates at construction time, enforces them before any filesystem syscall and again after `filepath.EvalSymlinks`, and opens resolved files with `os.OpenFile(resolved, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)`. The Antigravity-specific policy (`internal/infra/antigravity.NewAuthPathDenier`) applies a **fail-closed deny-by-default subtree policy** across all Antigravity/Gemini user config and state roots (including `~/.gemini` / `~/.gemini/antigravity-cli`, XDG/macOS roots, env overrides, and dynamically reloaded custom Antigravity `data_dir` values supplied via `internal/app`), permitting only explicit non-secret allowlisted paths (`brain/...`, `config/agents/*.md`, `config/mcp_config.json`, `config/hooks.json`).
- **Reason:**
  - A deny-by-default subtree policy cannot fail open if Antigravity introduces a new credential filename or stores auth tokens under `~/.gemini/antigravity-cli` or a custom `data_dir`.
  - Canonicalizing `$HOME` itself (without ever touching `.gemini` or any auth file) plus case-folded matching on `darwin` prevents symlinked-`$HOME` and APFS case-insensitivity bypasses.
  - Using `O_NOFOLLOW | O_NONBLOCK` eliminates symlink/FIFO swap TOCTOU races between `Lstat` and `Open`.
  - Wiring the Antigravity predicate and dynamic `data_dir` lookup strictly inside `internal/app/service.go` keeps `internal/infra/hostfile` and `internal/usecase/webfile` 100% provider-agnostic.
- **Consequence:** Robust fail-closed `NRQ.02` protection across startup and live configuration reloads, testable solely on synthetic paths without ever touching real host credential files.

---

### TypeSpec Contract and Code Generation (`api/operator/`)

All new REST and streaming contracts are defined in `api/operator/main.tsp` and generated via `task generate` (`openapi.yaml`, `api/operator/types.gen.go`, `api/operator/client.gen.go`, `api/operator/webapi/server.gen.go`, and `web/src/api/schema.gen.ts`). Existing `api/operator/server.codegen.yaml` (`exclude-tags: [streaming, web]`) and `api/operator/webapi/server.codegen.yaml` (`include-tags: [web, reload]`, `exclude-tags: [streaming]`) require no tag configuration changes.

#### Additive Transcript Link Models

```tsp
/** One daemon-authorized file reference from a transcript entry, tool argument or Markdown preview. */
model TranscriptFileLink {
  /** Target spelling used to match a link, image or path in the original text. */
  raw_target: string;
  /** Opaque bounded-lifetime grant token issued by the daemon. */
  token: string;
  /** Optional 1-based start line parsed from the reference locator (#L10, #L10-L20, :10). */
  @minValue(1)
  line_start?: integer;
  /** Optional 1-based end line parsed from the reference locator. */
  @minValue(1)
  line_end?: integer;
}
```

Additive optional fields:
- `TranscriptToolArgument`: add `file_links?: TranscriptFileLink[];`
- `TranscriptEntry`: add `file_links?: TranscriptFileLink[];`

#### Link availability (FRQ.07)

Transcript and Markdown grants are candidates, not evidence that a file exists. The browser renders text immediately and sends distinct tokens in batches to `GET /api/v1/web/file-availability`. The daemon checks each granted path once per batch using the same policy and symlink resolution as opening, without reading file contents. Only confirmed tokens become active. A new mention can trigger a fresh check because the agent may have created or removed the file since an earlier mention. Each newly opened document checks its own targets against the current filesystem. Opening and downloading still validate the grant and file independently.

#### New File Inspection and Content Endpoints

Both enums declare explicit `@extension("x-enum-varnames", #[...])` matching existing Web Monitor enums in `api/operator/main.tsp` to prevent constant name collisions in `api/operator/types.gen.go` (such as existing `Text HistoryOutputKind = "text"`). `WebFileResponse.text` uses `@extension("x-omitempty", false)` and `@extension("x-omitzero", true)` (matching `WebSessionDetail.response` and `HistoryPayload.text`) so empty 0-byte text/Markdown files serialize `"text": ""` rather than dropping `text` under `encoding/json/v2`.

```tsp
/** Rendering category selected by the daemon for a transcript-authorized file. */
@extension(
  "x-enum-varnames",
  #[
    "WebFilePreviewMarkdown",
    "WebFilePreviewText",
    "WebFilePreviewImage",
    "WebFilePreviewPDF",
    "WebFilePreviewOversized",
    "WebFilePreviewBinary"
  ]
)
enum WebFilePreviewKind {
  markdown,
  text,
  image,
  pdf,
  oversized,
  binary,
}

/** Machine-readable error code for Web Monitor file viewer failures. */
@extension(
  "x-enum-varnames",
  #[
    "WebFileErrorGrantInvalid",
    "WebFileErrorFileNotFound",
    "WebFileErrorPermissionDenied",
    "WebFileErrorNonRegularFile",
    "WebFileErrorInternalError"
  ]
)
enum WebFileErrorCode {
  grant_invalid,
  file_not_found,
  permission_denied,
  non_regular_file,
  internal_error,
}

/** Structured error payload returned by Web Monitor file endpoints. */
model WebFileErrorDetail {
  code: WebFileErrorCode;
  error: string;
  /** Resolved/referenced host path when the grant is valid and failure occurred on the host file. Omitted on grant_invalid. */
  path?: string;
  /** Originating session ID when the grant is valid so standalone tabs can link back to the session. Omitted on grant_invalid. */
  session_id?: string;
}

/** Metadata and optional inline text payload for one transcript-authorized file. */
model WebFileResponse {
  token: string;
  session_id: string;
  name: string;
  path: string;
  @minValue(0)
  size: int64;
  media_type: string;
  preview_kind: WebFilePreviewKind;
  /** Optional language hint for offline frontend syntax highlighting when preview_kind is text. */
  language?: string;
  /** UTF-8 file contents when preview_kind is markdown or text (empty string preserved for 0-byte files). */
  @extension("x-omitempty", false)
  @extension("x-omitzero", true)
  text?: string;
  file_links?: TranscriptFileLink[];
  /** Preview byte cap reported when preview_kind is oversized. */
  @minValue(1)
  preview_limit_bytes?: int64;
}

@get
@route("/api/v1/web/files/{token}")
@operationId("GetWebFile")
@tag("web")
@doc("Inspect metadata and inline text/Markdown preview for a transcript-authorized file grant.")
op getWebFile(
  @path token: string,
): WebFileResponse
  | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 403; @body detail: WebFileErrorDetail; }
  | { @statusCode status: 404; @body detail: WebFileErrorDetail; }
  | { @statusCode status: 422; @body detail: WebFileErrorDetail; }
  | { @statusCode status: 500; @body detail: WebFileErrorDetail; };

@get
@route("/api/v1/web/files/{token}/content")
@operationId("GetWebFileContent")
@tag("web")
@tag("streaming")
@doc("Stream raw bytes for an image, separate-tab PDF, or attachment download of a transcript-authorized file.")
op getWebFileContent(
  @path token: string,
  @query download?: boolean,
): {
  @header contentType: string;
  @body content: bytes;
} | { @statusCode status: 400; @body detail: ErrorDetail; }
  | { @statusCode status: 403; @body detail: WebFileErrorDetail; }
  | { @statusCode status: 404; @body detail: WebFileErrorDetail; }
  | { @statusCode status: 422; @body detail: WebFileErrorDetail; }
  | { @statusCode status: 500; @body detail: WebFileErrorDetail; };
```

HTTP route mounting in `internal/controller/web/service.go`:
- `GET /api/v1/web/files/{token}` is served automatically by the generated `webapi.StrictServerInterface` handler (`(*Service).GetWebFile`).
- `GET /api/v1/web/files/{token}/content` (excluded from `webapi.StrictServerInterface` via `@tag("streaming")`, matching `GetWebStream`) is registered directly on `s.apiMux` via `apiMux.HandleFunc("GET /api/v1/web/files/{token}/content", s.serveWebFileContent)` (named `serveWebFileContent` to avoid colliding with the existing static-asset helper `serveFileContent` in `internal/controller/web/static.go`). Go's `http.ServeMux` automatically handles `HEAD` on `GET` patterns.
- Query parameter `download` on `/content` is parsed strictly (absent -> `false`; single value accepting strictly `"true"`/`"false"`/`"1"`/`"0"`; duplicate or invalid values -> `400 ErrorDetail`).
- Because both routes live under `/api/v1/web/*`, they automatically inherit `Cache-Control: no-store`, query-string validation, loopback admission on the main/local listener, and `http.NewCrossOriginProtection()` on the dedicated LAN listener, while remaining completely isolated from `/mcp` and `/api/v1/hooks/*`.

---

### Module Boundaries and Dependency Direction

Verified import graph (strict acyclic DAG; no cycle with existing packages):
- `internal/controller/web` -> imports `api/operator/webapi`, `internal/domain/*`, stdlib, `mo` (zero `usecase` or `infra` imports).
- `internal/usecase/webmonitor` -> imports `internal/controller/web`, `internal/usecase/transcript`, `internal/domain/*`, `github.com/yuin/goldmark`, stdlib, `mo`.
- `internal/usecase/webfile` -> imports `internal/controller/web`, `internal/usecase/webmonitor`, stdlib, `mo`.
- `internal/infra/hostfile` -> imports `internal/usecase/webfile`, stdlib (`os`, `syscall`, `path/filepath`).
- `internal/infra/antigravity` -> remains free of `internal/domain/*` imports (adds pure lexical `NewAuthPathDenier` and `ProtectedEnvAndFlagRoots(env map[string]string, extraArgs []string) []string`, zero filesystem reads of protected paths).
- `internal/infra/driver/tmux` & `internal/infra/driver/acp` -> follow their existing optional profile capability pattern (`ManagedDefinitionProfile`, `StartupCleaner`) by adding an optional `ProtectedPathsProfile` interface (`ProtectedRoots(profileSettings []byte, env map[string]string, extraArgs []string) []string`) in `interfaces.go` and exposing a provider-neutral `ProtectedPaths(cfg config.Config) []string` method on `tmux.Service` and `acp.Service` (keeping `tmux.decodeProfileBackendSettings` unexported).
- `internal/infra/driver/tmux/antigravity` & `internal/infra/driver/acp/antigravity` -> implement `ProtectedPathsProfile`, combining `tmux/antigravity`'s decoded `data_dir` with shared `antigravity.ProtectedEnvAndFlagRoots(env, extraArgs)` (`--gemini-dir`, `GEMINI_CLI_HOME`, and `<XDG_{CONFIG,DATA}_HOME>/{antigravity,Antigravity}`).
- `internal/usecase/catalog` -> adds `Config() config.Config` exposing the active immutable config snapshot for composition wiring in `internal/app`.
- `internal/app` -> imports all concrete packages above and wires them in `internal/app/service.go`.

#### Consumer-Owned Interfaces and Concrete Implementations

1. **`internal/controller/web`**:
   - `interfaces.go`:
     - Add sentinel errors: `ErrFileGrantInvalid`, `ErrFileNotFound`, `ErrFilePermissionDenied`, `ErrFileNonRegular`.
     - Add consumer-owned interface `FileUsecase`:
       ```go
       type FileUsecase interface {
           InspectFile(ctx context.Context, token string) (FileInspectView, error)
           OpenFile(ctx context.Context, token string) (OpenedFile, error)
       }
       ```
     - Extend `New(webMode, webAddr string, monitor MonitorUsecase, files FileUsecase, reloader ReloadUsecase) *Service` (and internal `newWithAssets`).
   - `types.go`:
     - Add `TranscriptFileLink` (`RawTarget`, `Token`, `LineStart mo.Option[int]`, `LineEnd mo.Option[int]`).
     - Add `FileLinks []TranscriptFileLink` to `TranscriptEntry` and `TranscriptToolArgument`.
     - Add `FilePreviewKind`, `FileInlineKind` (`FileInlineNone`, `FileInlineRasterImage`, `FileInlineSVG`, `FileInlinePDF`), `FileInspectView` (with `FileLinks []TranscriptFileLink` and `Text mo.Option[string]` so `Some("")` encodes `"text": ""` while `None` omits it), `OpenedFile` (`Name`, `Path`, `SessionID`, `Size`, `MediaType`, `InlineKind`, `Content io.ReadSeekCloser`), and `FileGrantError` (typed error wrapper carrying `Path`, `SessionID`, and sentinel cause so `controller/web` populates `WebFileErrorDetail.Path` and `WebFileErrorDetail.SessionId` on valid-grant host errors while omitting both on `ErrFileGrantInvalid`).
   - `files.go`:
     - Implements `(*Service).GetWebFile` (strict handler) and `(*Service).serveWebFileContent` (streaming handler with strict `?download` parsing, per-type CSP, `Content-Disposition`, and `http.ServeContent`).
     - Maps every non-empty unrecognized/malformed/expired/evicted/tampered/denied token uniformly to `404 grant_invalid` (no `path`, no `session_id`), and maps valid-grant host errors to `404 file_not_found`, `403 permission_denied`, `422 non_regular_file`, or `500 internal_error` (skipping JSON body writes when `r.Method == http.MethodHead`).

2. **`internal/usecase/webmonitor`**:
   - `interfaces.go`:
     - Add consumer-owned interface `FileGrantIssuer`:
       ```go
       type FileGrantIssuer interface {
           IssueGrant(sessionID, resolvedPath string) string
       }
       ```
     - Extend `New(repo SessionQueryRepository, source SessionSource, launches map[driver.Kind]LaunchReader, grants FileGrantIssuer) *Service`.
   - `file_links.go`:
     - Keep tool-specific argument selection here. Use [fileref](../../../../internal/utils/fileref/) for Markdown and plain-text extraction, resolving distinct targets against the session working directory before issuing grants.
   - `service.go`, `stream.go`, `mapping.go`:
     - Pass `sessionID`, `sessionCWD` (`cmp.Or(detail.Summary.CWD, detail.Summary.PhysicalCWD)` in `GetSessionDetail`; `cmp.Or(record.CWD, record.PhysicalCWD)` in `transcriptStream`), and `grants` when mapping `TranscriptEntry` in both `GetSessionDetail` and `transcriptStream` (`nextTranscriptOrInitialSummary`).
     - `transcriptStream` caches `sessionCWD` from its initial `GetWebSession` call in `OpenStream`.
     - Update all existing callers of `webcontroller.New`/`newWithAssets` and `webmonitor.New`, `exhaustruct_v5`-checked `TranscriptEntry`/`TranscriptToolArgument` literals across `internal/controller/web` and `internal/usecase/webmonitor`, and regenerate `interfaces_mock_test.go` via `go generate ./...`.

3. **`internal/usecase/webfile`**:
   - `interfaces.go`:
     - Consumer-owned `HostFileReader` interface and sentinel errors (`ErrDenied`, `ErrNotFound`, `ErrPermission`, `ErrNonRegular`):
       ```go
       type HostFileReader interface {
           IsDenied(path string) bool
           Open(ctx context.Context, path string) (HostFile, error)
       }
       type HostFile struct {
           Path    string
           Size    int64
           Content io.ReadSeekCloser
       }
       ```
   - `service.go`:
     - `Service` holding `reader HostFileReader`, `grants *grantStore`, `maxPreviewBytes int64` (default `2 * 1024 * 1024`), `now func() time.Time`.
     - Compile-time interface assertions directly under `Service`:
       ```go
       var (
           _ webcontroller.FileUsecase  = (*Service)(nil)
           _ webmonitor.FileGrantIssuer = (*Service)(nil)
       )
       ```
     - `New(reader HostFileReader, now func() time.Time) *Service` (defaults: capacity `10_000`, TTL `24h`, `maxPreviewBytes = 2 MiB`).
     - Derives display/download `Name` from `filepath.Base(grant.path)` and checks extension classification against `grant.path` first (falling back to symlink target `HostFile.Path` when `grant.path` has no extension), preserving referenced filenames on content-addressed symlinks while reporting `grant.path` cleanly.
     - When `reader.Open` returns `webfile.ErrDenied` (for example after a symlink swap or post-reload custom `data_dir`), returns bare `webcontroller.ErrFileGrantInvalid` (never wrapped in `FileGrantError`) so `path` and `session_id` remain omitted.
   - `grants.go`:
     - Unexported `grantStore` using `sync.Mutex`, `container/list`, `byToken map[string]*list.Element`, `byKey map[grantKey]*list.Element` (`grantKey{sessionID, path}`), capacity `10_000`, TTL `24h`, and `crypto/rand` 16-byte tokens encoded via `base64.RawURLEncoding`.
   - `classify.go`:
     - Pure classification functions using `switch` statements / helper functions (no package-level mutable maps or slices, complying with `gochecknoglobals`): extension-to-preview-kind & language-hint lookups, binary-extension fast path, 8 KiB UTF-8/NUL sniffing (handling multi-byte rune truncation at sample end, and re-validating NUL bytes + `utf8.Valid` across the full read buffer up to 2 MiB for unknown-extension files > 8 KiB), MIME detection, and `InlineKind` selection.

4. **`internal/infra/hostfile`**:
   - `service.go`:
     - `type PathDenier func(path string) bool`
     - `type Service struct { deniers []PathDenier }`
     - Compile-time assertion: `var _ webfile.HostFileReader = (*Service)(nil)`
     - `New(deniers ...PathDenier) *Service`
     - `IsDenied(path string) bool`: cleans path and checks all `deniers` in memory (zero disk I/O).
     - `Open(ctx context.Context, path string) (webfile.HostFile, error)`:
       1. Check `if err := ctx.Err(); err != nil { return webfile.HostFile{}, err }` before filesystem I/O.
       2. Validate `filepath.IsAbs(cleanPath)` and reject if `IsDenied(cleanPath)` -> `webfile.ErrDenied`.
       3. `resolved, err := filepath.EvalSymlinks(cleanPath)` (maps `os.ErrNotExist` -> `ErrNotFound`, `os.ErrPermission` -> `ErrPermission`).
       4. Reject if `IsDenied(resolved)` -> `webfile.ErrDenied` (catches symlink indirection before `Lstat`/`OpenFile`).
       5. `info, err := os.Lstat(resolved)` -> reject if `!info.Mode().IsRegular()` -> `webfile.ErrNonRegular` (cleanly rejects directories, FIFOs, sockets, and devices).
       6. `f, err := os.OpenFile(resolved, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)` (annotated with justified `//nolint:gosec // G304` since path is strictly grant-authorized and `PathDenier`-checked; maps `syscall.ELOOP` -> `ErrDenied`, `syscall.ENXIO`/`syscall.EOPNOTSUPP` -> `ErrNonRegular` for socket races, `os.ErrNotExist` -> `ErrNotFound`, `os.ErrPermission` -> `ErrPermission`), eliminating symlink/FIFO swap TOCTOU races.
       7. `finfo, err := f.Stat()` and re-verify `finfo.Mode().IsRegular()` on the open descriptor (closing `f` and returning `ErrNonRegular` if raced).
       8. Return `webfile.HostFile{Path: resolved, Size: finfo.Size(), Content: f}`.

5. **`internal/infra/antigravity` & driver `ProtectedPathsProfile` hooks**:
   - `internal/infra/antigravity/auth_paths.go` (pure, zero `internal/domain/*` imports, zero filesystem reads of Antigravity directories/files):
     - `ProtectedEnvAndFlagRoots(env map[string]string, extraArgs []string) []string`: extracts `--gemini-dir <path>` and `--gemini-dir=<path>` from `extraArgs`, reads `GEMINI_CLI_HOME` directly as a protected root, and scopes `XDG_CONFIG_HOME` and `XDG_DATA_HOME` strictly to `<dir>/antigravity` and `<dir>/Antigravity` (never returning raw XDG roots such as `~/.config`).
     - `NewAuthPathDenier(extraRoots func() []string) func(string) bool`: fail-closed deny-by-default subtree predicate.
     - Protected roots:
       - `$HOME/.gemini` (covering `~/.gemini/antigravity-cli`, `~/.gemini/antigravity`, `~/.gemini/config`, and root files), `$HOME/.config/antigravity`, `$HOME/.config/Antigravity`, `$HOME/Library/Application Support/Antigravity`, `$GEMINI_CLI_HOME` (if set), `<$XDG_CONFIG_HOME>/{antigravity,Antigravity}` and `<$XDG_DATA_HOME>/{antigravity,Antigravity}` (if set), plus any dynamic roots returned by `extraRoots()`.
       - Expands leading `~/` against `$HOME` on every static and dynamic root (ignoring empty or non-absolute paths after expansion), evaluates `filepath.EvalSymlinks` on `$HOME` itself at construction time (never touching `.gemini` or any auth file), normalizes Darwin `/tmp` -> `/private/tmp` and `/var` -> `/private/var` prefixes uniformly on every root, and uses case-folded path matching on `darwin`.
     - Explicit non-secret allowlist within protected roots (evaluated consistently even when roots overlap, such as `$HOME/.gemini` and `$HOME/.gemini/antigravity-cli`):
       - `<root>/brain/...`, `<root>/antigravity/brain/...`, `<root>/antigravity-cli/brain/...` (session reports/artifacts under `brain/`), `<root>/config/agents/*.md`, `<root>/config/mcp_config.json`, `<root>/config/hooks.json`. Everything else under a protected root is denied by default.
     - Note: `$HOME/.config/orca/...` (Orca scratch/artifact directories) is outside these roots and remains fully readable.
   - `internal/infra/driver/tmux` & `internal/infra/driver/acp`: define optional `ProtectedPathsProfile` in `interfaces.go` and provider-neutral `ProtectedPaths(cfg config.Config) []string` on `tmux.Service` (keeping `decodeProfileBackendSettings` unexported) and `acp.Service`. `tmux/antigravity` returns configured `data_dir` plus `antigravity.ProtectedEnvAndFlagRoots(env, extraArgs)`; `acp/antigravity` returns `antigravity.ProtectedEnvAndFlagRoots(env, extraArgs)`.

6. **`internal/app/service.go`**:
   - Wires `agDenier := antigravity.NewAuthPathDenier(func() []string { cfg := agents.Config(); return slices.Concat(terminal.ProtectedPaths(cfg), acpDriver.ProtectedPaths(cfg)) })`.
   - Constructs `hostFiles := hostfile.New(agDenier)` and `webFiles := webfile.New(hostFiles, time.Now)`.
   - Passes `webFiles` into `webmonitor.New(..., webFiles)` and `webcontroller.New(webMode, webAddr, monitor, webFiles, lifecycle)`.

---

### Transcript and Document File Reference Extraction (`FRQ.01`, `FRQ.02`, `FRQ.07`)

#### 1. Separate URL/Markdown vs Raw POSIX Path Parsing
To avoid corrupting literal `%` characters in raw OS filenames while still decoding percent-encoded Markdown and `file://` URLs:
- **`parseMarkdownFileRef(rawTarget, sessionCWD)`** (used for `answer` Markdown links and `prompt` `file://` URIs):
  1. Reject empty strings, pure fragments (`#...`), protocol-relative URLs (`//...`), and explicit non-`file` URI schemes (matching `^[a-zA-Z][a-zA-Z0-9+.-]*://` where scheme != `file`, plus non-hierarchical schemes `mailto:`, `javascript:`, `data:`, `tel:`, `about:` — checked explicitly rather than naive `url.Parse` so root-level `:line` relative paths like `README.md:10` or `Makefile:5` are not misclassified as URI schemes).
  2. For `file://` URIs: parse via `url.Parse`; accept empty host or `localhost`; decode `u.Path`; extract line locator from `u.Fragment` (`#L10`, `#L10-L20`, `#L10-20`, `#L10C1-L20C5`, case-insensitive `L`) or trailing `:line[:col]` / `:start-end`.
  3. For absolute POSIX paths (`/foo/bar.go`, not `//...`) and relative paths (not starting with `/` or `#`): strip optional `#fragment` and trailing numeric `:line[:col]`/`:start-end` locator, apply `url.PathUnescape` to handle percent-encoded Markdown destinations (such as `my%20file.md`, falling back to raw path if malformed `%`), resolve relative paths via `filepath.Join(sessionCWD, relPath)`, and clean via `filepath.Clean`.
- **`parseRawFileRef(rawTarget, sessionCWD)`** (used for `tool_args` and plain or backticked paths in prompts and answers):
  1. If `rawTarget` starts with `file://` (case-insensitive): delegate to `parseMarkdownFileRef` (URL percent-decoding applies).
  2. Otherwise treat as a raw POSIX OS path (absolute or relative to `sessionCWD`): reject explicit non-`file` URI schemes without misclassifying `:line` locators, strip optional `#L...` / `:line` locator without calling `url.PathUnescape` (preserving literal `%` in filenames like `50%_report.md`), resolve relative paths against `sessionCWD`, and clean via `filepath.Clean`.

#### 2. Agent Answers (`entry.Kind == transcript.Answer`)
- Parse `entry.Text` using `github.com/yuin/goldmark` (promoted to direct dependency in `go.mod`, configured with `extension.GFM`).
- Walk the AST in encounter order. For `*ast.Link`, unescape punctuation and HTML entities in the destination and skip the label. For `*ast.AutoLink`, collect only `file://` URLs. Parse these destinations with `parseMarkdownFileRef`.
- Scan contiguous text siblings together, preserving line breaks so file tokens neither split at Markdown punctuation nor join across lines. Scan the text of each inline code span once. Skip fenced and indented code blocks, image labels and the text and code spans inside raw HTML anchors. Answers and document previews share the same Markdown and HTML image extraction. Resolve answer images against the task or session working directory.

#### 3. Prompts and shared plain-text extraction
- Prompts retain their literal layout. Scan lines outside backtick or tilde fences and skip lines indented by four spaces or a tab.
- In both entry kinds, `extractPlainFileRefs` splits on Unicode whitespace, BOM, angle brackets, quotes and backticks. Prefer explicit `file://` URIs at a non-scheme boundary, never the suffix of `profile://`. Trim surrounding parentheses and sentence punctuation without damaging `foo(1).go` or `[id]/page.tsx`.
- For bare paths, reject tokens over 4096 bytes, NUL, globs, ellipses, URI schemes, fragments without a path, protocol-relative URLs, common domain prefixes and trailing slashes. Separate line locators before testing the basename. Require a recognized filename or a nonempty stem with a supported extension (see `knownFileName` in [reference.go](../../../../internal/utils/fileref/reference.go)), or an absolute path with at least two slashes and a locator. No filesystem probe is needed.
- Parse plain references with `parseRawFileRef` so raw percent sequences survive and explicit URIs still decode. For both prompts and answers, deduplicate by raw target in encounter order, call `grants.IssueGrant(sessionID, cleanPath)`, and emit only nonempty grants with the original target and line range. Never rewrite `entry.Text`.

#### 4. Tool Invocation Arguments (`entry.Kind == transcript.Tool`)
- Inspect each `arg` in `entry.ToolArgs`:
  1. Normalize key: lowercase and strip `_` and `-`.
  2. **Explicit directory/non-path exclusion:** keys `cwd`, `workingdir`, `workingdirectory`, `workspaceroot`, `dir`, `directory`, `command`, `commandline`, `query`, `symbolquery`, `pattern`, `url`, `content`, `newcontent`, `oldcontent`, `replacement`, `target`, `summary`, `description`, `prompt`, `message` are excluded from path-key matching (still permitting an explicit single-line `file://` URI value if present).
  3. **Scalar/array path keys:** `path`, `filepath`, `file`, `targetfile`, `targetpath`, `absolutepath`, `sourcepath`, `srcpath`, `destinationpath`, `destpath`, `dstpath`, `notebookpath`, `documentpath`, `filename`, `inputfile`, `outputfile`, `paths`, `filepaths`, `files`, `targetfiles`.
     - If `arg.Value` is a JSON array of strings (starts with `[`), unmarshal `[]string` and evaluate each element.
     - Otherwise treat `arg.Value` as a single candidate string.
  4. **Structured edit list key (`changes`):** if normalized key is `changes` and `arg.Value` starts with `[`, decode array of objects extracting string `"path"` fields (covers Codex native file edits).
  5. **Fallback for any other key:** if trimmed `arg.Value` is a single-line explicit `file://` URI, extract it.
  6. **Candidate value guard:** reject empty strings, `""` placeholder, strings containing `\n` or `\r`, length > `4096`, glob wildcards (`*`), or non-`file` URI schemes.
  7. Resolve each candidate via `parseRawFileRef`, issue grant via `grants.IssueGrant(sessionID, cleanPath)`, and attach deduplicated `FileLinks` onto that `TranscriptToolArgument`.

#### 5. Live Streaming Parity (`internal/usecase/webmonitor/stream.go`)
- `transcriptStream` caches `sessionCWD` once in `OpenStream` from `GetWebSession`.
- Every `PatchAppend` and `PatchUpdate` emitted in `nextTranscriptOrInitialSummary` maps the complete replacement `TranscriptEntry` through the exact same link-extraction mapper. Deduplication in `grantStore` guarantees repeated patches for the same file reuse the existing token and refresh its TTL.

---

### Grant Lifecycle, File Inspection, and Streaming Delivery (`FRQ.03`, `FRQ.05`-`FRQ.07`)

#### Grant Store Mechanics (`internal/usecase/webfile/grants.go`)
- **Defaults:** `defaultMaxGrants = 10_000`, `defaultGrantTTL = 24 * time.Hour`.
- **Entry:** `{ token, sessionID, path, expiresAt }`.
- **`IssueGrant(sessionID, cleanPath)`:**
  - If `cleanPath == ""` or `reader.IsDenied(cleanPath)` -> return `""`.
  - Under mutex: look up `grantKey{sessionID, cleanPath}` in `byKey`. If found and `now().Before(entry.expiresAt)`, update `expiresAt = now().Add(ttl)`, move element to MRU front, and return existing `token`. If found but already expired, remove it from `list`, `byToken`, and `byKey` and rotate to a freshly generated token (preventing stale standalone tabs from reviving after expiry).
  - Otherwise generate 16 random bytes via `crypto/rand.Read`, encode with `base64.RawURLEncoding`, push to MRU front, insert into `byToken` and `byKey`, and while `list.Len() > maxGrants` evict LRU tail from both maps.
- **`Lookup(token)`:**
  - Under mutex: look up `byToken[token]`. If missing -> not found. If `!now().Before(entry.expiresAt)` -> remove from `list`, `byToken`, and `byKey` (lazy expiration), return not found. Otherwise return `{sessionID, path}`.

#### Preview Classification & Size Policy (`internal/usecase/webfile/classify.go`)
- `maxTextPreviewBytes = 2 * 1024 * 1024` (2 MiB).
- `sniffSampleBytes = 8 * 1024` (8 KiB).
- Classification checks lowercased extension and special basenames (`Dockerfile`, `Makefile`, `go.mod`, `go.sum`, `Taskfile.yml`) using `grant.path` first, falling back to symlink target `HostFile.Path` when `grant.path` has no extension:
  1. Raster images (`.png`, `.jpg`, `.jpeg`, `.gif`, `.webp`, `.avif`) -> `PreviewImage`, explicit raster MIME, `InlineKind = FileInlineRasterImage`.
  2. SVG (`.svg`) -> `PreviewImage`, MIME `image/svg+xml`, `InlineKind = FileInlineSVG`.
  3. PDF (`.pdf`) -> `PreviewPDF`, MIME `application/pdf`, `InlineKind = FileInlinePDF`.
  4. Known binary extensions (`.docx`, `.xlsx`, `.pptx`, `.zip`, `.tar`, `.gz`, `.bz2`, `.xz`, `.7z`, `.rar`, `.wasm`, `.exe`, `.so`, `.dylib`, `.a`, `.o`, `.bin`, `.class`, `.jar`, `.db`, `.sqlite`, `.sqlite3`, `.mp3`, `.mp4`, `.mov`, `.avi`, `.ico`, `.woff`, `.woff2`, `.ttf`, `.otf`) -> `PreviewBinary`, MIME via curated map / `mime.TypeByExtension` / `application/octet-stream`.
  5. Markdown (`.md`, `.markdown`): if `size > maxTextPreviewBytes` -> `PreviewOversized`; else read bounded `io.LimitReader(f, maxTextPreviewBytes+1)`: if len > cap -> `PreviewOversized`; if contains `0x00` or `!utf8.Valid(buf)` -> `PreviewBinary`; else `PreviewMarkdown` with `Text: mo.Some(string(buf))` (including `mo.Some("")` for 0-byte files) and `media_type = "text/markdown; charset=utf-8"`.
  6. Known text/code extensions (`.html`, `.htm`, `.xml`, `.xhtml`, `.css`, `.scss`, `.go`, `.ts`, `.tsx`, `.js`, `.jsx`, `.mjs`, `.cjs`, `.py`, `.rs`, `.c`, `.h`, `.cpp`, `.hpp`, `.java`, `.kt`, `.rb`, `.php`, `.sh`, `.bash`, `.zsh`, `.sql`, `.json`, `.jsonc`, `.yaml`, `.yml`, `.toml`, `.ini`, `.conf`, `.env`, `.diff`, `.patch`, `.txt`, `.log`, `.csv`, `.tsv`, `.tsp`, `.proto`, `.graphql`, `Dockerfile`, `Makefile`, `go.mod`, `go.sum`): same size check and UTF-8/NUL validation -> `PreviewText` with `Text: mo.Some(string(buf))` and optional `language` hint.
  7. Unknown / extensionless files: sniff up to 8 KiB; check no `0x00` and valid UTF-8 (trimming up to 3 trailing incomplete UTF-8 continuation bytes when sample hit the 8 KiB boundary). If valid text: apply the same `maxTextPreviewBytes` cap (`PreviewOversized` or `PreviewText` without language hint). Otherwise `PreviewBinary` with `http.DetectContentType(sample)`.

#### Direct Markdown grants

After a successful Markdown preview, `InspectFile` passes the original text to `fileref.MarkdownTargets`. This collects Markdown images and quoted HTML `img src` values (PNG, JPEG, GIF, WebP, AVIF and SVG) in inline and block HTML. Resolve local targets against `filepath.Dir(file.Path)` from the opened descriptor, not the symlink name or session directory. Issue grants in encounter order with the parent session ID through `IssueGrant`, skipping denied paths. Stop at 500 grants per document and return them as optional `WebFileResponse.file_links`. No child is inspected until requested.

#### Streaming Content Headers Matrix (`internal/controller/web/files.go`)

| Request / File Category | `Content-Type` | `Content-Disposition` | `Content-Security-Policy` |
|---|---|---|---|
| `download=true` (any file) | `application/octet-stream` | `attachment; filename="..."` (RFC 6266) | `default-src 'none'; sandbox` |
| `download=false` + Raster Image | `image/png` / `jpeg` / `gif` / `webp` / `avif` | `inline; filename="..."` | `default-src 'none'; sandbox` |
| `download=false` + SVG | `image/svg+xml` | `inline; filename="..."` | `default-src 'none'; img-src 'none'; style-src 'unsafe-inline'; sandbox` |
| `download=false` + PDF | `application/pdf` | `inline; filename="..."` | `default-src 'none'; script-src 'none'; style-src 'unsafe-inline'; object-src 'self'; frame-ancestors 'none'` |
| `download=false` + Anything else (`.html`, `.js`, `.txt`, `.docx`, binary) | `application/octet-stream` | `attachment; filename="..."` (forced download) | `default-src 'none'; sandbox` |

All `/content` responses also set `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, and `Cache-Control: no-store`, sanitize filename control characters/slashes before `mime.FormatMediaType` (falling back to `"file"` if `FormatMediaType` returns `""`), and stream via `http.ServeContent(w, r, "", time.Time{}, opened.Content)` (zero `modTime` avoids stale 304 caching while providing `Content-Length`, `HEAD`, and `Range` support with 32 KiB streaming buffers).

#### Error Mapping Matrix (`GetWebFile` and `GetWebFileContent`)

| Condition | HTTP Status | Schema & `code` | `path` & `session_id`? |
|---|---|---|---|
| Empty path token or invalid/duplicate query param (`?download=...`) | `400` | `ErrorDetail` | No |
| Any non-empty unknown, malformed, expired, evicted, tampered, or denied token | `404` | `WebFileErrorDetail{code: "grant_invalid"}` | **No** (uniform; no existence leak) |
| Valid grant, file missing/deleted on host | `404` | `WebFileErrorDetail{code: "file_not_found"}` | Yes |
| Valid grant, permission denied on host | `403` | `WebFileErrorDetail{code: "permission_denied"}` | Yes |
| Valid grant, directory / FIFO / socket / device | `422` | `WebFileErrorDetail{code: "non_regular_file"}` | Yes |
| Valid grant, unexpected OS read/stat error | `500` | `WebFileErrorDetail{code: "internal_error"}` | Yes (with original error text) |

---

### Frontend Architecture and UI Flows (`web/`)

The frontend adapts the conceptual hierarchy and compact 2-row header of [mockup.html](mockup.html) to idiomatic React 19, Ant Design 6, React Router 8, and TanStack Query 5 components without copying prototype markup literally.

#### 1. API Client (`web/src/api/client.ts` & `types.ts`)
- Export generated types (`TranscriptFileLink`, `WebFileResponse`, `WebFilePreviewKind`, `WebFileErrorDetail`, `WebFileErrorCode`) from `web/src/api/types.ts`.
- Add `fetchWebFile(token: string, signal?: AbortSignal): Promise<WebFileResponse>` throwing a typed `WebFileApiError` carrying HTTP status, `code`, `message`, optional `path`, and optional `sessionId` (plus distinguishing network failures as daemon unreachable).
- Add URL builders:
  - `buildFileViewerRoute(token: string, lineStart?: number, lineEnd?: number): string` -> `/files/${encodeURIComponent(token)}${hash}`
  - `buildFileContentUrl(token: string, download: boolean): string` -> `/api/v1/web/files/${encodeURIComponent(token)}/content${download ? '?download=true' : ''}`

#### 2. Transcript Link Rendering (`web/src/markdown/render.ts`, `web/src/components/TranscriptEntryBody.tsx`)
- **`renderSafeMarkdown(markdown: string, options?: { fileLinks?: TranscriptFileLink[]; allowAppRoutes?: boolean })`**:
  - Indexes grants by exact `raw_target`. Only the separate Markdown destination lookup also considers URI-decoded/encoded equivalents; malformed percent sequences keep their literal spelling.
  - Creates a fresh `marked` renderer for each entry with grants. The `link` override tracks label depth with `try/finally` for both rewritten and fallback links and the HTML override tracks raw anchor tags so labels cannot acquire nested anchors. Outside links, `text` delegates child tokens to the inline parser and scans plain chunks using [fileTokens.ts](../../../../web/src/utils/fileTokens.ts). An exact granted token becomes a `/files/{token}#L...` anchor with its label escaped by `marked`.
  - For a matching whole inline code span, wrap the escaped `<code>` output from `marked` in the same anchor. Leave unmatched spans and the block code renderer untouched.
  - Sanitize with per-render DOMPurify hooks. Answers and document previews allow only rewritten `/files/{token}#L...` links and `/api/v1/web/files/{token}/content` image sources as root-relative URLs. Style anchors only when they have an `href`.
  - Rewrite granted Markdown images in the renderer. Match raw HTML image sources before DOMPurify removes relative paths and apply their granted content URLs before the final URI check. Never inject image bytes as markup.
  - In answers, wrap confirmed local images in viewer links after sanitization unless already linked. Replace missing or failed images with a plain-text fallback. Keep the link usable if loading fails after the availability check.
- **`renderTextWithFileLinks` (in `web/src/components/fileviewer/linkText.tsx`)**:
  - For **`prompt`** entries, scan outside fenced and indented examples with the same token boundaries as the daemon. Look up whole tokens in `entry.file_links`, wrapping only matched slices in React anchors. A granted prefix never matches a longer ungranted token. Keep wrappers and punctuation outside the link.
  - For **scalar `tool` arguments** where `arg.value.trim() === link.raw_target`: wraps the argument value directly as a clickable link.
  - For **JSON-formatted `tool` arguments** (`changes`, string arrays starting with `[` or `{`): matches exact JSON-encoded string *value* tokens (`JSON.stringify(link.raw_target)` not followed by optional whitespace + `:`, and for `changes` objects scoped specifically to `"path": <value>` so `{"kind": "update", "path": "update"}` never linkifies `"kind"`), handling escaped quotes/backslashes accurately.
  - Plain text remains selectable and copyable; `CopyButton` copies untouched `entry.text`.
- **Click interception (`handleFileLinkClick`)**:
  - Unmodified primary left-click (`ev.button === 0 && !ev.metaKey && !ev.ctrlKey && !ev.shiftKey && !ev.altKey`): calls `ev.preventDefault()` and invokes `onOpenFile({ token, lineStart, lineEnd, sourceRef })` (where `sourceRef` identifies `{ entryIndex, rawTarget, toolArgIndex? }` for automatic one-shot refresh on `grant_invalid`).
  - `Ctrl+click`, `Cmd+click`, `Shift+click`, middle-click, or context-menu open: lets the browser handle `<a href="/files/{token}#L...">` natively in a new tab.
  - On `answer`, attaches delegated click interception on `.sf-markdown` via a `ref` + `useEffect` native DOM `click` listener (satisfying Biome 2.6 strict a11y rules `noStaticElementInteractions`/`useKeyWithClickEvents` with zero suppressions while preserving keyboard `Enter` on nested `<a>` anchors), matching `target.closest('a[href^="/files/"]')`, parsing `{ token, lineStart, lineEnd }` from `href`, and resolving `sourceRef.rawTarget` at click time from `entry.file_links?.find((link) => link.token === token)?.raw_target`.

#### 3. Grant Recovery Across Reconnects and Expiry (`web/src/state/useWebStream.ts`, `sessionCache.ts`, `MonitorShell.tsx`)
- In `web/src/state/useWebStream.ts`: when `eventSource.onopen` fires after a disconnect (`wasDisconnectedRef.current === true`), call `queryClient.invalidateQueries({ queryKey: ['sessionDetail'], refetchType: 'none' })` (marking all cached sessions stale without duplicate simultaneous refetches) followed by an unconditional `queryClient.refetchQueries({ queryKey: sessionDetailQueryKey(currentSession), exact: true })` for the active session (not only when `state?.status === 'error'`). Update `web/src/state/useWebStream.test.tsx:295-310` to assert this reconnect refresh contract.
- In `web/src/state/sessionCache.ts`: update `mergeSessionDetailSnapshot` so that when `incoming.last_event_seq < existing.last_event_seq` (for example, an active SSE `transcript_patches` event arrived while `GET /api/v1/sessions/{id}` was in flight), it retains `existing`'s newer `last_event_seq`, `session`, `subagent_roles`, and newer/mutated entries while still refreshing `file_links` from `incoming` onto matching entries in `existing` (matching by `entry.index` and unchanged entry `text` / `tool_args` values). When `incoming.last_event_seq >= existing.last_event_seq`, it replaces cached entries as before; `TranscriptView` tracks expanded entries by `entry.index`, preserving expanded state and scroll position.
- In `MonitorShell` / `FileViewerDrawer`: configure `fetchWebFile` `useQuery` with `retry` returning `false` on HTTP `400`/`403`/`404`/`422` `WebFileApiError` (overriding the global `retry: 1` in `App.tsx:21`). If `GetWebFile` for an inline-opened transcript link returns `grant_invalid` (for example after >24h TTL expiry or 10,000-entry LRU eviction without an SSE disconnect), trigger a single automatic `sessionDetailQuery.refetch()` (keeping the loading `Spin` visible while recovery is in flight rather than flashing the error card), re-resolve the refreshed token from the updated entry via `sourceRef`, and retry once automatically before displaying the `grant_invalid` error card.

#### 4. Viewer Components (`web/src/components/fileviewer/`)
- **`highlight.ts`**:
  - Registers curated languages with `highlight.js/lib/core` (`go`, `typescript`, `javascript`, `json`, `yaml`, `ini`, `bash`, `shell`, `python`, `rust`, `c`, `cpp`, `java`, `sql`, `xml`, `css`, `scss`, `markdown`, `diff`, `dockerfile`, `makefile`, `protobuf`, `plaintext`); also regenerate `web/package-lock.json` alongside `web/package.json` so `npm ci --ignore-scripts` in `Taskfile.yml` succeeds.
  - Normalizes `\r\n`/`\r` to `\n`, strips a single trailing empty line after a final `\n` (so N-line POSIX files render N rows), checks `hljs.getLanguage(language)` before calling `hljs.highlight`, and enforces a frontend highlighting cap (`MAX_HIGHLIGHT_BYTES = 256 * 1024`, `MAX_HIGHLIGHT_LINES = 10_000`) above which `highlightCodeLines` safely HTML-escapes plain lines without invoking `hljs.highlight`.
  - Splits highlighted HTML via `splitHighlightedLines`, balancing open `<span class="hljs-...">` tags across `\n` boundaries so multi-line comments and raw string literals never break per-line table cells.
- **`CodeViewer.tsx`**:
  - Renders line-numbered monospace table using `highlightCodeLines` (`useMemo`), visually highlighting rows in `[lineStart, lineEnd ?? lineStart]`.
  - Scrolls the target line row into view via optional chaining (`rowEl.scrollIntoView?.({ block: 'center' })`, plus stubbing `Element.prototype.scrollIntoView` in `web/src/test/setup.ts` for jsdom) on mount/change and whenever `scrollNonce` increments (triggered by clicking the compact `L18-24` chip in the header).
- **`FileViewerHeader.tsx`**:
  - Compact 2-row header matching the approved [mockup.html](mockup.html) layout:
    - Row 1: optional Drawer Back button before the monospace filename (`ellipsis`) + clickable `L{start}[-{end}]` jump chip (when `lineStart` present; for Markdown in `Preview` mode, clicking switches to `Raw` and scrolls to the target lines) + compact formatted byte size on the left; Markdown `Segmented` (`Preview | Raw`) + `Copy` (for `text` or Markdown `raw`) + primary `Download` anchor (`href={buildFileContentUrl(token, true)} download`) + icon `Open in new tab` button (`↗`, pointing to `/files/{token}#L...`, or `/api/v1/web/files/{token}/content` for `pdf`) + `Close` (`×`) in inline drawer OR `← {session_id}` `<Link to="/sessions/{session_id}">` (falling back to `<Link to="/">` "Web Monitor" when `session_id` is absent, such as on `grant_invalid`) in standalone tab on the right.
    - Row 2: single truncated monospace host path with full path in `Tooltip` / `title` and click-to-copy path.
    - On narrow viewports, hides the `Download` text label (keeping icon + `aria-label`/`title`) so the header remains 2 compact rows.
- **`FileViewerBody.tsx`**:
  - Handles loading (`Spin`), all preview kinds (`markdown` resetting view mode to `lineStart ? 'raw' : 'preview'` whenever the active file/line target changes, rendered with `allowAppRoutes: false`; `text` via `CodeViewer`; `image` via `<img>` targeting `buildFileContentUrl(token, false)`; `pdf` card with "Open PDF in new tab" targeting `buildFileContentUrl(token, false)` + "Download"; `oversized` warning card with exact size and `preview_limit_bytes` + "Download"; `binary` metadata card with `media_type` + "Download"), and all error states (`grant_invalid` with session-return guidance and a clickable `<Link to="/">` "Open Web Monitor" fallback action in standalone tabs when `session_id` is absent, `file_not_found`, `permission_denied`, `non_regular_file`, daemon unreachable).
- **`FileViewerDrawer.tsx`** & **`FileViewerPage.tsx`**:
  - A delegated listener intercepts only plain primary clicks on file links. `MonitorShell` replaces its stack for a transcript click, pushes nested targets, pops on Back and resets on close or session change. Only a transcript request has a source for grant recovery. Nested failures keep Back available. Standalone navigation pushes the viewer route through React Router for native browser Back.
  - `FileViewerDrawer`: Ant Design 6 `<Drawer placement="right" size={isNarrow ? '100%' : 'min(760px, 65vw)'} destroyOnHidden ...>` mounted inside `MonitorShell`, automatically closed when `sessionId` changes. Keeps transcript DOM, expanded entries, and scroll position untouched.
  - `FileViewerPage`: standalone full-height flex column page (`height: 100%; display: flex; flex-direction: column; overflow: hidden` with internal scrollable body, matching `#root { height: 100%; overflow: hidden }`) mounted at `<Route path="/files/:token" ... />` in `web/src/App.tsx` (before the `*` catch-all route), sharing `FileViewerHeader` and `FileViewerBody`, respecting theme mode, and reading `#L10` / `#L10-L20` from `useLocation().hash`.

#### 5. Offline Theme Styling (`web/src/styles.css`)
- Define `.hljs-*` token colors via CSS variables under light and dark theme selectors (zero external stylesheets, matching existing Ant Design light/dark theme switching in `web/src/App.tsx`).
- Style compact 2-row viewer header, `.sf-file-link`, line-number gutter, `#L` highlighted rows, responsive image canvas, and narrow-viewport horizontal scrolling inside code blocks without page-level overflow.

---

### Verification Plan

- **Schema & codegen tests:**
  - Run `task generate` and extend `api/operator/web_schema_test.go` asserting `WebFilePreviewKind` and `WebFileErrorCode` enum values/varnames and `WebFileResponse.text` (`x-omitempty: false`, `x-omitzero: true`).
- **Go unit tests (`//go:build !integration`):**
  - `internal/usecase/webmonitor/file_links_test.go`: bare and backticked paths in both entry kinds, Unicode whitespace, excluded lookalikes, block code and Markdown labels, percent-encoded spaces in Markdown links and URIs vs literal `%` in prose, spans and raw POSIX `tool_args`, `#L10`/`#L10-L20`/`:10` locators, prompt `file://` punctuation trimming, tool argument key allowlist + Codex `changes` + non-path rejection + `orchestrator_token` untouched.
  - `internal/usecase/webfile/*_test.go`: bounded LRU eviction, deterministic fake-clock TTL expiration and expired `byKey` token rotation (`SCN.05`), `(sessionID, path)` deduplication and TTL refresh, preview classification (`markdown`, `text`, 0-byte text/Markdown files, `image`, `pdf`, `oversized`, `binary`, invalid UTF-8/NUL bytes across full buffer, extensioned symlink to extensionless target), error mapping (`grant_invalid` without `path`/`session_id`, `file_not_found`, `permission_denied`, `non_regular_file` with `path`/`session_id`).
  - `internal/infra/antigravity/auth_paths_test.go` & `internal/infra/driver/{tmux,acp}/*_test.go`: pure lexical string tests covering `~/.gemini/antigravity-cli/<arbitrary>`, `~/.gemini/...`, `--gemini-dir` (space and `=`), `~/` expansion on env/flag roots, `<XDG_{CONFIG,DATA}_HOME>/{antigravity,Antigravity}` scoping (verifying `~/.config/orca/report.md` remains allowed), dynamic `data_dir` roots via `tmux.Service.ProtectedPaths` and `acp.Service.ProtectedPaths`, symlinked `$HOME` and Darwin `/tmp`/`/var` prefixes, `darwin` case-folding, and allowlisted `brain/...`, `antigravity-cli/brain/...`, `config/agents/*.md`, `config/mcp_config.json`, `config/hooks.json` (zero disk access to real Antigravity paths).
  - `internal/controller/web/files_test.go`: `GetWebFile` and `serveWebFileContent` status codes, 0-byte `"text":""` JSON encoding, uniform `404 grant_invalid` across arbitrary/tampered/malformed/expired/denied tokens, strict `?download` boolean validation (`true`/`false`/`1`/`0`/invalid/duplicate), `Content-Disposition` attachment/inline enforcement, per-content-type CSP headers (including forced download on `.html` even with `download=false`, sandboxed SVG, PDF CSP with `style-src 'unsafe-inline'`, `Range`/`HEAD` streaming).
- **Go integration tests (`//go:build integration`):**
  - `internal/infra/hostfile/service_integration_test.go`: real temp files, symlinks, symlink-to-denied synthetic path (via test `PathDenier`, never touching any real Antigravity file), `O_NOFOLLOW` behavior, directories, Unix sockets, FIFOs (verifying immediate `ErrNonRegular` without blocking), unreadable (`chmod 000`) files, deleted files.
  - `internal/app/web_file_viewer_integration_test.go` (following the established real-daemon integration pattern of `internal/app/web_monitor_integration_test.go` rather than adding custom binary/header/SSE/LAN plumbing to `tests/internal/`): exercises the real assembled daemon over HTTP and `/api/v1/web/stream` SSE in both local-only and LAN modes across `SCN.01`-`SCN.08` (grant minting for bare and backticked prompt and answer paths in snapshots and live SSE, outside-`cwd` files, arbitrary/tampered token uniform `404 grant_invalid`, per-type CSP & attachment headers, streaming binary downloads & Range requests, deleted/unreadable/non-regular errors, daemon restart recovery, synthetic path-denier test, and LAN isolation of MCP/hooks unchanged).
- **Frontend unit tests (`cd web && npm test`):**
  - `render.test.ts`: whole prose tokens and inline code links, no nested anchors or links in code blocks, sanitized malicious input, matched file links rewritten to `/files/{token}#L...`, literal `%` paths (`[report](50%_report.md)`) handled without throwing `URIError`, unmatched `/home/...` anchor links stripped in both Markdown previews and denied-path answers while preserving `<img src="/local.png">` under `allowAppRoutes: true` and stripping root-relative `src` under `allowAppRoutes: false`, unmatched `file://`/relative/`javascript:` links stripped by `DOMPurify`, valid SPA `/projects/...` and external `https://` links preserved.
  - `TranscriptEntryBody.test.tsx`: unmodified left-click opens drawer callback with `sourceRef.rawTarget`, `Ctrl/Cmd+click` preserves default navigation, bare, backticked and `file://` prompt links (including prefix-boundary protection and code-block exclusions) and scalar/JSON `tool` path args (`changes` with `{"kind": "update", "path": "update"}` and escaped characters without corrupting JSON keys or sibling fields), `CopyButton` copies original unrewritten Markdown.
  - `useWebStream.test.tsx`: update reconnect assertions (`:295-310`) verifying SSE reconnect after disconnect invalidates `['sessionDetail']` (`refetchType: 'none'`) and refetches active session once even when prior query status was `'success'`, plus `mergeSessionDetailSnapshot` preserving newer SSE `last_event_seq` while refreshing `file_links` from an older snapshot.
  - `highlight.test.ts` & `FileViewer*.test.tsx`: `splitHighlightedLines` multi-line span balancing, CRLF/trailing-newline handling, `256 KiB`/`10_000`-line highlighting bypass cap, `#L` highlighting & jump trigger (including switching Markdown `Preview` -> `Raw`), Markdown `Preview / Raw` toggle (defaulting to `raw` when `lineStart` present), image/PDF/oversized/binary/error states, one-shot `grant_invalid` refresh in Drawer without flashing error, `/files/:token` standalone route (including `← {session_id}` on valid-grant errors and `<Link to="/">` fallback on `grant_invalid`).
- **Browser verification (`Playwright` / real Chromium against running daemon):**
  - Verify real DOM layout at desktop (`1440x900`) and narrow (`390x844`) viewports, compact 2-row header height, scroll preservation on Drawer open/close, automatic file-link recovery after daemon restart without manual page reload (`SCN.05`), native PDF rendering in a separate Chromium tab with zero CSP console errors (`SCN.03`), zero external network requests (`NRQ.04`), and zero JS execution on `.html`/`.md`/`.svg` XSS payloads (`SCN.07`).
- **Regression, coverage & wall-time check:**
  - Run `task fmt`, `task generate`, `task lint`, `task check` (maintaining >= 88% combined Go coverage per `Taskfile.yml` and wall time within +10% of baseline), and `cd web && npm test`.
- **Pre-implementation verification limits (to be verified during implementation):**
  - macOS (`darwin`) kernel `O_NOFOLLOW | O_NONBLOCK`, `EOPNOTSUPP`, and APFS case-folding (design verified on Linux host).
  - Exact Vite bundle delta and TypeScript resolution of `highlight.js/lib/languages/*` imports until `highlight.js` is installed in `web/package.json`.
  - Live browser native PDF viewer compatibility under the inline PDF CSP header (`Playwright` / Chromium check above).

---

## Performance and Resource Considerations

- **Memory footprint:** `grantStore` is hard-capped at `10_000` entries (~2 MB worst-case RAM) and automatically drops expired entries on lookup and LRU entries on overflow.
- **Streaming I/O:** `GET /api/v1/web/files/{token}/content` streams directly from `*os.File` via `http.ServeContent` using 32 KiB chunks with zero full-file buffering, keeping memory flat even on multi-hundred-megabyte downloads over LAN.
- **Preview & highlighting caps:** Inline text/Markdown preview is strictly capped at `2 MiB` via `io.LimitReader(f, maxTextPreviewBytes+1)`, and synchronous frontend `highlight.js` tokenization is capped at `256 KiB` / `10_000` lines (falling back to escaped plain monospace with line numbers up to `2 MiB`) so large logs or minified files never stall desktop or mobile LAN browsers.
- **Transcript mapping overhead:** `goldmark` AST parsing runs only on `answer` entries during `GetSessionDetail` and live `transcript_patches` (typically a few kilobytes per answer, sub-millisecond per entry). Existing `prompt` and `tool` scanning is linear in string length with zero filesystem I/O at projection time.
- **Frontend bundle:** Importing `highlight.js/lib/core` plus ~25 explicit languages adds ~40-60 KB gzipped to the embedded `internal/controller/web/dist/` bundle, avoiding the ~300+ KB full `highlight.js` bundle.

## Rollout and Data Migration

- **Data migration:** None. Grants live exclusively in daemon memory; no SQLite schema changes or data backfills are required.
- **API & UI rollout:** All TypeSpec changes (`file_links?` on `TranscriptEntry`, `TranscriptToolArgument` and `WebFileResponse`, plus `/api/v1/web/files/*`) are strictly additive. Because the frontend SPA is compiled and embedded into the `subfleet` binary via `//go:embed dist` (`task build-web`), frontend and backend always ship in lockstep.
- **Rollback:** Reverting the binary cleanly restores prior Web Monitor behavior with zero durable state left behind.

## Security Considerations

- **No arbitrary filesystem access:** File endpoints accept only 128-bit cryptographically random tokens issued from transcript references or direct references in authorized Markdown previews. Every non-empty unknown, malformed, expired, evicted, tampered, or denied token returns uniform `404 grant_invalid` with no `path` or `session_id` and zero filesystem probes (preventing path traversal and existence oracle leaks in both local and LAN modes).
- **Antigravity authentication token isolation (`NRQ.02`):** `internal/infra/antigravity.NewAuthPathDenier` enforces a fail-closed deny-by-default subtree policy across all default, XDG/env, symlinked-`$HOME`, and live-reloaded custom Antigravity `data_dir` roots, wired exclusively in `internal/app/service.go` into `hostfile.New(...)`. `hostfile` evaluates the denier both before `filepath.EvalSymlinks` and on the canonical symlink target before `os.Lstat`/`os.OpenFile`, never reading or opening protected files.
  - *Accepted limitations:* (1) A hard link located outside protected Antigravity directories shares an inode with a protected file without matching protected path prefixes; preventing this via inode matching would require calling `os.Stat` on Antigravity's auth token file itself, which is strictly prohibited. (2) If a custom Antigravity `data_dir` resides under an alternate symlinked mount point outside `$HOME`, `/tmp`, and `/var`, purely lexical root normalization does not traverse disk paths on protected roots; similarly, retired `data_dir` paths removed by a later live reload are no longer covered by the active config snapshot (persisting retired config paths across reloads is disproportionate).
- **Non-regular file, FIFO hang, and TOCTOU defense:** `os.Lstat` verifies `Mode().IsRegular()` before open, `os.OpenFile` uses `os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK` to close final-component symlink/FIFO swap races, and `f.Stat()` re-verifies `Mode().IsRegular()` on the open file descriptor (per-component `openat2`/`RESOLVE_BENEATH` traversal for intermediate-directory races is disproportionate for a single-user local developer tool).
- **Active-content & XSS defense (`NRQ.01`):**
  - `DOMPurify` URI sanitization is tightened rather than weakened (unmatched `/...` links in Markdown previews and denied-path answers are stripped).
  - Markdown previews pass only the document's own grants to `renderSafeMarkdown` with `allowAppRoutes: false`.
  - `.html`/`.xhtml`/`.js` files are always shown as syntax-highlighted source text in `GetWebFile` and forced to `Content-Disposition: attachment` + `application/octet-stream` + `CSP: default-src 'none'; sandbox` on `/content`.
  - `.svg` files render inside `<img>` in the viewer and carry `CSP: default-src 'none'; img-src 'none'; style-src 'unsafe-inline'; sandbox` on `/content`, preventing script execution even if opened directly.
  - `.pdf` files open inline only in a separate tab with `default-src 'none'; script-src 'none'; style-src 'unsafe-inline'; object-src 'self'; frame-ancestors 'none'`, keeping the main SPA's strict `object-src 'none'` CSP intact.
  - Downloads enforce `Content-Disposition: attachment`, `X-Content-Type-Options: nosniff`, and sanitized filenames.
- **LAN isolation preserved (`NRQ.06`):** Dedicated LAN listener continues wrapping `webCtrl` in `http.NewCrossOriginProtection()` and blocking `/mcp` and `/api/v1/hooks/*`.
- **Accepted minor operational trade-offs:**
  - Metadata inspection (`GetWebFile`) and byte streaming (`GetWebFileContent`) are separate requests; if an active agent modifies or deletes a file between them, `/content` reflects current disk state (snapshotting arbitrary host files in memory would violate `NRQ.03`).
  - Refreshing a raw separate PDF tab (`/api/v1/web/files/{token}/content`) directly after grant expiry returns the JSON `404 grant_invalid` response rather than the SPA expired-link card; wrapping PDFs in an SPA iframe would weaken the main page's framing/object CSP (`NRQ.01`).

## Overengineering and Overspecification Considerations

- **Justified structure:**
  - Separating `internal/usecase/webfile` and `internal/infra/hostfile` from `internal/usecase/webmonitor` follows Clean Architecture responsibility boundaries (preventing `webmonitor` from mixing session streaming with OS file I/O and grant lifecycle) and keeps `internal/usecase/transcript` completely decoupled for `sfw`.
  - Using `github.com/yuin/goldmark` (already in `go.mod`) instead of regex for Markdown link extraction prevents `OCCURS`-level false positives on links inside fenced code blocks and inline code.
  - Using stdlib `container/list` + two maps + injected clock in `grantStore` (~70 lines) instead of `expirable.LRU` avoids lock-ordering deadlock risk with `onEvict` + reverse-dedup map and avoids flaky sleep-based TTL tests.
  - Using `os.Lstat` + `os.OpenFile(..., O_NOFOLLOW|O_NONBLOCK, 0)` + `f.Stat()` and a fail-closed subtree denier for Antigravity roots protects against `CRITICAL`-impact security/FIFO-hang failures at minimal (~25 lines) complexity cost.
  - Adding SSE reconnect invalidation and one-shot `grant_invalid` Drawer refresh prevents `OCCURS`-level dead links after daemon restarts or long-lived tabs without changing steady-state SSE caching.
- **Deliberately avoided complexity:**
  - No SQLite persistence for grants (in-memory LRU+TTL refreshed on session open and SSE reconnect satisfies `FRQ.03` with zero migrations).
  - No user-facing configuration flags for grant TTL, capacity, or preview/highlighting byte caps (sensible defaults of `24h`, `10_000`, `2 MiB`, `256 KiB` meet requirements without adding config surface).
  - No recursive traversal or pre-granting links from unopened documents, no syntax highlighting added to transcript `answer` fenced code blocks, and no sandboxed inline HTML rendering.
- **Implementation details deliberately left to the implementer:**
  - Exact helper file names and internal private helper decomposition within `internal/usecase/webfile`, `internal/usecase/webmonitor`, `internal/infra/hostfile`, and `web/src/components/fileviewer/`.
  - Exact Ant Design component props, spacing tokens, icon choices, and exact `.hljs-*` color palette values (provided they maintain readable light/dark contrast and compact 2-row header density per [mockup.html](mockup.html)).
  - Exact list of ~25 curated `highlight.js` languages and extension-to-language table entries beyond the core developer/config languages noted above.

## Related Out-of-Scope Maintenance Items

The following pre-existing discrepancies outside the core file-viewer feature were observed during verification and are recorded here so they can be addressed cleanly as separate maintenance follow-ups:

1. **`AGENTS.md` Coding Rule 4 (`omitempty` vs `omitzero` under `encoding/json/v2`)**
   - **Location:** `AGENTS.md` (Coding Rule 4) vs `api/operator/main.tsp:146-148, 717-719` and `api/operator/webapi/server.gen.go:553`.
   - **Observation:** `AGENTS.md` Coding Rule 4 states to use `*T` with `omitempty` when `Some` zero values must remain distinguishable from `None`. Under `encoding/json/v2` (Tech Stack #8), `omitempty` omits non-nil pointers to empty strings/slices/zero values; the repository's actual OpenAPI contract and generated code therefore use `@extension("x-omitempty", false)` + `@extension("x-omitzero", true)` (`json:"...,omitzero"`).
   - **Suggested follow-up:** Update `AGENTS.md` Coding Rule 4 to specify `omitzero` (and `x-omitempty: false` + `x-omitzero: true` in TypeSpec) for `encoding/json/v2`.

2. **Duplicate loopback `Host`/`Origin` admission logic in `internal/app/web_admission.go`**
   - **Location:** `internal/app/web_admission.go:35-82` vs `internal/controller/http/service.go:95-162`.
   - **Observation:** Dedicated local-mode loopback `Host`/`Origin` HTTP header validation currently lives inside the composition layer (`internal/app`) and duplicates the loopback admission checks already implemented in `internal/controller/http`.
   - **Suggested follow-up:** Consolidate loopback `Host`/`Origin` admission middleware into a single transport-layer helper (or inside `internal/controller/web` / `internal/infra/loopbackhttp`) in a dedicated cleanup change so `internal/app` stays strictly limited to wiring.

3. **Unconditional JSON body write on `HEAD` errors in `internal/controller/web/service.go`**
   - **Location:** `internal/controller/web/service.go:131-138` (`writeWebError`).
   - **Observation:** `writeWebError` writes a JSON error body without checking `r.Method == http.MethodHead`, which can trigger `http.ErrBodyNotAllowed` and spurious error logs on failed `HEAD` requests (new `files.go` skips body writes on `HEAD`).
   - **Suggested follow-up:** Guard body writing in `writeWebError` with `if r.Method == http.MethodHead` (passing `*http.Request` or `method string`) in a small maintenance cleanup.

## Open Questions

No open questions.

## References

- [problem.md](problem.md) - Approved problem statement (`PRM.01`, `PRB.01`-`PRB.03`)
- [terms.md](terms.md) - Feature-specific glossary
- [prd.md](prd.md) - Approved requirements (`FRQ.01`-`FRQ.07`, `NRQ.01`-`NRQ.06`) and critical scenarios (`SCN.01`-`SCN.08`)
- [mockup.html](mockup.html) - Approved conceptual UI mockup (compact 2-row header, inline overlay, separate tab, narrow LAN viewport)
- [docs/specs/features/web-monitor/solution.md](../web-monitor/solution.md) - Existing Web Monitor architecture and TypeSpec/SSE foundation
- [docs/arch.md](../../../arch.md) - Overall Subfleet layered architecture and package boundaries
