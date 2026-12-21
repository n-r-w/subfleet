# ISS.38: Compressed and Vendor-Split Web UI Static Assets for Fast Remote Cold Loads

## Definitions

- **Cold load**: opening the Web Monitor / Workbench in a browser with an empty cache or after a new Subfleet release changes hashed asset URLs.
- **Post-update reload**: reloading the Web UI after a Subfleet build that changes application code (`web/src/`) without changing resolved third-party vendor imports or dependencies.
- **Direct remote access**: reaching Subfleet's built-in HTTP server over the internet, VPN, or tunnel without an external reverse proxy that applies HTTP compression.
- **Pre-compressed sidecar**: a deterministic `.gz` or `.br` file emitted alongside its original static asset during the frontend production build and embedded into the Go binary.

## Context and Problem

See [problem.md](problem.md).

Static bundle analysis confirmed the root causes on current `master`:
- Startup JavaScript (`index-*.js`) is **1,678 KB** uncompressed (535 KB gzip / 489 KB Brotli q6) and served uncompressed (`identity`) by `internal/controller/web/static.go`.
- All eager third-party dependencies (Ant Design ~558 KB, CodeMirror ~285 KB, React ~218 KB, `highlight.js` with 26 languages ~120 KB, Markdown ~91 KB, router/query ~78 KB) are bundled into the single entry chunk, so every application-only update invalidates the entire 1.68 MB entry cache.
- While `@pierre/diffs` / Shiki diff highlighting is already lazy-loaded, `FileViewer` and `highlight.js` (+ 26 languages) are eagerly imported into the entry bundle even though they are only needed when opening a file drawer or `/files/:token`.

## Goal

Substantially reduce cold-load and post-update network transfer sizes when accessing the Subfleet Web UI directly over slow or remote connections, with safe lazy-chunk failure recovery and strict HTTP representation semantics, without changing visual appearance, API/SSE streaming behavior, or requiring an external reverse proxy.

## Affected Scenarios

- Operator opens `/` (or a task/session deep link) remotely with an empty browser cache over a direct connection.
- Operator reloads the Web UI after a Subfleet application-only update that leaves third-party vendor imports unchanged (warm browser cache).
- Operator opens a file in the File Viewer drawer or navigates directly to `/files/:token` (including recovery if a stale browser tab encounters a missing/failed lazy viewer chunk).
- Clients without compression support, with explicit `Accept-Encoding` quality weights, conditional validators (`If-None-Match` / `If-Match`), or issuing `HEAD` / `Range` requests fetch static assets.
- Operator uses Web API endpoints, SSE streams (`/api/v1/web/stream`, `/api/v1/sessions/{id}/events`), user file downloads (`/api/v1/web/files/{token}/content`), and `/mcp` unchanged.

## Scope and Non-Scope

**In scope:**
- Build-time pre-compression (`.br` and `.gz`) of eligible static web assets during production web builds, using Node's built-in `zlib` without adding new npm or Go dependencies.
- RFC 9110 `Accept-Encoding` content negotiation (`br`, `gzip`, `identity`) in the Go static asset handler (`internal/controller/web/static.go`) with unified precondition (`304`/`412`), `Content-Encoding`, `Vary: Accept-Encoding`, logical `Content-Type`, encoded `Content-Length`, `HEAD`, `Range`, and error handling.
- Blocking direct external requests to `.gz`/`.br` sidecar URLs.
- Coarse, stable vendor chunk splitting in Vite 8 so application edits that do not change resolved vendor exports preserve vendor chunk hashes and browser cache hits.
- Lazy-loading the File Viewer (`FileViewerPage` route and `FileViewer` drawer content, including `highlight.js` + 26 languages) behind an explicit error/recovery boundary so initial `/` startup does not transfer code-viewer assets and a failed lazy chunk load never blanks the workbench.
- Unit and end-to-end tests verifying HTTP content negotiation, preconditions, headers, sidecar blocking, decoded asset integrity, and lazy-chunk recovery.

**Out of scope:**
- HTTP compression for Operator/Web JSON API responses, SSE/NDJSON live streams, `/mcp`, or user file/image downloads.
- Go binary size optimization (including embedded lazy Shiki syntax-highlighting grammars).
- Visual or behavioral redesign of Web UI screens or components.
- Lazy-loading `Composer` / CodeMirror (kept eager in its own cacheable vendor chunk to preserve synchronous focus restoration and avoid composer input waterfalls on active chats).

