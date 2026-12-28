# Git Operations Terminology

- **checkout**: One physical Git working tree (main repository checkout or linked worktree) authorized for the open task or one of its subagent sessions.
- **index**: The staged snapshot (`HEAD` to index) of one checkout. A single path may have staged content in the index and separate later modifications in the working tree simultaneously.
- **upstream**: The remote-tracking branch configured for synchronizing the current local branch (for example, `origin/feat/git-actions`). Missing tracking information is distinct from having no configured remote.
- **push destination**: The remote repository and remote branch receiving outgoing commits during `Push` or `Publish Branch`.
- **comparison base**: The reference against which the `Committed` group compares the checked-out branch (defaulting to the worktree's recorded base ref when valid, otherwise the remote default branch). Changing the comparison base does not switch the checked-out branch or change upstream.
- **review source and target**: The published branch under review and the branch it merges into on the hosting service. The target is independent of upstream tracking.
- **primary action**: The single context-sensitive next explicit command recommended for the current checkout state; it never runs automatically.
- **index fingerprint (`index_hash`)**: A read-only SHA-256 hash of the checkout's staged index entries used to detect external or concurrent index modifications before committing or applying an AI-generated commit draft.
- **hosted review**: A GitHub pull request (`PR`, managed via `gh`) or GitLab merge request (`MR`, managed via `glab`) associated with a specific hosting repository, source branch, and target branch.
