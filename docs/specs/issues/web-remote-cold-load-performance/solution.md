# Technical Solution: ISS.38 — Compressed and Vendor-Split Web UI Static Assets

## Problem Statement

See [problem.md](problem.md) and [prd.md](prd.md).

Opening the embedded Web UI over a direct remote connection currently transfers an uncompressed 1.68 MB monolithic JavaScript entry bundle (`index-*.js`) on cold load and invalidates all third-party libraries on every application-only build.

## Proposed Solution

Combine three targeted, zero-dependency changes at the build and static-serving boundaries:
1. Build-time `.br` and `.gz` sidecar generation in `web/vite.config.ts` using Node's built-in `node:zlib` in a production-only `writeBundle` hook.
2. RFC 9110 `Accept-Encoding` negotiation in `internal/controller/web/static.go` + `encoding.go` routing all representations through one unified `http.ServeContent` precondition path with strict MIME, `Vary`, `Content-Length`, `HEAD`, `Range`, and sidecar-blocking guarantees.
3. Coarse stable vendor chunking (`build.rolldownOptions.output.codeSplitting.groups`) plus lazy-loading `FileViewerPage` and `FileViewer` behind a dedicated error recovery boundary (removing `highlight.js` + 26 languages from `/` cold load).

### 1. Vite Production Build: Vendor Chunking & Build-Time Pre-Compression (`web/vite.config.ts`)

1. **Stable vendor chunk groups (`build.rolldownOptions.output.codeSplitting.groups`)**:
   Configure explicit, mutually disjoint vendor groups targeting `node_modules` paths so lazy `@pierre/diffs` / Shiki grammars stay completely outside eager vendor chunks and tree shaking remains intact:
   - `vendor-react`: `/node_modules\/(react|react-dom|scheduler)\//`
   - `vendor-router-query`: `/node_modules\/(react-router|@tanstack\/react-query|@tanstack\/query-core)\//`
   - `vendor-antd`: `/node_modules\/(antd|@ant-design|@rc-component|@emotion|stylis)\//`
   - `vendor-editor`: `/node_modules\/(@codemirror|@lezer|@marijn|style-mod|w3c-keyname)\//`
   - `vendor-markdown`: `/node_modules\/(marked|dompurify)\//`
   Verified in a Vite 8 / Rolldown build probe:
   - Produces 7 startup JS files (5 vendor chunks, app entry, tiny 779 B runtime) + CSS totaling **1,597 KB raw / 501 KB gzip-9 / 468 KB Brotli-q6** (71%–73% reduction vs 1.73 MB uncompressed).
   - Zero circular vendor -> app edges; `@pierre/diffs`, Shiki, `FileViewer`, and `highlight.js` remain completely outside startup chunks.
   - Edits under `web/src/` that leave resolved third-party imports unchanged keep all five `vendor-*.js` filenames and hashes byte-identical (app entry alone is ~90 KB Brotli / ~96 KB gzip). Edits adding previously unused third-party exports naturally update only the affected tree-shaken vendor chunk.
2. **Build-time pre-compression plugin (Node built-in `node:zlib`)**:
   Add a small inline Vite plugin with `apply: 'build'` using the `writeBundle(options, bundle)` hook (so it runs strictly after a successful production write to disk, resolves the actual `options.dir`, never runs in dev or `write: false`, and surfaces write errors):
   - Eligible extensions: `.js`, `.css`, `.html`, `.svg`, `.json`.
   - Minimum raw size threshold: `1024` bytes (skips tiny files such as ~978 B `index.html` or ~838 B `favicon.svg` unless they exceed 1 KB).
   - Emits deterministic `.gz` (`zlib.gzipSync(data, { level: 9 })` with OS/mtime header bytes zeroed for reproducible builds) and `.br` (`zlib.brotliCompressSync(data, { params: { [zlib.constants.BROTLI_PARAM_QUALITY]: 6, [zlib.constants.BROTLI_PARAM_MODE]: zlib.constants.BROTLI_MODE_TEXT } })`), writing a sidecar only when `encoded.length < data.length`.
   - Retains all original uncompressed files untouched (preserving `scripts/generate-web-screenshot.mjs` and identity fallback).
   - Because `internal/controller/web/static.go` uses `//go:embed dist`, `.gz` and `.br` sidecars are automatically embedded into the Go binary.

### 2. Lazy-Loading File Viewer & `highlight.js` with Chunk-Failure Recovery (`web/src/`)

