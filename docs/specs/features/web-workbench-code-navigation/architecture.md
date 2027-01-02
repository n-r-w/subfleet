# Architecture: Web Workbench code navigation (RM65)

## Architectural Goals and Constraints

Implement [Go to Definition and Find References](proposal.md) in the browser with offline analysis in the daemon, without installing tools, downloading grammars or starting language servers. Reuse the [shared editor](../web-workbench-file-editing/architecture.md), the desktop [context menu](../web-workbench-editor-context-menu/proposal.md), inspection history and dirty-buffer protection. Navigation is read-only: it does not rename, format, refactor or save files. A user can still edit an ordinarily writable destination.

## Key definitions and abbreviations

- **Revision:** the on-disk bytes identified by the viewer's content hash or the logical document from a dirty editor. Only the requesting editor supplies an overlay.
- **Position:** zero-based logical line and UTF-16 column. Disk text loses its initial BOM and normalizes line endings to LF before analysis. Ranges exclude their end.
- **Checkout:** the verified working directory of a project file or the Git root of a selected live review. A host grant alone does not establish a checkout.
- **Candidate:** a document range returned by an engine. Only the file service can turn it into an openable result.

## System Context

The Workbench and daemon ship together. CodeMirror owns hit testing and reveal. The host owns switching documents, confirmation and return locations. The Operator API transports a revision-bound lookup; the daemon owns analysis and file access. No MCP or durable session changes are required.

## Solution Overview

1. On a symbol action the active editor sends the position, document selector and revision. Hover alone never starts a search.
2. Verify the grant or live review selection, read the source and reject a stale clean revision. Pass the full logical text of the active revision and a request-scoped view of permitted files to the engine.
3. Analyze identifiers and bindings in the active document and admitted neighbors. Match uses to declarations, preserving alternatives when the receiver is ambiguous.
4. Check targets before projecting paths, grants and compact reference previews. Reveal in place or open a token-backed destination with a return location.

## Components

