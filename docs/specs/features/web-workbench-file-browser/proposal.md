# RM14 Proposal: Web Workbench Project File Browser

## Overview

Add a read-only `Files` tab alongside `Activity` and `Changes` in the right panel of Web Workbench, allowing operators to browse project or worktree files, preview them in place, and insert file or line-range references into the message composer.

## Planned Scope

- **Project and worktree tree:** Show the active project or selected worktree as a lazily expanded tree with filename and path search.
- **Reusable preview tab:** Open files in one reusable preview tab beside `Chat` in the center pane, keeping both the file tree and the message composer available. Reuse the `RM10` file viewer, including open in a separate browser tab and download.
- **Path and line-range reference actions:** Copy a file or directory path or insert it at the draft caret without sending. For plain text and source files only, support selecting a line or line range to include `#L12` or `#L31-L45` (use Raw mode for Markdown and HTML). Offer both relative and absolute paths, defaulting to paths relative to the chat's working directory for targets inside it and absolute paths for targets outside it.

## Planned Extensions

- **RM14.1 (File system navigation):** Switch `Files` between the project tree and a folder-by-folder browser on the Subfleet host. Support editable paths with completion, breadcrumbs, navigation history, and recent folders. Preserve each view's position independently without changing the chat's working directory.
- **RM14.2 (Quick path insertion):** Extend `@` in the composer to navigate directories and complete paths directly, including `@internal/`, `@../`, `@~/`, and `@/`, while retaining workspace filename search.

## Design Reference

See [mockup.html](mockup.html) for the interaction guide and design sketches covering the full flow from browsing to inserting a reference, preview reuse, path choices, and open design questions.

## Status

Superseded historical proposal for `RM14` (`RM14.1`, `RM14.2`); see the implemented specifications in [problem.md](problem.md), [terms.md](terms.md), [prd.md](prd.md), [solution.md](solution.md), and [plan.md](plan.md).
