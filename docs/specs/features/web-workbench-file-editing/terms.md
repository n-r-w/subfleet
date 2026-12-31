# Terms and Definitions

- **Code contour**: The shared Web Workbench frontend and Operator API boundary covering source viewing, editing, diffing, in-view find (`RM53`), Git blame (`RM62`), and code navigation (`RM65`) across `FileViewer` and `DiffView`.
- **Code surface**: A unified `CodeMirror 6` rendering and editing surface (`CodeSourceSurface` for `FileViewer` source mode; `CodeDiffSurface` for `DiffView` Split and Unified comparisons).
- **Logical document**: The normalized LF `CodeMirror 6` `Text` snapshot (`savedDoc` vs. `currentDoc`) kept separate from original disk encoding (`eol`, `hasBom`, `mixedEol`) and exact disk `savedHash`.
- **Working-tree diff**: A diff section whose modified side represents an existing regular file on disk in the active checkout (`unstaged` or untracked file with an existing working-tree file).
- **Comparison baseline**: The read-only reference side of a diff (`index` for unstaged changes, empty baseline for untracked files, `HEAD` for staged changes, `base...HEAD` merge-base for committed diffs, or parent commit for single-commit diffs).
- **Dirty buffer**: An open editor document whose logical `currentDoc` differs from `savedDoc` (`!currentDoc.eq(savedDoc)`).
- **Content hash precondition**: The lowercase SHA-256 hash (`expected_hash`) of the last loaded or saved file bytes, verified by the daemon before writing to prevent silent overwrites of concurrent external disk changes.
- **Grant provenance**: The opening scope metadata (`project` root + relative path vs. `host` resolved path) recorded on an in-memory `webfile` grant so identical physical paths opened under different scopes retain distinct write admission rules.
