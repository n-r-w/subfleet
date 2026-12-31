# Architecture: Web Workbench Code Navigation (`RM65`)

## Architectural Goals and Constraints

- Deliver symbol-level **Go to Definition** (`Ctrl+click` on Linux/Windows, `Cmd+click` on macOS) and **Find References** (unmodified right-click -> `Find References` -> select a result to open) inside Web Workbench without leaving the browser ([proposal.md](proposal.md)).
- Build directly on the unified **`CodeMirror 6`** code surface established by `RM64` ([`web-workbench-file-editing/architecture.md`](../web-workbench-file-editing/architecture.md)) so symbol coordinate extraction, hover feedback, context menus, and navigation attach once across `FileViewer` (source mode) and `DiffView` (working-tree side) with zero duplicate DOM coordinate mapping.
- **Scope constraints:**
  - Strictly read-only navigation (`Go to Definition` and `Find References`). Symbol renaming, bulk replacements, code actions, formatting, diagnostics panels, and refactoring are out of scope.
  - Initial navigation surface targets **current admitted source files and the working-tree side of diffs** (omitting symbol actions on historical commits, index blobs, and unified deleted widgets unless revision-aware semantics are explicitly added later).
  - Zero SQLite schema migrations: LSP sessions are ephemeral in-memory daemon processes managed per active checkout and language server.
  - Keep navigation frontend modules strictly lazy-loaded alongside `codeeditor/` so cold-load startup transfer budgets stay unaffected.

## Key definitions and abbreviations

See [`docs/terms.md`](../../../terms.md) and [`web-workbench-file-editing/terms.md`](../web-workbench-file-editing/terms.md).

- **Code position**: 0-based `{ line, character }` UTF-16 offset matching both `CodeMirror 6` document coordinates and LSP 3.17's mandatory default position encoding (computed against the logical LF document after stripping any leading BOM consistently with `RM64`).
- **Revision-bound request**: A navigation query explicitly tied either to a verified disk `content_hash` (clean view) or to the editor's current logical draft text (when dirty), preventing stale or cross-tab mismatches.
- **LSP session**: A lazily spawned stdio JSON-RPC 2.0 language-server process owned by the Subfleet daemon for one `(physicalCheckoutRoot, languageServer)` pair.

## System Context

