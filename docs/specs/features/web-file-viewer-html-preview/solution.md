# Technical Solution: Sandboxed HTML Preview in the File Viewer

## Problem Statement

See [problem.md](problem.md), [terms.md](terms.md), [prd.md](prd.md), and [mockup.html](mockup.html).

Subfleet's File Viewer (`RM10`) currently classifies `.html` and `.htm` files as plain syntax-highlighted text and refuses to serve them inline from `/api/v1/web/files/{token}/content` to protect the Web UI origin (`RM10` `NRQ.01`). Local and remote operators reviewing interactive UI mockups, diagrams, and visual HTML reports need live rendered HTML preview in both the File Viewer drawer and separate browser tabs (`Preview | Raw` parity with Markdown, plus a direct full-viewport rendered tab), without weakening the Subfleet SPA Content-Security-Policy, breaking attachment download guarantees, or adding unnecessary caching/routing complexity for a single-owner local developer tool.

## Proposed Solution

Classify valid UTF-8 `.html` and `.htm` files (within the existing 2 MiB preview cap) as `PreviewHTML` in `usecase/webfile`, serve them directly from a dedicated same-origin endpoint (`GET /api/v1/web/files/{token}/preview`) with `Content-Security-Policy: sandbox allow-scripts; frame-ancestors 'self'`, and embed that endpoint inside `<iframe sandbox="allow-scripts" referrerPolicy="no-referrer">` in the File Viewer while keeping `/api/v1/web/files/{token}/content` strictly attachment-only for HTML.

### Why a Dedicated HTTP Endpoint (and Not `<iframe srcdoc>` or Snapshot Caches)

1. **Parent CSP inheritance rules out `<iframe srcdoc>` and `blob:`:**
   The Subfleet SPA shell serves a strict global `Content-Security-Policy` in [internal/controller/web/service.go](../../../../internal/controller/web/service.go):
   ```text
   default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline';
   img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self';
   object-src 'none'; base-uri 'self'; frame-ancestors 'none'
   ```
   Under W3C CSP3, `srcdoc` and `blob:` iframes inherit the parent's CSP (and `<meta>` CSP can only tighten, never relax it), which would block inline `<script>` tags (present in 11 of 12 repository `mockup.html` files), inline event handlers, and external CDN libraries. Serving HTML from a same-origin HTTP route lets the parent SPA CSP stay completely unchanged (`frame-src` falls back to `default-src 'self'`) while giving the rendered HTML its own sandboxed CSP context.
2. **Pure opaque-origin sandbox CSP (`sandbox allow-scripts; frame-ancestors 'self'`):**
   Per approved scope, Subfleet isolates the rendered HTML strictly from Subfleet itself without blocking external CDN scripts, styles, fonts, or images referenced by the HTML artifact. `sandbox allow-scripts` (strictly without `allow-same-origin`, `allow-top-navigation`, `allow-popups`, `allow-forms`, or `allow-modals`) forces a unique opaque `null` origin both inside `<iframe>` and on direct top-level tab navigation, blocking parent DOM, cookies, storage, opener access, popups, forms, and modals, while `frame-ancestors 'self'` permits embedding strictly inside the Subfleet Web UI.
3. **Direct file serving without snapshot caches or extra SPA routes:**
   `GET /api/v1/web/files/{token}/preview` validates the grant, `.html`/`.htm` classification, 2 MiB cap, and UTF-8 bytes directly through the existing `webfile` + `hostfile` stack—no in-memory snapshot LRU cache, no `preview_token`, and no duplicate chromeless SPA route. Launching `Open rendered page in new tab` from the standalone File Viewer tab navigates directly to `/api/v1/web/files/{token}/preview`, mirroring how PDF opens `/api/v1/web/files/{token}/content` directly.

### Architecture and Data Flow

```mermaid
flowchart LR
  UI["File Viewer (Drawer / /files/:token)"]
  Inspect["GET /api/v1/web/files/{token}"]
  Frame["iframe sandbox='allow-scripts'\nsrc='/api/v1/web/files/{token}/preview'"]
  Direct["Direct Tab\nGET /api/v1/web/files/{token}/preview"]
  Ctrl["controller/web (Service)"]
  UC["usecase/webfile (Service)"]
  Host["infra/hostfile (Service)"]

  UI --> Inspect
  UI -- "Preview mode" --> Frame
  UI -- "Open rendered page (standalone)" --> Direct
  Inspect --> Ctrl
  Frame --> Ctrl
  Direct --> Ctrl
  Ctrl --> UC
  UC --> Host
```