- **Editor integration:** shares symbol interaction and result selection between current source and the working side of a diff. The working-only extension is independent of Find's all-pane extensions.
- **Navigation use case:** owns revision checks, the engine contract and the bounded conversion from candidates to viewer results.
- **File access:** uses `usecase/checkout` (`webfile.RootVerifier`) for selected live review root verification without optional Git comparison metadata enrichment, `infra/projectdir` for rooted path admission, and `infra/hostfile` physical resolution for explicit external targets. `usecase/webfile` owns file grants, rights, expiration, write eligibility, and navigation admission, not the picker.
- **Built-in engine:** uses GoTreeSitter syntax trees and Canopy Facts, not Canopy's workspace index. Extracts declarations, imports, lexical regions and occurrences from supplied text; keeps parser types private.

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
  Editor["`**Workbench**
  Source and working diff`"] -->|Operator HTTP| Service["`**Navigation**
  Revisions and results`"]
  Service -->|Engine| Analysis["`**Offline analysis**
  GoTreeSitter and Canopy Facts`"]
  Service -->|Access and grants| Files["`**File access**
  Checkout and Host access`"]
  Analysis -->|Admitted sources| Files
```

## Overengineering and Overspecification Considerations

- **Complexity:** a text search cannot distinguish comments, shadowed locals or imports. Full compiler analysis would require language toolchains or a separate language implementation. Syntax plus targeted binding rules provides useful navigation without either requirement.
- **Overall assessment:** one analysis port, a bounded in-memory cache and existing access checks suffice. No persistent symbol database, indexing daemon, provider registry or background watcher.
- **Specification boundary:** language-specific matching rules and resource limits belong to the engine; client rendering uses the current Workbench conventions. The TypeSpec contract is authoritative for payloads.

## Folder structure

- `web/src/components/codenav/`, `codeeditor/`, `fileviewer/`, `changes/`: lazy interactions and existing navigation hosts.
- `api/operator/main.tsp`, `internal/controller/web/`: generated HTTP operations, validation and response mapping.
- `internal/usecase/codenav/`: orchestration and consumer-owned contracts.
- `internal/usecase/checkout/`: live review checkout selection and root verification (no optional Git enrichment for file operations).
- `internal/usecase/webfile/`, `internal/infra/projectdir/`: file admission, discovery, alias re-entry checks and grant rights.
- `internal/infra/codenav/`: parser, reusable physical-path summaries, request-local alias index and resolution. `internal/app/` wires `checkout`, `webfile`, `reviewer`, `gitops` and `codenav` directly without a late navigation wrapper or reviewer dependency in `webfile` or `checkout`.

## Data Models

A query carries a verified path, optional checkout, logical text, operation, position and admitted file access. Cached dependencies are keyed by checkout, physical path and text digest; request-local import alias spellings are mapped to physical documents inside the request index and never stored in the shared cache. Neither draft text nor grants are shared through this cache. A result contains locations, availability and whether a bound stopped the lookup.

## Programming Interfaces

The navigation use case consumes `Access` for the origin, `Workspace` for the resulting file rights and `Engine` for both operations. The engine receives only the read side (`Files`) of a workspace: `Files.Read` returns a `Snapshot` pairing the admitted physical path with normalized logical text so aliases are deduplicated and parsed by physical identity. `Workspace.Grant(ctx, openingPath, physicalPath)` rechecks the matched opening route, verifies the resolved physical path matches, preserves the original rights on same-physical-file reveals, and returns the admitted text. The navigation use case previews same-file references from the active revision and other references from the admitted text. A future language server adapter can implement the same engine interface without changing the user interaction, HTTP contract or grant policy. No LSP configuration or process lifecycle is active.

## Contracts

`POST /api/v1/web/code/definition` and `POST /api/v1/web/code/references` accept a viewer token or a task/project selector, expected checkout root and relative path. A task session and project worktree select their respective checkouts. Send exactly one of `expected_hash` and `content`. A conflict requires a fresh source, not a retry against another revision. Successful responses distinguish an empty match list from unavailable analysis. File inspection carries read-only rights independently of lookup results.

## Key Behavior

- Ctrl+click (Cmd+click on macOS) reveals a single definition. **Definitions** offers a choice for multiple hits. **Find References** opens **References**, grouped by file, with line previews. Declaring occurrences are not uses.
- Preserve the existing editor menu inside selections, including clipboard and reference actions. Shift+right-click and touch retain the browser path. Exclude historical files, staged baselines, deleted widgets and original-text reveals.
- Prefer the current file, then path and source position. Editing, leaving or dismissing the query invalidates pending responses. Preserve the active buffer for in-file reveals. Cross-file navigation passes through the dirty guard and retains a return location, including a diff origin.
- Direct imports and aliases, same-package declarations, local shadowing and simple receiver hints help disambiguate names. This is not compiler resolution. Dynamic dispatch, generated code, arbitrary re-exports, macros, package-manager aliases and build-specific visibility can give incomplete or ambiguous results.

## Configuration

No settings. Release builds embed the selected Go, JavaScript (including JSX), TypeScript, TSX, Python and Rust grammars. No host language SDK or package manager is required.

## Non-Functional Considerations

### Performance, Scaling, and Resource Constraints

Load editor code lazily. Parse only on demand; bound discovery, input bytes, identifiers and candidate comparisons. Recheck current membership and revisions before reusing dependency summaries. Return at most 500 admitted locations and indicate incomplete results.

### Security

A known source does not authorize an arbitrary root. Unrooted documents have no workspace crawl. Explicit relative dependencies outside the retained checkout (such as `../shared.ts`) may follow symlinks during physical path resolution; if an external alias resolves back inside the retained root, rooted policy is also enforced without upgrading external read-only rights. Rooted project and review admission continues to reject symlinks. Do not search external dependency caches implicitly. Omit inaccessible paths and their previews. Final grants are rechecked via the matched opening route and pinned to the verified physical path, never silently redirecting to a changed symlink destination. External grants remain distinct from writable grants even for the same path; inspection and save enforce their rights.

### Reliability and Observability

Propagate request cancellation and preserve underlying errors. Missing or inaccessible candidates are skipped. A failed or unsupported lookup must not disrupt editing. The index is disposable and rebuilt on demand.

## Evolution, Compatibility, and Transition

Ship browser and daemon together. No SQLite migration, persisted index or change to existing sessions.

## Architectural Decisions

- **DEC.01:** attach to the shared CodeMirror surface to avoid duplicate coordinate and selection logic.
- **DEC.02:** bundle offline syntax analysis behind a language-neutral port. Host-only LSP would leave a clean installation without navigation. Canopy Facts supplies structure; its full scope graph does not reliably distinguish shadowed locals and aliased imports and reads files independently of grant admission.

## Architecture Risks

- **RSK.01 (medium):** a cold checkout can take noticeably longer than a warm lookup. Keep queries cancellable, reuse verified summaries and show delayed progress.
- **RSK.02 (medium):** a path can be opened through different scopes. Retain the source provenance in grants and reject writes through read-only grants on the server.

## Trade-off/technical debt

Local analysis trades compiler precision for availability without setup. Keep language-specific heuristics inside the engine rather than reflecting them in UI terminology.

## Assumptions

The editor and engine use the same normalized source and UTF-16 coordinates. The browser and daemon use the same release contract.

## Open Questions

None.

## Standards Deviations

None.

## References

- [Workbench operation](../../../operation.md)
- [UI controls and navigation](../../../guidelines/ui-controls-and-navigation.md)
- [GoTreeSitter](https://github.com/odvcencio/gotreesitter) and [Canopy Facts](https://github.com/odvcencio/canopy/tree/v0.20.0/pkg/facts)