## Requirements

### Functional Requirements

- [X] FRQ.01: Production web builds (`npm run build` / `task build-web`) must emit deterministic `.gz` and `.br` pre-compressed sidecars alongside compressible static assets above a minimum size threshold whenever the compressed representation is strictly smaller than the original, while retaining the uncompressed original files (never running in dev mode or on failed/no-write builds).
- [X] FRQ.02: The Go static asset handler (`internal/controller/web/static.go`) must negotiate `Accept-Encoding` per RFC 9110 (`br`, `gzip`, `identity`, case-insensitive tokens, multiple header lines, `q`-values, wildcards, and explicit `q=0` exclusions), treating unspecified `identity` as an acceptable fallback rather than outranking positive compressed codings, preferring `br` over `gzip` over `identity` on ties, defaulting to `identity` when `Accept-Encoding` is absent or empty, and returning `406 Not Acceptable` if the client forbids all available representations.
- [X] FRQ.03: Negotiated static asset responses must share one HTTP precondition path (`304 Not Modified`, `412 Precondition Failed`), preserve the logical `Content-Type` of the requested asset (required under `X-Content-Type-Options: nosniff`), set `Vary: Accept-Encoding` on encoded, identity, conditional, and `406` responses for static assets, set `Content-Encoding` and exact encoded `Content-Length` on successful `200` `GET` and `HEAD` encoded responses, preserve existing `Cache-Control` policies (`immutable` on successful `/assets/` responses, `no-cache` for HTML), and never attach `Content-Encoding` or `immutable` caching to error responses (`404`, `405`, `406`, `412`, `416`, `500`).
- [X] FRQ.04: Direct HTTP requests targeting `.gz` or `.br` sidecar paths (under `/assets/` or root) must return `404 Not Found` (for `GET`/`HEAD`; `405` for unsupported methods) rather than serving sidecar bytes or falling back to `index.html`.
- [X] FRQ.05: `Range` requests on `GET` static assets must serve `identity` byte ranges when `identity` is acceptable (preserving standard `206` / `416` semantics), and ignore `Range` to serve a full `200 OK` acceptable encoded representation when `identity` is disallowed; `HEAD` requests must ignore `Range` and report full negotiated representation metadata.
- [X] FRQ.06: Vite production builds must split stable third-party vendor libraries into coarse named vendor chunks (`vendor-react`, `vendor-router-query`, `vendor-antd`, `vendor-editor`, `vendor-markdown`) without disabling tree shaking and without pulling lazy diff/syntax-highlighting grammars into startup chunks.
- [X] FRQ.07: `FileViewerPage` and the `FileViewer` content inside `FileViewerDrawer` (including `CodeViewer` and `highlight.js`) must be lazy-loaded behind a dedicated error recovery boundary outside `<Suspense>` so initial startup on `/` does not download file-viewer or `highlight.js` code, inline file links stay clickable, drawer Close / page Back remain usable during load and error, and a failed chunk import renders an inline recovery prompt with an explicit reload action rather than blanking the application.

### Non-Functional Requirements

- [X] NRQ.01: Cold-load transfer size for all initial JS + CSS assets over Brotli/gzip must drop by at least 65% compared to the current 1.73 MB uncompressed transfer (measured probe: ~468 KB Brotli / ~501 KB gzip, >71% savings).
- [X] NRQ.02: Representative application-only edits under `web/src/` that leave resolved third-party vendor imports, build configuration, and toolchain unchanged must preserve all split `vendor-*.js` chunk filenames and content hashes so remote browsers reuse cached vendor chunks. (Edits that import new third-party exports may naturally update the affected tree-shaken vendor chunk.)
- [X] NRQ.03: Zero new Go dependencies (`go.mod`) and zero new npm packages (`web/package.json`) may be added; Node built-in `node:zlib` handles build-time compression.
- [X] NRQ.04: Static asset compression and chunking must not affect `/api/*`, SSE streaming flush behavior/timeouts, user file downloads, `/mcp`, or `scripts/generate-web-screenshot.mjs`.

## Justification of Requirements