Package dependency direction stays unchanged (`internal/app` -> `internal/usecase/webfile` -> `internal/controller/web`; `internal/usecase/webfile` owns `HostFileReader` implemented by `internal/infra/hostfile`). No new packages or import edges are introduced.

### 1. API Contract (`api/operator/main.tsp`)

All REST contract changes are defined in [api/operator/main.tsp](../../../../api/operator/main.tsp) and regenerated via `task generate` into OpenAPI (`api/operator/openapi.yaml`), Go (`api/operator/types.gen.go`, `api/operator/client.gen.go`, `api/operator/webapi/server.gen.go`), and TypeScript (`web/src/api/schema.gen.ts`):

1. **`WebFilePreviewKind`:** Add `html` (`x-enum-varnames`: `WebFilePreviewHTML`).
   - For `preview_kind == "html"`: `media_type` is `"text/html; charset=utf-8"`, `language` is `"xml"` (for offline syntax highlighting in `Raw` mode), `text` carries the validated UTF-8 source (preserving `""` for 0-byte files), `size` reflects the validated UTF-8 byte length, and `file_links` stays omitted (one-hop nested link extraction stays limited to `markdown`).
   - Update `WebFileResponse.language` and `WebFileResponse.text` doc comments to mention `html`.
2. **`WebFileErrorCode`:** Unchanged (`grant_invalid`, `file_not_found`, `permission_denied`, `non_regular_file`, `internal_error`).
3. **New endpoint `GetWebFilePreview`:**
   - Route: `GET /api/v1/web/files/{token}/preview` (`@operationId("GetWebFilePreview")`, `@tag("web")`, `@tag("streaming")`).
   - Precedent note: `api/operator/webapi/server.codegen.yaml` excludes `@tag("streaming")` endpoints from generated strict JSON server stubs so non-JSON responses (`GetWebFileContent`, `GetWebStream`, and now `GetWebFilePreview`) remain declared in TypeSpec (generating OpenAPI, Go client, and TS schema) while mounted directly on `s.apiMux` in `internal/controller/web/service.go`.
   - Responses:
     - `200 OK` (`@header contentType: "text/html; charset=utf-8"`, `@body content: bytes`) — full validated HTML document (no range/partial-content semantics).
     - `400 Bad Request` (`ErrorDetail`) — missing token (`/api/v1/web/files//preview`).
     - `403 Forbidden` (`WebFileErrorDetail`: `permission_denied`).
     - `404 Not Found` (`WebFileErrorDetail`: `grant_invalid` or `file_not_found`).
     - `413 Content Too Large` (`ErrorDetail`) — HTML file exceeds the 2 MiB preview limit.
     - `415 Unsupported Media Type` (`ErrorDetail`) — granted file is not classified as HTML or fails UTF-8 / NUL-byte validation.
     - `422 Unprocessable Entity` (`WebFileErrorDetail`: `non_regular_file`).
     - `500 Internal Server Error` (`WebFileErrorDetail`: `internal_error`).

### 2. Backend Changes (`internal/controller/web` and `internal/usecase/webfile`)

#### Consumer Contracts and HTTP Handler (`internal/controller/web`)
- **`types.go`:**
  - Add `PreviewHTML FilePreviewKind = "html"`.
  - Add exported `HTMLPreviewMediaType = "text/html; charset=utf-8"` as the single media-type constant shared by HTML inspection and preview responses.
  - Keep `FileInlineKind` strictly `FileInlineNone`, `FileInlineRasterImage`, `FileInlineSVG`, `FileInlinePDF` so `/api/v1/web/files/{token}/content` can never serve HTML inline even when `download=false`.
  - Add consumer response aggregate `HTMLPreview` (`Name string`, `Content []byte`).
- **`interfaces.go`:**
  - Add sentinel errors `ErrFilePreviewTooLarge` and `ErrFilePreviewUnsupported`.
  - Extend `FileUsecase` with `OpenHTMLPreview(ctx context.Context, token string) (HTMLPreview, error)` and regenerate `internal/controller/web/interfaces_mock_test.go` via `go generate`.