- **Upstream dependency:** `RM64` ([`web-workbench-file-editing/architecture.md`](../web-workbench-file-editing/architecture.md)) supplies `CodeSourceSurface`, `CodeDiffSurface`, composable CM6 `Extension[]` support, Light DOM `contextmenu`, and `DirtyGuardContext`.
- **Frontend consumers (`web/src/components/codenav/`):** Attaches `navigationExtension.ts` via `codeeditor`'s composable extensions and coordinates cross-file jumps (and `← Back` return targets, including returning to a diff) through the host inspection navigation owner and `DirtyGuardContext`.
- **Go backend (`internal/usecase/codenav/`, `internal/infra/lsp/`):** Manages lazy stdio language-server processes, serialized per-session document sync/query/restore, target path admission, and grant issuance.
- **External dependencies:** Host-installed language server binaries on `PATH` (concrete initial server roster and any optional overrides deferred to `RM65`'s PRD). Subfleet does not bundle or auto-install language servers.

## Solution Overview

1. **Frontend `CodeMirror 6` Navigation Plug-in (`web/src/components/codenav/`):**
   - **Exact coordinate extraction:** Uses `EditorView.posAtCoords({ x, y })` and `state.doc.lineAt(pos)` on admitted current source (`FileViewer`) and working-tree diff editors (`DiffView`, side `b` in Split / live doc in Unified — explicitly skipping deleted widgets and read-only comparison baselines) to compute `{ line: line.number - 1, character: pos - line.from }` (UTF-16).
   - **Go to Definition (`Ctrl/Cmd+hover` + `Ctrl/Cmd+click`):**
     - Holding `Ctrl` (Linux/Windows) or `Cmd` (macOS) over an identifier token applies a transient `Decoration.mark({ class: 'sf-cm-nav-link' })` underline and pointer cursor.
     - `Ctrl/Cmd+click` submits a revision-bound definition request (canceling prior in-flight lookups and discarding stale responses if the originating document changed while pending).
     - A single location jumps directly—revealing in place for same-file hits without remounting, or consulting `DirtyGuardContext` and pushing a return-capable navigation entry onto the host inspection stack for cross-file hits (including jumping from `DiffView` to a definition and stepping `← Back` to the diff). Multiple locations open a compact anchored picker popover (`path:line`).
   - **Find References (unmodified right-click):**
     - Integrates `Find References` into the single Light DOM `contextmenu` decision alongside `RM44` line actions while preserving native browser Copy/Cut/Paste on selected text.
     - Invokes a revision-bound references request and opens a compact, bounded References popover grouped by file; selecting a result follows the same same-file reveal / guarded cross-file navigation path.
2. **Backend Lazy Per-Checkout Stdio LSP Manager (`internal/usecase/codenav/`, `internal/infra/lsp/`):**
   - **Library-backed JSON-RPC 2.0 transport:** Rather than handwriting Content-Length framing, incoming server request/notification interleaving, and cancellation routing, evaluate and adopt a maintained Go JSON-RPC 2.0 LSP transport library (such as `go.lsp.dev/jsonrpc2` or `github.com/sourcegraph/jsonrpc2`, subject to explicit dependency confirmation when `RM65` starts), isolating library types strictly inside `internal/infra/lsp/`.
   - **Standard UTF-16 encoding:** Use LSP 3.17's mandatory default UTF-16 position encoding (omitting speculative dual UTF-8 conversion paths unless a concrete required server proves incapable of UTF-16, reporting incompatible server configurations as unavailable).
   - **Serialized per-session revision sync:** Because one language server instance owns one URI state per `(checkoutRoot, server)`, serialize `open / optional transient didChange / query / restore-or-close` per shared session (with context cancellation) so concurrent tabs or dirty drafts never bleed into another tab's or clean request's lookup!
   - **Lazy lifecycle & clean teardown:** Spawn on first navigation request; shut down idle sessions after an idle TTL and terminate process groups cleanly on checkout removal or daemon shutdown.
   - **Authoritative target admission:** Resolve every returned LSP `file://` URI through Subfleet's existing checkout/host admission policy before issuing a `webfile` grant; if external dependency targets (outside the checkout root) are enabled in `RM65`'s PRD, mark their grants explicitly read-only at grant issuance/deduplication (`webfile` provenance) rather than relying on UI flags.

## Components

- **`web/src/components/codenav/navigationExtension.ts` (new, lazy):** `CodeMirror 6` extension handling modifier hover underlines, `Ctrl/Cmd+click` definition lookup, and symbol hit-testing for `contextmenu`.
- **`web/src/components/codenav/NavigationPopover.tsx` (new, lazy):** Compact bounded picker for multi-target definitions and grouped `Find References` results, honoring `Escape` precedence and theme tokens.
- **`internal/controller/web/codenav.go` (new):** Generated strict HTTP handlers for definition and references routes.
- **`internal/usecase/codenav/` (new):** Authorizes checkout/grant scope uniformly for both operations, orchestrates revision-bound navigation requests, filters returned URIs through existing admission policies, and issues `webfile` grants.
- **`internal/infra/lsp/` (new):** Process-group lifecycle, idle eviction, library-backed stdio JSON-RPC 2.0 transport, and serialized revision-safe `initialize`, `didOpen`/`didChange`/`didClose`, `textDocument/definition`, `textDocument/references`, and `shutdown`/`exit`.

## Component diagram

```mermaid
---
config:
  layout: elk
  flowchart:
      wrappingWidth: 700
      htmlLabels: true
---
flowchart TD
    subgraph fe["Frontend (Lazy)"]
        direction LR
        Surface["`**CodeSourceSurface / CodeDiffSurface**
        RM64 CM6 Engine`"]
        NavExt["`**navigationExtension**
        posAtCoords, Ctrl/Cmd+click,
        Context Menu Find References`"]
        Host["`**Host Navigation & DirtyGuard**
        Same-File Reveal & Return Stack`"]
    end

    subgraph be["Go Backend (No SQLite Changes)"]
        direction LR
        Ctrl["`**Operator HTTP Controller**
        POST .../code/definition
        POST .../code/references`"]
        UC["`**usecase/codenav**
        Admission, Revision Check,
        Target Grant Issuance`"]
        LSP["`**infra/lsp**
        Library JSON-RPC 2.0 +
        Serialized Session Pool`"]
    end

    HostLS["`**Host Language Servers**
    Installed CLI LSPs on PATH`"]

    Surface --> NavExt
    NavExt --> Host
    NavExt -->|Revision-Bound HTTP JSON| Ctrl
    Ctrl --> UC
    UC --> LSP
    LSP -->|stdio JSON-RPC 2.0| HostLS
```

## Overengineering and Overspecification Considerations

- **Complexity:**
  - *Library-backed stdio JSON-RPC 2.0 + standard UTF-16 only:* Avoids handwritten framing/interleaved-notification bugs and avoids a speculative UTF-8 dual-conversion layer.
  - *Serialized per-session revision sync:* Minimal single-session mutex/queue preventing cross-tab dirty-buffer contamination without spawning duplicate LSP processes per browser tab.
  - *Explicitly excluded complexity:* No full LSP feature surface (no diagnostics, hover docs, rename, code actions, workspace symbols, or formatting), no bundled/downloaded server binaries, no persistent symbol index in SQLite, and no historical/deleted-side navigation in initial scope.
- **Overall assessment:** Reusing `RM64`'s `CodeMirror 6` surface keeps the frontend thin while scoping backend LSP strictly to two read-only navigation requests.
- **Specification boundary:**
  - *Fixed here:* Reuse of `RM64` CM6 surfaces and `DirtyGuardContext`, current-file/working-tree initial scope, revision binding, serialized session sync, library-backed UTF-16 JSON-RPC transport, and target admission invariants.
  - *Deferred to `RM65` PRD & `solution.md`:* Concrete supported server roster, whether external library/stdlib targets (with read-only grants), custom `config.yaml` commands, and preview snippets belong in the first `RM65` release, exact TypeSpec schemas, timeouts, and result caps.

## Folder structure

```txt
- web/src/components/codenav/               (new, lazy) CM6 navigation extension, definition/references popover, local CSS
- internal/usecase/codenav/                 (new) Authorization, revision-bound LSP orchestration, URI-to-grant admission
- internal/infra/lsp/                       (new) Library-backed stdio JSON-RPC 2.0 adapter, serialized session pool, process-group teardown
- internal/controller/web/                  (existing) Generated strict handlers for code navigation endpoints
- api/operator/main.tsp                     (existing) Definition and references Operator HTTP contracts
```

## Data Models

- **`CodeNavigationRequest` (ephemeral HTTP payload):** Scoped via task/project checkout selector (including `session_id` / `worktree_id` + verified `root`) or admitted file grant token, carrying `{ path, line, character, expected_hash?, content? }` (with exact revision identity for clean vs. dirty buffers).
- **`CodeNavigationLocation` (ephemeral HTTP response item):** `{ path, display_path, token, line, character, end_line?, end_character?, read_only? }`.
- **`LspSessionKey` (in-memory daemon map key):** `{ physical_checkout_root, server_id }`.

## Programming Interfaces

- **`createNavigationExtension(options)` (`web/src/components/codenav/navigationExtension.ts`):** Attached to `FileViewer` and working-tree `DiffView` via `CodeSourceSurface` / `CodeDiffSurface`'s composable `extensions` prop.
- **`LspNavigator` (`internal/usecase/codenav/`):** Consumer-owned interface implemented by `internal/infra/lsp` passing neutral admitted paths, logical revision payloads, and UTF-16 positions (never leaking JSON-RPC or third-party LSP structs across the port).

## Contracts

- **Operator Code Navigation Endpoints (`api/operator/main.tsp`):**
  - Uniform task checkout, project checkout, and admitted file-token admission for **both** definition (`POST .../code/definition`) and references (`POST .../code/references`).
  - Returns `{ status: "ok" | "unavailable", reason?: string, locations: CodeNavigationLocation[], truncated?: boolean }` so missing language servers degrade quietly without error-state disruption.

## Key Behavior

- **Unmodified right-click vs. `Ctrl/Cmd+click`:** `Ctrl/Cmd+click` invokes Go to Definition directly; unmodified right-click on a symbol exposes `Find References` in the Light DOM context menu (leaving native Copy/Cut/Paste intact on selected text).
- **Revision safety & cancellation:** Clean requests verify `expected_hash` before querying; dirty requests supply logical text synchronized transiently inside the serialized session lock; navigating or editing cancels in-flight requests and discards stale responses.
- **Navigation history & dirty protection:** Same-file targets reveal in place without remounting; cross-file targets consult `DirtyGuardContext` first and push a return-capable entry onto the host inspection stack (supporting `← Back` to both `FileViewer` and `DiffView`).

## Configuration

Concrete server auto-detection defaults and whether custom `config.yaml` server overrides ship in the initial `RM65` release are deferred to `RM65`'s PRD.

## Non-Functional Considerations

### Performance, Scaling, and Resource Constraints

- Lazy spawning ensures zero idle CPU/RAM overhead when navigation is unused; idle TTL eviction and bounded concurrent sessions cap daemon memory across worktrees.
- Individual LSP requests enforce bounded timeouts and result caps.

### Security

- Language servers run strictly as local subprocesses of the single-owner daemon inside verified checkout roots.
- Every returned LSP `file://` URI passes through Subfleet's existing admission policy before issuing a `webfile` grant; denied paths are never exposed.

### Reliability and Observability

- Process-group termination prevents orphan LSP children on idle eviction, checkout removal, or daemon shutdown.
- Crashed LSP processes are evicted and respawned lazily on the next explicit request, logging structured `stderr`/exit diagnostics via `slog`.

## Evolution, Compatibility, and Transition

- Depends directly on `RM64` (`CodeMirror 6` unified code surface and `DirtyGuardContext`). Independent of `RM53` (may proceed in parallel with or after `RM53` once `RM64` lands).
- Zero SQLite schema changes or data migrations.

## Architectural Decisions

- **DEC.01 (Shared `CodeMirror 6` `posAtCoords` + composable extension on current source & working-tree diff panes):** Anchor symbol hit-testing, hover underlines, and right-click `Find References` on `RM64`'s CM6 engine, excluding historical/index/deleted widgets from initial scope to avoid misleading revision offsets.
- **DEC.02 (Lazy daemon-managed stdio LSP using a maintained JSON-RPC 2.0 library and standard UTF-16):** Deliver real cross-file semantic navigation with serialized revision-safe document sync, avoiding handwritten framing and speculative UTF-8 dual conversion.

## Architecture Risks

- **RSK.01 (Language server warm-up latency on large repositories):**
  - *Impact:* MEDIUM — Initial indexing on a cold worktree can take several seconds.
  - *Mitigation:* Show a quiet delayed loading indicator, keep requests cancellable on navigation/Escape, and reuse warm sessions until idle TTL expires.
- **RSK.02 (External dependency targets outside the checkout root):**
  - *Impact:* LOW — Definitions in module caches (`GOMODCACHE`, `node_modules`) lie outside the checkout.
  - *Mitigation:* Settle in `RM65`'s PRD whether external library targets are included; if included, admit via `hostfile` policy and mark their grants explicitly read-only at `webfile` grant issuance.

## Trade-off/technical debt

- **Pros:** Zero duplicate frontend coordinate engines; real multi-language semantic navigation; revision-safe dirty/clean isolation; zero cold-start or idle overhead; zero SQLite migrations.
- **Cons / Accepted limitations:** Requires host-installed language servers; cold worktrees incur initial warm-up latency; historical/index diff sides omit symbol navigation in initial scope.

## Assumptions

- **ASM.01:** `RM64` lands first, providing `CodeSourceSurface`, `CodeDiffSurface`, composable extensions, Light DOM `contextmenu`, and `DirtyGuardContext`.
- **ASM.02:** Adopting a Go JSON-RPC 2.0 transport library for `internal/infra/lsp/` will be confirmed when `RM65` implementation begins.

## Open Questions

### QST.01: Initial `RM65` support envelope (resolved in `RM65` PRD)
- **Purpose:** Confirm initial language server roster, whether external module/stdlib targets (with read-only grants), custom `config.yaml` commands, and reference line snippets are part of the first `RM65` release, plus Go JSON-RPC library approval.
- **Impact:** MEDIUM — Determines Stage 3 scope without affecting `RM64` or `RM53` design.
- **How/when resolved:** Settled when writing `RM65`'s PRD and `solution.md` after `RM64` lands.

## Standards Deviations

None.

## References

- [RM65 Proposal](proposal.md)
- [RM64 Unified Code Contour Architecture](../web-workbench-file-editing/architecture.md)
- [RM53 Unified In-View Find Architecture](../web-workbench-unified-find/architecture.md)
- [`docs/guidelines/ui-controls-and-navigation.md`](../../../guidelines/ui-controls-and-navigation.md)