- `FRQ.01`–`FRQ.05`, `NRQ.01`, `NRQ.03`, `NRQ.04`: Close `PRB.01` by delivering Brotli and gzip compressed static assets directly from Subfleet with strict RFC 9110 precondition/range/header parity, zero runtime compression CPU overhead, zero external dependencies, and zero risk to API/SSE handlers.
- `FRQ.06`–`FRQ.07`, `NRQ.02`: Close `PRB.02` by separating stable vendor libraries from application code and safely deferring `highlight.js` / File Viewer off the initial `/` path with resilient chunk-failure recovery.
- Omitted: lazy-loading CodeMirror (`Composer`) is intentionally omitted in favor of a cacheable `vendor-editor` chunk so active-chat typing and focus restoration incur zero extra round-trip latency or layout shift.

## Critical Scenarios

- SCN.01 (Brotli and gzip cold load): Given a freshly built embedded Web UI, when a client requests `/assets/index-*.js`, `/assets/vendor-*.js`, and `/assets/index-*.css` with `Accept-Encoding: gzip, deflate, br`, the server returns `200 OK`, `Content-Encoding: br`, `Vary: Accept-Encoding`, logical `Content-Type`, `Cache-Control: public, max-age=31536000, immutable`, exact encoded `Content-Length`, and body decoding byte-for-byte to the original asset. With `Accept-Encoding: gzip`, it serves `Content-Encoding: gzip` identically.
- SCN.02 (Identity fallback, q-values, and 406): Given a static asset with `.br` and `.gz` sidecars:
  - Absent or empty `Accept-Encoding`, or `Accept-Encoding: identity`, returns `200 OK` uncompressed with `Vary: Accept-Encoding` and no `Content-Encoding`.
  - `Accept-Encoding: br;q=0, gzip;q=0.8` returns `gzip` (unspecified `identity` does not outrank `gzip`).
  - `Accept-Encoding: br;q=0, *;q=1` never selects `br` (selects `gzip`).
  - `Accept-Encoding: br;q=0, gzip;q=0, identity;q=0` (or `*;q=0`) returns `406 Not Acceptable` with `Vary: Accept-Encoding` and no `Content-Encoding` or `immutable` caching.
- SCN.03 (HEAD, Range, and HTTP preconditions): Given a compressed static asset:
  - `HEAD` with `Accept-Encoding: gzip` (with or without `Range`) returns `200 OK`, `Content-Encoding: gzip`, exact gzip `Content-Length`, and an empty body.
  - `GET` with `Range: bytes=0-99` and `Accept-Encoding: gzip, br` returns `206 Partial Content` on `identity` without `Content-Encoding`; if `identity;q=0`, returns full `200 OK` encoded representation.
  - `GET` with `If-None-Match: *` returns `304 Not Modified` with empty body and `Vary: Accept-Encoding`; `GET` with `If-Match: "other"` returns `412 Precondition Failed` with no `Content-Encoding` or `immutable` caching.
- SCN.04 (Sidecar URL protection): Given `GET /assets/index-*.js.gz`, `GET /assets/index-*.js.br`, or `GET /index.html.gz`, the server returns `404 Not Found` (never raw sidecar bytes and never SPA `index.html`); `POST` returns `405 Method Not Allowed`.
- SCN.05 (Stable vendor cache reuse): Given two clean production builds differing only in an application edit under `web/src/` that leaves resolved vendor imports unchanged, all `vendor-*.js` chunk filenames and hashes remain identical while only the app entry chunk changes (~90 KB Brotli / ~96 KB gzip).
- SCN.06 (Lazy File Viewer & chunk-failure recovery): Given a cold load of `/`, the browser fetches neither `FileViewer` nor `highlight.js` chunks; opening a file drawer or visiting `/files/:token` dynamically loads the viewer chunk and displays highlighted code. When the lazy viewer chunk fails to load (404/network error), the drawer/page displays an inline error with Close/Back intact and an explicit Reload recovery action without blanking the workbench or losing open drafts.
- SCN.07 (Non-regression on streams and APIs): Given live `/api/v1/web/stream` SSE, `/api/v1/web/files/{token}/content`, and JSON API endpoints, responses remain uncompressed with existing headers and streaming latency unchanged.
- NRQ.03: no scenario. Verified by `git diff go.mod web/package.json`.

## Open Questions

No open questions.

## Technical Supplement

None. Detailed architecture and configuration are documented in [solution.md](solution.md).

## References

- [Problem Statement](problem.md)
- [Technical Solution](solution.md)
- [Issue Register](../issues.md)