- **`service.go`:**
  - Register `apiMux.HandleFunc(filePreviewPattern, s.serveWebFilePreview)` (`"GET /api/v1/web/files/{token}/preview"`).
  - Extend the empty-token guard on `/api/v1/web/files/` to include `tail == filePreviewSuffix` (`"/preview"`). Existing literal dot-segment interception (`"."`, `".."`) already rejects `/api/v1/web/files/./preview` and `/api/v1/web/files/../preview` with uniform `404 grant_invalid`, and `fileWriter` enforces `Cache-Control: no-store` and suppresses response bodies on `HEAD`.
- **`files.go`:**
  - Add named constants `filePreviewSuffix = "/preview"`, `filePreviewPattern`, and `htmlPreviewCSP = "sandbox allow-scripts; frame-ancestors 'self'"`, reusing `HTMLPreviewMediaType` from `types.go`.
  - Implement `serveWebFilePreview(w http.ResponseWriter, r *http.Request)`:
    - Calls `s.files.OpenHTMLPreview(r.Context(), r.PathValue(tokenParam))`.
    - Maps `ErrFilePreviewTooLarge` -> `413` (`writeWebError`), `ErrFilePreviewUnsupported` -> `415` (`writeWebError`), and all other errors -> `writeFileError` (preserving `grant_invalid`, `file_not_found`, `permission_denied`, `non_regular_file`, `internal_error`, and keeping default `frame-ancestors 'none'`).
    - On success sets:
      - `Content-Type: text/html; charset=utf-8`
      - `Content-Length: strconv.Itoa(len(preview.Content))`
      - `Content-Disposition: contentDisposition(inline, preview.Name)`
      - `Content-Security-Policy: sandbox allow-scripts; frame-ancestors 'self'`
      - Global headers already set by `ServeHTTP`: `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, `Cache-Control: no-store`
    - Writes `http.StatusOK` and `preview.Content` directly (avoiding `http.ServeContent`'s unneeded range/206/416 semantics; `fileWriter` cleanly suppresses bytes on `HEAD`).

#### Usecase Classification and Bounded Validation (`internal/usecase/webfile`)
- **`classify.go`:**
  - In `classify(path, resolved)`: add `case ".html", ".htm":` setting `info.kind = web.PreviewHTML`, `info.media = web.HTMLPreviewMediaType`, `info.language = xmlLanguage`, while leaving `info.inline = web.FileInlineNone` (preserving symlink-target fallback when extensionless, and keeping `.xml`/`.xhtml` in `extensionLanguage` as `web.PreviewText`).
  - Share bounded UTF-8 text reading between `InspectFile` and `OpenHTMLPreview` via a private helper (`readBoundedText(file HostFile)`) reading at most `maxTextPreviewBytes + 1` bytes (2 MiB + 1), classifying `file.Size > maxTextPreviewBytes` or `len(data) > maxTextPreviewBytes` as oversized, and bytes with NUL (`0x00`) or `!utf8.Valid(data)` as binary.
  - In `preview(file, view)`: include `web.PreviewHTML` alongside `web.PreviewText` and `web.PreviewMarkdown`, downgrading oversized HTML to `web.PreviewOversized` (`PreviewLimitBytes = 2 MiB`) and binary/non-UTF-8 HTML to `web.PreviewBinary`.
- **`service.go`:**
  - In `InspectFile(ctx, token)`: for valid `web.PreviewHTML`, set `view.Size = int64(len(html))` from the validated UTF-8 bytes so metadata size matches the displayed `Raw` source. Because `documentLinks` runs strictly for `web.PreviewMarkdown`, HTML files never trigger nested host file grants.
  - Implement `OpenHTMLPreview(ctx, token)`:
    1. Call `key, file, err := s.open(ctx, token)` (enforcing grant validity, fail-closed Antigravity `PathDenier`, symlink traversal, `O_NOFOLLOW`, and regular-file verification).
    2. Classify via `classify(key.path, file.Path)`. If `format.kind != web.PreviewHTML`, close `file.Content` (joining any close error) and return `web.ErrFilePreviewUnsupported`.
    3. Read and validate bounded UTF-8 bytes via `readBoundedText(file)` before closing `file.Content` (joining read and close errors):
       - I/O error -> `key.hostError(err)`
       - Oversized -> `web.ErrFilePreviewTooLarge`
       - Binary / invalid UTF-8 -> `web.ErrFilePreviewUnsupported`
    4. Return `web.HTMLPreview{Name: filepath.Base(key.path), Content: data}, nil`.

### 3. Frontend Changes (`web/src/`)

All HTML preview rendering logic, preview URL construction, and preview-specific CSS live inside deferred `web/src/components/fileviewer/` modules that are not imported by eager transcript or workbench bundles (leaving `web/src/styles.css`, `web/src/components/fileviewer/linkText.tsx`, and `web/src/App.tsx` untouched, while simply exporting the already-present `fileUrl(token)` base-path helper from `web/src/api/client.ts`).

- **`web/src/api/client.ts`:**
  - Export the existing `fileUrl(token: string)` helper so inspection, content, and preview share one canonical file URL prefix and token encoding without duplicating the path literal.
- **`web/src/components/fileviewer/HtmlPreview.css`** (imported only by `HtmlPreview.tsx`):
  - `.sf-viewer-body-frame { overflow: hidden; display: flex; flex-direction: column; }`
  - `.sf-html-preview` keeps full layout size with `color-scheme: light; opacity: 0;` until loaded so dark themes do not flash a blank white canvas while `/preview` fetches and parses; `.sf-html-preview[data-ready="true"]` applies `background: #ffffff; opacity: 1;` so unstyled HTML remains legible once painted.