1. **Shared `ChunkErrorBoundary` component (`web/src/components/ChunkErrorBoundary.tsx`)**:
   - Minimal React error boundary placed **outside** `<Suspense>` around each lazy viewer subtree.
   - When a dynamic `import()` fails (for example, stale browser tab after daemon upgrade or transient network interruption), renders an inline Ant Design `<Alert type="error">` explaining that the viewer could not be loaded with an explicit **Reload page** button — never blanking the surrounding workbench or losing an open chat draft, and never auto-reloading in a loop.
2. **`web/src/App.tsx`**:
   - Lazy-load `FileViewerPage` via `React.lazy(...)` wrapped in `<ChunkErrorBoundary><Suspense fallback={<Spin />}>...</Suspense></ChunkErrorBoundary>`, keeping navigation/Back accessible.
   - Keep `MonitorShell` eager so `/` avoids an extra startup round-trip waterfall.
3. **`web/src/components/fileviewer/FileViewerDrawer.tsx`**:
   - Lazy-load `FileViewer` via `React.lazy(...)` wrapped in `<ChunkErrorBoundary><Suspense fallback={<Spin />}>...</Suspense></ChunkErrorBoundary>` inside the Ant Design `<Drawer>`, mounted only when the drawer is open (`files.length > 0`).
   - Keep the Drawer shell, Close button, URL query resolution, scroll positions, file-grant renewal, `linkText.tsx`, and `fileTokens.ts` eager and unaffected.

### 3. Go Static Asset Content Negotiation (`internal/controller/web/static.go` + `encoding.go`)

Confine all changes to `internal/controller/web/static.go`, `internal/controller/web/service.go`, and a new `internal/controller/web/encoding.go`:

1. **Method & sidecar URL precedence in `serveStaticOrSPA`**:
   - Check HTTP method first (`GET`/`HEAD` only; else `405 Method Not Allowed` with `Allow: GET, HEAD`).
   - Immediately reject any cleaned path ending in `.gz` or `.br` (case-insensitive) with `http.NotFound(w, r)` before asset lookup or SPA `index.html` fallback.
   - Require the original identity asset to exist before probing `.br`/`.gz` sidecars.
   - Route `/`, `/index.html`, and SPA deep links through the exact same logical asset representation selector (`index.html` with `Cache-Control: no-cache`) using a fresh seekable reader per request.
2. **RFC 9110 `Accept-Encoding` parser (`encoding.go`)**:
   - Combine all `Accept-Encoding` header lines, split comma-separated entries, case-fold tokens, parse optional `;q=` weights (`0.000`–`1.000`; ignoring malformed items).
   - Absent or empty `Accept-Encoding` selects `identity`.
   - For a non-empty header:
     - Explicit token weights override `*` wildcard (`br;q=0, *;q=1` never selects `br`).
     - Explicit `identity;q=X` honors `X`; unspecified `identity` is an acceptable **fallback** (lower priority than any explicitly accepted compressed coding, so `br;q=0, gzip;q=0.8` selects `gzip`), unless `*;q=0` explicitly forbids unspecified codings!
     - Rank available representations (`br`, `gzip`, `identity`) by highest positive weight, breaking ties `br` > `gzip` > `identity`.
     - If no available representation is acceptable (including an identity-only file like small `index.html` when client sends `identity;q=0` or `*;q=0`), set `Vary: Accept-Encoding` and return `406 Not Acceptable` with no `Content-Encoding` or `immutable` caching.
