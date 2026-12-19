# Problem Statement

**ISS.16 — Open.**

## Key definitions and abbreviations

- **`@` file-mention autocomplete:** The popup triggered by typing `@` inside the Web Workbench composer (`DraftEditor.tsx`) to reference workspace files (and potentially directories) in a prompt.
- **Candidate ranking:** Ordering matched paths by relevance (for example, exact basename match, prefix basename match, substring basename match, path segment match, and shallow path preference) before applying any result limit.

## Context

In Web Workbench, typing `@` followed by a query fetches workspace matches from `GET /api/v1/web/tasks/{id}/mentions` and displays them in a CodeMirror autocomplete tooltip. Operators expect typing an existing filename or directory name (such as `@issues`) to surface that exact match immediately at the top of the list.

## Observed Problem

- PRM.01: Web Workbench `@` file-mention autocomplete fails to prioritize relevant filenames/directories and presents results as an undifferentiated raw path list, making it slow and frustrating to find known files.
  - PRB.01: Missing relevance ranking and early alphabetical truncation. Typing `@issues` in a repository containing `docs/specs/issues/` and `docs/specs/issues/issues.md` returns alphabetically sorted descendant paths such as `docs/specs/issues/acp-antigravity-resume-empty-model-catalog/problem.md` first, burying or omitting exact/prefix filename and directory matches. `Review.Search` streams `git ls-files` in alphabetical order, checks only `strings.Contains(strings.ToLower(path), m.query)`, skips directories (`!info.Mode().IsRegular()`), and stops immediately at `maxMentions = 100` (`errTruncated`) without scoring or ranking candidates across the workspace.
  - PRB.02: Poor suggestion list presentation. `DraftEditor.tsx` renders raw `result.paths` strings in a default monochrome CodeMirror autocomplete tooltip with no visual distinction between filename and parent directory, no file/directory type indicator or icon, no match highlighting, and a `More matches · keep typing` detail attached only to the first row.

## Affected Audience

Operators using Web Workbench to reference workspace files or directories via `@` mentions in managed chat prompts.

## Evidence

- Operator screenshots comparing `@issues` in Antigravity (showing `docs/specs/issues/` directory and `docs/specs/issues/issues.md` file at the top, with type labels and clear path context) versus Subfleet (showing alphabetically sorted `docs/specs/issues/acp-*/problem.md` entries in a plain raw-path list).
- [`internal/infra/projectdir/mentions.go`](../../../../internal/infra/projectdir/mentions.go#L41-L148): `Search()` stops at `len(m.paths) >= m.limit` during linear `git ls-files` / directory walk, skips non-regular entries, and applies only case-insensitive substring matching on the full relative path.
- [`internal/usecase/workbench/review.go`](../../../../internal/usecase/workbench/review.go#L14-L45): `maxMentions = 100` caps the unranked scan.
- [`api/operator/main.tsp`](../../../../api/operator/main.tsp#L1274-L1277): `WebMentions` returns only `paths: string[]` and `truncated: boolean` (no entry kind / directory metadata).
- [`web/src/components/DraftEditor.tsx`](../../../../web/src/components/DraftEditor.tsx#L57-L68): passes raw `result.paths` directly to CodeMirror `autocompletion` options with `filter: false`.

## Impact

MEDIUM. Operators typing known file or folder names via `@` cannot reliably select them without typing long path prefixes or scrolling through unrelated alphabetically earlier files.

## Current State

`@` mention search performs an unranked alphabetical substring scan capped at 100 regular files, omits directories, and renders raw path strings in the default CodeMirror autocomplete popup.

## Desired State

`@` mention search scores and ranks matching workspace candidates before truncating so exact and prefix filename/directory matches appear first, and renders suggestions with clear visual hierarchy (filename vs parent path, entry type indicator, match highlighting, and a clean truncation hint).

## Problem Boundary

This issue covers `@` file-mention candidate matching, ranking, entry metadata, and autocomplete dropdown presentation across `internal/infra/projectdir/`, `internal/usecase/workbench/`, `api/operator/main.tsp`, and `web/src/components/DraftEditor.tsx`. File-viewer previews and sidebar browsing (`RM14`) are out of scope.

## Open Questions

- QST.01: Should `@` mention suggestions also include directories (for example `docs/specs/issues/`) alongside regular files, and what should inserting a directory write into the prompt (for example, `@docs/specs/issues/` with a trailing slash)?
  - Purpose: Align suggestion scope and insertion format with operator expectations before updating `WebMentions` and `Review.Search`.
  - Goal: Agree on whether directories appear in the dropdown and how selecting one behaves.
  - If unanswered: Directory entries may remain omitted or insert ambiguous paths without a trailing slash.
- QST.02: Should matching support fuzzy/subsequence queries (for example `@issues` matching `Disclosure.tsx`, or `@d/s/i` matching `docs/specs/issues/issues.md`) as a lower-priority tier below exact/prefix/substring basename and path matches, or restrict matches to contiguous/segment matches?
  - Purpose: Define the scoring/matching contract so noisy matches do not crowd out exact names while keeping shorthand queries useful if desired.
  - Goal: Choose the matching tiers to implement and test.
  - If unanswered: Ranking could either miss expected shorthand queries or introduce low-signal fuzzy noise.
