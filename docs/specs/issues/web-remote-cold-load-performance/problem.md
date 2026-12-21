# ISS.38: Web UI initial load over the internet transfers an uncompressed 1.68 MB monolithic JavaScript bundle

[Issue register](../issues.md)

## Key definitions and abbreviations

- **Cold load**: Opening the Web Monitor / Workbench in a browser with an empty cache or after a new Subfleet version changes hashed asset filenames.
- **Monolithic entry bundle**: A single main JavaScript chunk (`index-*.js`) that combines application code and all non-lazy third-party UI dependencies into one download required before the interface can render.
- **Direct remote access**: Reaching the Subfleet HTTP server over the internet or a VPN/tunnel without an intermediate reverse proxy that applies HTTP response compression.

## Context

The Subfleet daemon serves its embedded Web Monitor SPA from its built-in HTTP server. While local network transfers finish in milliseconds, operators may also access the web UI remotely over the internet (for example, via a tunnel, VPN, or remote host), including over slower or high-latency connections.

## Observed Problem

- PRM.01: Opening the Web UI remotely over direct remote access on a cold load transfers a large uncompressed JavaScript bundle before the page becomes usable, causing avoidable startup delay and redundant re-downloads across updates.
  - PRB.01: When an operator opens the Web UI for the first time over a slow or mobile internet connection without a compressing reverse proxy, the browser must download 1,677.38 kB of uncompressed JavaScript (`index-*.js`) instead of ~540 kB gzipped before rendering the interface.
  - PRB.02: After every Subfleet build that changes application code, the single entry bundle hash changes, forcing remote browsers to re-download stable third-party libraries together with the small application diff.

## Affected Audience

Operators accessing the Subfleet Web UI remotely over the internet, VPNs, or mobile networks, especially without a compressing reverse proxy in front of the daemon.

## Evidence

- Vite production build output warns that chunks exceed 500 kB after minification and reports `internal/controller/web/dist/assets/index-D4-EL4u_.js` at `1,677.38 kB` (`gzip: 540.11 kB`).
- [index.html](../../../../internal/controller/web/dist/index.html) loads the single `index-*.js` entry script upfront.
- [static.go](../../../../internal/controller/web/static.go) sets `Cache-Control: public, max-age=31536000, immutable` for `/assets/` (so warm loads stay cached), but serves embedded static assets directly without HTTP response compression (`gzip` or `br`).
- [vite.config.ts](../../../../web/vite.config.ts) does not configure chunk splitting for vendor dependencies or route/screen boundaries.

## Impact

LOW to MEDIUM depending on network conditions. Warm loads remain fast due to immutable asset caching, and lazy syntax-highlighting language chunks do not affect startup, but cold loads and post-update reloads over slower internet links experience avoidable blank-screen wait time (~3x more bytes transferred when accessed directly without a compressing proxy).

## Current State

- The web build outputs one 1.68 MB main JavaScript entry bundle (`index-*.js`, ~540 kB gzipped) plus lazy chunks (such as diff syntax-highlighting grammars).
- The Go static asset handler serves embedded files with immutable caching for `/assets/` and `no-cache` for `index.html`, without HTTP compression.

## Desired State

Cold loads and post-update reloads of the Web UI over the internet transfer compressed responses and split stable vendor libraries from application code so initial startup is fast even on slower remote connections without requiring an external reverse proxy.

## Problem Boundary

Network transfer size, HTTP compression, and JavaScript chunking for Web UI static assets served by Subfleet during direct remote access under worst-case network conditions (for example, direct tunnel/VPN without a compressing reverse proxy and slow or high-latency internet links). Go binary size (including embedded lazy syntax-highlighting grammar chunks that are not downloaded on startup) is out of scope.

## Assumptions

- Lazy diff syntax-highlighting chunks are only requested when viewing a diff in the corresponding language and do not impact initial page load.

## Open Questions

No open questions.