- **`web/src/components/fileviewer/HtmlPreview.tsx`** (deferred module imported only by `FileViewerHeader.tsx` and `FileViewerBody.tsx`):
  - Exports `buildFilePreviewUrl(token: string): string` returning `` `${fileUrl(token)}/preview` ``.
  - Exports `HtmlPreviewFrame` rendering `<iframe key={token} className="sf-html-preview" data-ready={...} title={name} src={buildFilePreviewUrl(token)} sandbox="allow-scripts" referrerPolicy="no-referrer" />`, flipping `data-ready` to `"true"` on `onLoad` or a 400 ms fallback timer (resetting automatically if `token` changes).
- **`web/src/components/fileviewer/FileViewerHeader.css`** (deferred stylesheet imported only by `FileViewerHeader.tsx`):
  - Keeps `.sf-viewer-size` single-line (`white-space: nowrap; flex-shrink: 0;`) and hides it below `480px` container width (`@container (max-width: 480px)`), while styling `.sf-line-chip` as a distinct `22px` interactive chip across rest, hover, focus-visible, and narrow (`<= 640px`) states without modifying eager `web/src/styles.css`.
- **`web/src/components/fileviewer/FileViewerHeader.tsx`:**
  - Rename `MarkdownMode` to `PreviewMode` (`'preview' | 'raw'`).
  - Accept `standalone: boolean` (derived from `!onClose` in `FileViewer.tsx`).
  - Show `Segmented` (`Preview | Raw`) when `preview_kind === 'markdown' || preview_kind === 'html'`.
  - Treat `text`, `markdown`, and `html` as `copyable` (enabling `Copy`, `L...` line-jump chip, and disabling `Copy` when `!file.text` for 0-byte files).
  - For the `Open in new tab` `IconButton` (`target="_blank" rel="noopener noreferrer"`):
    - `pdf`: `icon = <ExportOutlined />`, `href = buildFileContentUrl(file.token, false)`, `label = 'Open in new tab'` (unchanged).
    - `html` in standalone tab (`standalone === true`): `icon = <ExpandOutlined />`, `href = buildFilePreviewUrl(file.token)`, `label = 'Open rendered page in new tab'` (direct sandboxed rendered tab, matching PDF's direct-tab pattern while differentiating the full-page icon from the Drawer tab-launch icon).
    - All other cases (including `html` in the Drawer): `icon = <ExportOutlined />`, `href = buildFileViewerRoute(file.token, lineStart, lineEnd)`, `label = 'Open in new tab'` (opens the dedicated full-width `/files/:token` File Viewer tab).
- **`web/src/components/fileviewer/FileViewer.tsx`:**
  - Reset `triedRecovery.current = false` when a `fetchWebFile` inspection succeeds or is cancelled (`signal.aborted`), while keeping it `true` on non-aborted replacement failures so recovery never loops.
  - Keep initial mode `lineStart ? 'raw' : 'preview'`.
  - Keep one shared inspection owner across `Raw -> Preview` refresh and `recoverDownload()`: both call `refetch({ cancelRefetch: false })` so concurrent requests join an active inspection rather than cancelling each other.
  - On `Raw -> Preview` switch for `preview_kind === 'html'`:
    - Set `mode = 'preview'`, mark `refreshingPreview = true`, and await `refetch({ cancelRefetch: false })` (keeping the iframe unmounted while pending; showing `<Spin />` only if pending past ~150 ms).
    - Because `Raw` and `refreshingPreview` both unmount `<HtmlPreviewFrame>`, re-entering `Preview` after `refetch` settles naturally mounts a fresh iframe loading the latest `file.token` (`Cache-Control: no-store`) with no extra reload counter; if the file was deleted, grew > 2 MiB, became binary, or its Drawer grant expired, `refetch` automatically runs Drawer `recoverGrant` or switches to the standard structured error/oversized/binary card.
  - On `Preview -> Raw` (both via `Segmented` toggle and `jump()` on the `L...` line chip): immediately switch to `'raw'` and clear `refreshingPreview` with zero network requests; cancel the in-flight query via `queryClient.cancelQueries({ queryKey: ['webFile', token], exact: true })` ONLY when `!pendingDownload.current` so returning to `Raw` never aborts or reverts an active download recovery.
  - Apply `.sf-viewer-body-frame` to `.sf-viewer-body` only when `!error && !refreshingPreview && data?.preview_kind === 'html' && mode === 'preview'` so error, loading, and oversized cards remain scrollable while rendered HTML uses single-layer iframe scrolling.
- **`web/src/components/fileviewer/FileViewerBody.tsx`:**
  - In `Preview` mode for `kind === 'html'`: render delayed `<Spin />` while `refreshingPreview`, otherwise render `<HtmlPreviewFrame token={file.token} name={file.name} />`.
  - In `Raw` mode (`kind === 'html' && mode === 'raw'`), render existing `<CodeViewer text={file.text ?? ''} language={file.language} ... />`.

## Performance and Resource Considerations

- **Bounded daemon memory:** Both `InspectFile` and `OpenHTMLPreview` read at most `maxTextPreviewBytes + 1` bytes (2 MiB + 1) and hold zero long-lived in-memory caches.
- **Cold-load startup bundle:** All HTML preview components, URL builders (`HtmlPreview.tsx`), `HtmlPreview.css`, and `FileViewerHeader.css` stay inside the lazy-loaded `FileViewer` chunk with zero additions to eager startup styles or routing (`styles.css`, `linkText.tsx`, `App.tsx`); `client.ts` merely exports its existing `fileUrl` function. Exact compressed startup bundle sizes (both JS and CSS) will be verified against `web/vite.config.ts` budgets (`140 KiB` entry / `550 KiB` total Brotli).

## Rollout and Data Migration

No persistent data migrations, configuration changes, or staged rollout steps are required. Regenerating API contracts (`task generate`), building the embedded Web UI (`task build-web`), rebuilding the daemon binary (`task build`), and restarting the daemon activates HTML preview immediately.

## Security Considerations

- **Opaque-origin isolation from Subfleet:** Both `<iframe sandbox="allow-scripts">` and the HTTP response `Content-Security-Policy: sandbox allow-scripts; frame-ancestors 'self'` enforce a unique opaque `null` origin without `allow-same-origin` across embedded frames and direct rendered tabs, blocking parent DOM access, `localStorage`, `sessionStorage`, `document.cookie`, `indexedDB`, `window.opener`, popups, top-level navigation, form submission, and modal dialogs.
- **Unchanged parent SPA CSP:** The Subfleet Web UI retains its strict CSP (`default-src 'self'`, `script-src 'self'`, `frame-ancestors 'none'`). Because `frame-src` inherits `default-src 'self'`, embedded preview iframes cannot navigate to external origins; `frame-ancestors 'self'` on `/preview` prevents third-party sites from framing preview responses.
- **Mutating API, path, and referrer protection:** Mutating requests from an opaque origin send `Origin: null`, rejected with `403` by both local `admitLocal` and LAN `http.NewCrossOriginProtection()`. `OpenHTMLPreview` reuses `grantStore` and `hostfile.Service` (Antigravity `PathDenier`, component-wise symlink traversal, `O_NOFOLLOW`, `IsRegular`). `Referrer-Policy: no-referrer` and `referrerPolicy="no-referrer"` prevent automatic `Referer` leakage to external hosts.
- **Attachment download boundary:** `/api/v1/web/files/{token}/content` keeps `FileInlineNone` for `.html`/`.htm`, always serving `application/octet-stream`, `Content-Disposition: attachment`, `X-Content-Type-Options: nosniff`, and `Content-Security-Policy: default-src 'none'; sandbox`.
- **Intentional single-owner scope boundaries:**
  - Rendered HTML artifacts are intentionally allowed to load arbitrary external CDN libraries, stylesheets, fonts, and media (no domain allowlist or `connect-src 'none'` restriction).
  - Direct top-level navigation to `/api/v1/web/files/{token}/preview` enforces opaque-origin sandboxing (`sandbox allow-scripts`), while standard browser rules still allow top-level `window.location` self-navigation (leaving the preview tab) and direct HTTP errors return their normal JSON status response.
  - If a host file is deleted or modified in the brief window between `InspectFile` and the iframe's GET, normal HTTP error behavior applies and reloading or toggling `Raw -> Preview` re-runs inspection/recovery.

### Architectural Assessment Resolution Log

Independent architectural review confirmed clean layer boundaries, TypeSpec generation, and opaque-origin isolation with no blockers; all three findings were resolved:
- **Resolved (shared inspection cancellation vs download recovery):** Both `Raw -> Preview` refresh and `recoverDownload` join an in-flight inspection via `refetch({ cancelRefetch: false })`, and returning to `Raw` or clicking a line chip cancels the query only when `!pendingDownload.current`.
- **Resolved (redundant frame nonce):** Removed `previewNonce` since unmounting the iframe in `Raw`/refreshing states already triggers a fresh `no-store` load upon remount.
- **Resolved (single URL prefix owner):** Exported existing `fileUrl(token)` from `web/src/api/client.ts` and composed `/preview` inside deferred `HtmlPreview.tsx`.

## Overengineering and Overspecification Considerations

- **Smallest proportional change:** No snapshot cache, no `preview_token`, no `HEAD` probe state machine, no extra SPA route, no custom CDN configuration, and no new packages. The entire feature adds one bounded preview handler on the existing `FileUsecase`/`web.Service` boundary and one small deferred `HtmlPreview.tsx` + `HtmlPreview.css` pair inside `fileviewer/`.
- **Explicitly left to the implementer:** Exact internal helper names (`readBoundedText`, delayed-spinner hook/threshold ~150 ms) and test fixture layout, provided all API contracts, security headers, and viewer interactions above hold.

## Open Questions

No open questions.

## References

- [problem.md](problem.md) - Problem statement and scope boundaries.
- [terms.md](terms.md) - Feature terminology.
- [prd.md](prd.md) - Approved requirements (`FRQ.01`-`FRQ.06`, `NRQ.01`-`NRQ.04`) and critical scenarios (`SCN.01`-`SCN.06`).
- [mockup.html](mockup.html) - Approved conceptual UI mockup.
- [docs/specs/features/web-monitor-file-viewer/solution.md](../web-monitor-file-viewer/solution.md) - Base File Viewer technical solution (`RM10`).
- [api/operator/main.tsp](../../../../api/operator/main.tsp) - Operator and Web API TypeSpec contract.
- [internal/controller/web/service.go](../../../../internal/controller/web/service.go) and [internal/controller/web/files.go](../../../../internal/controller/web/files.go) - Web controller security headers and file serving handlers.
- [internal/usecase/webfile/classify.go](../../../../internal/usecase/webfile/classify.go) and [internal/usecase/webfile/service.go](../../../../internal/usecase/webfile/service.go) - File classification, bounded validation, and grant enforcement.