3. **Unified `http.ServeContent` precondition, `HEAD`, and `Range` handling**:
   - Always open/stat the selected representation and resolve logical `Content-Type` from the original filename (or sniffing original identity bytes — NEVER compressed bytes) BEFORE writing any response headers.
   - Always add `Vary: Accept-Encoding` on the static representation selection path (including `identity`, encoded, `304`, `406`, and `412`).
   - **Range handling**:
     - On `HEAD`: strip `Range` on a shallow request clone (`r2 := r.Clone(r.Context()); r2.Header.Del("Range")`) per RFC 9110 §9.3.2 so `HEAD` always reports full negotiated representation metadata.
     - On `GET` with a `Range` header: if `identity` is acceptable (evaluated via the exact same negotiation rules), select `identity` and pass `r` to `http.ServeContent` (standard `206`/`416` byte ranges); if `identity` is disallowed (`q=0`), strip `Range` on a shallow request clone and serve the full acceptable encoded representation.
   - **Serving via `http.ServeContent`**:
     - Delegate BOTH `identity` and encoded (`br`/`gzip`) responses through `http.ServeContent` on a fresh seekable `io.ReadSeeker` using the logical filename so conditional requests (`If-None-Match: *` -> `304`, `If-Match` -> `412`) follow one consistent HTTP precondition engine.
     - For encoded representations (`br`/`gzip`), wrap the `http.ResponseWriter` with a tiny status-aware header guard (or commit `Content-Encoding`, exact encoded `Content-Length`, and success `Cache-Control` only on `200 OK` in `WriteHeader`) so `304 Not Modified`, `412 Precondition Failed`, and error statuses (`404`/`405`/`406`/`416`/`500`) NEVER leak `Content-Encoding`, encoded `Content-Length`, or `immutable` caching!
   - **Scope isolation**: `/api/*`, SSE streams (`/api/v1/web/stream`, `/api/v1/sessions/{id}/events`), `/api/v1/web/files/{token}/content`, images, and `/mcp` remain completely untouched.

## Performance and Resource Considerations

- **Cold load transfer (measured Vite probe)**: startup JS + CSS drops from **1,727 KB** uncompressed to **~468 KB Brotli** (~73% reduction) or **~501 KB gzip** (~71% reduction) after lazy-loading `FileViewer` + `highlight.js`.
- **Post-update transfer (measured Vite probe)**: application-only edits leaving vendor imports unchanged invalidate only the app entry chunk (**~90 KB Brotli / ~96 KB gzip**), avoiding re-downloading the five cached vendor chunks.
- **Runtime CPU & memory**: zero per-request compression CPU and zero startup re-compression memory; sidecars are read directly from read-only embedded FS bytes.
- **Build time**: measured ~0.3 s compression compute in Node `zlib` (gzip level 9 + brotli quality 6) excluding disk I/O.
- **Binary size**: embedding `.gz` and `.br` sidecars adds ~4.4 MB to the Go binary (explicitly noted as out of scope in `problem.md`).

## Rollout and Data Migration

- No database migrations or API schema changes.
- Existing `Cache-Control: no-cache` on `index.html` and immutable hashed filenames under `/assets/` ensure remote browsers pick up split chunks automatically on reload.
- **Build prerequisite**: `ensure-web-dist` in `Taskfile.yml` only checks `index.html` existence; therefore run a fresh `task build-web` after modifying `web/` before running Go embedded integration tests (`task check` / `task itest`), so `internal/controller/web/dist/` contains freshly generated `.gz`/`.br` sidecars.

## Security Considerations

- Blocking direct requests to `.gz` and `.br` paths prevents unintended exposure or SPA fallback confusion for sidecar files.
- Resolving logical `Content-Type` from original names/bytes guarantees strict compatibility with `X-Content-Type-Options: nosniff` and Content-Security-Policy.
- Keeping compression isolated to static embedded assets prevents BREACH/oracle risks on dynamic authenticated API responses and prevents buffering interference on SSE streams.

## Overengineering and Overspecification Considerations

- **Why build-time sidecars instead of runtime gzip middleware**: static embedded assets are immutable per build; pre-compressing at build time avoids runtime CPU, delivers Brotli with zero Go dependencies, yields exact `Content-Length` on `HEAD`/`GET`, and avoids any risk to SSE flushes or `http.ResponseController`.
- **Why Brotli q6 alongside gzip**: Node's built-in `zlib` produces both in one pass with zero extra dependencies; Brotli saves an additional ~33 KB on startup JS+CSS for modern browsers while gzip covers every HTTP client/tunnel.
- **Why `Composer` / CodeMirror stays eager in `vendor-editor`**: avoids synchronous focus-restoration regressions and typing waterfalls when opening active chats while remaining cached across unchanged-import updates.
- **Details left to implementers**: exact regex syntax in `vite.config.ts`, deterministic gzip header byte-zeroing helper, and exact unit/E2E test table structure.

## Open Questions

No open questions.

## References

- [Problem Statement](problem.md)
- [Requirements](prd.md)
- [RFC 9110 §§9.3.2, 12.5.3, 13.2, 14.2](https://www.rfc-editor.org/rfc/rfc9110.html)
- [RFC 9111 §4.1 Vary](https://www.rfc-editor.org/rfc/rfc9111.html#section-4.1)
