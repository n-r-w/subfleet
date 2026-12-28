# RM46: Git operations in Web Workbench

## Problem and outcome

Changes shows local edits, but developers must leave Workbench or delegate Git commands to prepare and publish a commit. Once an agent commits, its changes disappear from the local list. Developers need to review work at any stage, including work already committed or pushed outside Subfleet.

The agreed scope covers preparation, commit, synchronization and hosted review. The [draft workflow](git-process.md) proposes which action to emphasize in each state.

## Interactive design reference

Open [Changes and the Git workflow](mockup.html) locally in a browser. Use **Proposed** for the design reference and **Current** for comparison. The reference covers the Changes inspector, single-file diff and review form. The surrounding chat, example data and reviewer toolbar are not implementation requirements. The mockup runs offline and simulates Git, writing agents and hosting services.

- **Start:** stage files, enter or generate a message, commit, push and open the review form. The main command changes with the checkout state. Its menu offers applicable Git alternatives without repeating that command.
- **Mixed** and **Partial:** compare existing outgoing commits with staged or unstaged work. The two **After partial commit** settings illustrate an [open priority decision](git-process.md#qst01-priority-after-a-partial-commit), not a product preference.
- **Publish**, **Behind** and **Diverged:** inspect first publication and synchronization. **Fail next push** demonstrates recovery after a successful local commit.
- **Review** opens the [MR/PR creation form](mockup.html#review) via the primary action. **Existing** offers the matching request instead. **No CLI** demonstrates [text preparation without submission](mockup.html#no-cli). Switch GitLab/GitHub to compare the hosting flows.

## Review and prepare changes

- [X] FRQ.01: Support the [manual operations](#manual-operations) below in the selected checkout. Keep its branch and location visible, especially for subagent and shared worktrees.
- [X] FRQ.02: Provide file search, a compressed directory tree and the following review contexts. A file opens its own diff in the existing drawer, never an aggregate diff of the group.

| Context | Content |
| --- | --- |
| All changes | Separate collapsible Staged, Changes and Committed groups. A partially staged file appears in both local groups, with the corresponding diff in each. |
| Uncommitted | Staged and Changes only, including untracked files in Changes. |
| Recent commits | Search commits and select one to inspect its files and individual diffs. Historical entries are read-only. |

Committed compares the branch with a selected base, not necessarily its upstream. Default to the original base for a Subfleet-created worktree when available, otherwise the remote default branch. Remember a manual selection. Switching the comparison does not switch the checked-out branch.

## Manual operations

| Task | Scope |
| --- | --- |
| Prepare a commit | Stage / Unstage an individual file or a directory. Stage All / Unstage All in the selected checkout. Unstage preserves working files. |
| Discard Changes | Confirm before discarding unstaged edits or restoring a deleted file from the index. Keep staged content. For a new untracked file, offer Delete File instead. |
| Delete Untracked Files | Separate directory and Changes group command with confirmation listing the affected files. Bulk Discard never deletes untracked files. |
| Commit | Enter a message manually and commit the staged snapshot. Later unstaged edits to the same files stay outside the commit. |
| Commit & Push | One manual command. Push only after a successful commit. If push fails, show that the commit succeeded locally so the user can retry Push alone. |
| Publish and push | Publish Branch to an existing remote and set its upstream. Support ordinary Push and a distinct Force Push with Lease. A rejected lease must not fall back to unconditional force. |
| Retrieve updates | Fetch without integrating changes. Pull only by fast-forward, without automatic merge or rebase on divergence. |
| Work with branches | Create and switch branches in the selected checkout, distinct from creating a new worktree. |

## Commit and publish

- [X] FRQ.03: Provide the commit, branch and remote commands in the table above. Commit & Push is an explicit manual shortcut, not an automatic chain leading to review submission.
- [X] FRQ.04: Let users write text manually or ask a configured CLI agent for an editable draft. Generate a commit message from the index only. Generate the MR/PR title and description from committed changes relative to the selected target, not local edits or just the latest commit. Generation alone never stages, commits, pushes or submits a review. Manual actions do not require an AI agent.

## Writing preferences

Use [RM50 shared settings](../shared-settings/proposal.md) for persistent writing preferences, not Git-specific storage. This dependency applies to preferences, not manual Git actions. It does not require the [RM33 configuration editor](../web-workbench-configuration/problem.md).

Proposed first use: a project can override commit instructions for its company's conventions while inheriting global MR/PR instructions, or vice versa. Apply the same preferences across its worktrees. The exact writing options and how they interact with repository conventions remain open.

## Hosted review

- [X] FRQ.05: After publication, support GitHub pull requests through `gh` and GitLab merge requests through `glab` on the daemon host. Review is a separate step, not an entry in a general Git command menu.

Allow source and target selection, editable title and description, and Draft. Detect an existing open request for the selected source and target and offer to open it in the browser rather than creating a duplicate. Otherwise, when the source is published and ready for review, create the request only on explicit submission. Offer to open the result in the browser.

If the hosting CLI is unavailable or not authenticated, keep text preparation and copying available. Below the description, replace Draft and submission controls with a warning naming the relevant CLI and the actual reason. If the CLI is missing, identify the Subfleet host as the installation location. CLI authentication is independent of the optional writing agent.

## Interaction constraints

- [X] FRQ.06: Use the existing [Workbench control and navigation conventions](../../../guidelines/ui-controls-and-navigation.md) and [disclosure and metadata conventions](../../../guidelines/ui-time-and-metadata.md).

| Scope | Changes | Staged |
| --- | --- | --- |
| File | Stage plus one applicable action: Discard for modified, Restore for deleted, Delete for untracked | Unstage only |
| Directory | Stage directory and Discard tracked unstaged changes in that directory | Unstage directory |
| Group | Stage All and Discard All tracked unstaged changes | Unstage All |

- Keep group actions visible. When Stage All is the primary command, do not repeat it in the Changes group header. Reveal row actions on hover, keyboard `:focus-visible`, or open menu; make them available without hover on touch devices. Hide inapplicable actions, including Discard in an untracked-only directory. Use a bent return arrow for discard/restore and a trash icon for deletion.
- Follow the shared Workbench hover-reveal standard across all `Changes` file and directory rows (`STAGED`, `CHANGES`, `COMMITTED`): keep diff status and line counts visible when row actions reveal, reserving `0px` at rest and expanding trailing space only while revealed so lower-priority filenames truncate cleanly without hiding diff stats or leaving actions pinned after pointer clicks.
- The overflow button and right click open the same menu. Preserve existing file and directory path actions. Do not duplicate quick actions. Put bulk deletion of untracked files in the relevant directory or group menu.
- Use the shared directional chevron for expanded and collapsed groups and folders. Keep drawer navigation in the header. Do not expose manual resize handles or add an ellipsis to the Commit command.
- Place the commit message generator inside the top-right corner of the message editor. In the review form, place **Generate title and description** above both fields: one action drafts both values. Keep a separate copy action for each field.

## Boundaries

See [research and deferred ideas](research.md#ideas-outside-rm46) for alternatives and [open design questions](git-process.md#open-questions) for unresolved choices. Earlier exploratory mockups are not implementation specifications.
