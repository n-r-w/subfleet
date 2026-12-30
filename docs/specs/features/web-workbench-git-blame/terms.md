# Web Workbench File Viewer Git Blame Terminology

- **Blame availability (`blame_status`)**: Eligibility of a visible source-capable file for Git blame (`available`, `not_in_repository`, `untracked`, `no_commits`, or `git_unavailable`), resolved asynchronously so opening or refreshing a document never waits on Git.
- **Blame block**: A maximal contiguous range of 1-based source lines (`start_line`..`end_line`) sharing the same attribution (either one commit OID or uncommitted local changes).
- **Blame gutter**: The optional column rendered immediately to the left of the line-number column in `CodeViewer` while Git blame is enabled, displaying the commit author and date (or `Uncommitted`) on the first visible line of each blame block.
- **Commit details popover**: The interactive overlay opened by clicking a blame gutter cell, presenting the commit subject, author, timestamp, short SHA with full-OID copy action, and optional previous path for renamed files (or a local-change explanation for uncommitted lines).
- **Content hash (`content_hash`)**: Hex-encoded SHA-256 digest of the exact bounded UTF-8 file bytes returned by file inspection or attributed by a blame request, used together with verified row compatibility to ensure rendered blame lines always match the displayed source text.
- **Source-capable file**: An inspected file whose `preview_kind` is `text`, `markdown`, or `html` (regular UTF-8 file within the inline preview size limit).
- **Uncommitted line**: A line modified or added locally without a committed attribution (including unstaged working-tree edits, staged index edits, and merge-conflict markers), represented by Git's all-zero commit OID and surfaced distinctly as `Uncommitted` rather than attributed to a prior commit.
