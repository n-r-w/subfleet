# RM46: Git workflow in Web Workbench

**Draft for review.** The [interactive design reference](proposal.md#interactive-design-reference) illustrates the workflow. Unchecked decision rules and scenarios remain proposals, even where the mockup needs a default to run.

## Definitions

- **Index:** the staged snapshot of one checkout. A path can also have later edits outside that snapshot.
- **Push destination:** the remote repository and branch that receive outgoing commits. The upstream is the branch tracked for synchronization. When these differ, identify which comparison is being shown.
- **Review source and target:** the published branch to review and the branch it should merge into. The target is not necessarily the upstream. For example, `feature/login` can be synchronized with `origin/feature/login` and still contain four commits to review against `origin/main`.
- **Primary action:** the recommended next explicit command, not a command that runs automatically. An available alternative may still be useful when it is not primary.

## Context and goal

See [RM46 scope and agreed requirements FRQ.01–06](proposal.md). A developer may enter Changes before staging, after an agent has committed or after a push from a terminal. Recommend the next useful action without requiring the previous steps to have run in Workbench.

## Proposed decision model

- [ ] FRQ.07: Determine the next action from the current checkout, not the last button pressed. Re-evaluate after a command, refresh, checkout change or observed external modification. Do not silently change the target of an in-progress action.
- [ ] FRQ.08: Apply the decision tables below. Use a single primary action for the current step. Keep applicable alternative Git commands accessible without repeating the primary. Keep review preparation outside the Git command menu.
- [ ] FRQ.09: Keep branch selection, creation and Fetch independent of progress. Never switch branches by discarding changes or silently stashing. A checkout without a remote still supports local commits. Missing tracking information is not equivalent to a missing remote.
- [ ] FRQ.10: On partial success, show the completed step, the original error and the next valid action. Recheck before retrying an operation with an uncertain result.

### 1. Prepare and commit

Read top to bottom. A failure in a remote service does not prevent independent local work. No action targets another checkout merely because it belongs to the same project.

| Current situation | Primary action | Other paths and transition |
| --- | --- | --- |
| Checkout state unavailable or stale | Refresh | Keep the draft. Do not act on an unverified index. |
| A command is running | Show the current operation | No duplicate submit. Do not turn a completed click into the next command. |
| Unresolved conflicts | Inspect affected files | No ordinary commit or automatic resolution. Refresh after resolution. |
| Index nonempty, message blank | Commit, unavailable until text is entered | Type or generate text. No automatic generation on click. An independent push of earlier commits can still be available. |
| Index nonempty, message ready | Commit | Offer Commit & Push if publication is possible. Show the destination and total outgoing scope, not just the new commit. |
| Only unstaged changes, no outgoing commits | Stage All | Expose Stage All once, as the primary command rather than a second group button. File and folder staging remain available. Never infer selection from a search result. |
| Only unstaged changes and outgoing commits | Push or Publish Branch if safe | Only the already committed work is ready to send. Keep staging available in the tree. Never include these edits in the push. |
| No local edits | Evaluate synchronization | Do not keep an empty commit form as the main task. |

**Mixed state:** `2 staged files, 2 outgoing commits, 0 incoming`. Commit creates one local commit. Push alone sends the two existing commits and preserves the index and message. Commit & Push creates one commit, then sends three. A later modification to either staged file is not part of the staged snapshot. These are three distinct outcomes, not three equal primary actions.

### 2. Synchronize the branch

This table also determines available alternatives while preparing a commit. Never substitute force push for a failed ordinary push.

| Branch state | Next synchronization action | Outcome |
| --- | --- | --- |
| No remote, no commit, or detached HEAD | No direct push | Indicate the missing prerequisite. Offer branch creation for detached HEAD. |
| No upstream, existing remote | Publish Branch | Show or select destination and confirm first publication. Establish tracking on success. Never push to the review target by inference. |
| Ahead only | Push | Send all outgoing commits. Refresh before deciding whether review is ready. |
| Behind only | Pull (fast-forward only) | Preserve local changes. If checkout would overwrite them, stop and explain. |
| Ahead and behind | Explain divergence and offer Fetch to update knowledge | Fetch alone does not reconcile history. No automatic merge, rebase or force. Force Push with Lease is an explicit, separately confirmed alternative, never the default. |
| Tracking state unknown or stale | Fetch or refresh as appropriate | Do not assume a zero delta. Local refresh is not a network fetch. |
| Published and synchronized | Evaluate review | Synchronization alone does not establish a reviewable difference. |

If Commit & Push targets a new branch, confirm publication and destination before committing. After a successful commit, a failed push leaves a local commit. If the failure was transport-related, retry Push alone. If the remote advanced, refresh and resolve the new state rather than retrying blindly. On lease rejection, do not automatically refresh the lease and repeat the overwrite.

### 3. Prepare or open a review

Review is a separate task, not a Git utility. When it becomes the next step it takes the primary position. It does not have to occupy a permanent section.

| Observed state | Review behavior |
| --- | --- |
| Known open request for the selected source and target | Offer Open MR/PR, not Create. Keep the link available if new local work arrives; a later push updates the same source branch. |
| No matching request; source not published or local commits still pending | Finish publication first. Do not offer submission of a stale branch or silently push from the review form. |
| Source and target identical, or no reviewable difference | No creation action. Allow a different valid target. No artificial next step when the work is complete. |
| Source published and current, distinct target, reviewable difference, no matching open request | Offer Create MR/PR. Open the form, not the remote request. Show source, target, title, description and Draft. Only an explicit submit creates it. |
| Published work plus unrelated unstaged edits | Allow review of published commits only. Clearly exclude local edits. No clean-working-tree requirement. |
| CLI unavailable, not signed in, or unsupported host | Offer preparation and copying of review text when a comparison is available. Do not represent this as submission. Keep manual writing independent of the AI provider. |
| Review lookup failed or submission result uncertain | Distinguish unknown from absent. Preserve the draft, retry lookup and open the matching request if it exists. Do not blindly create a duplicate. |

Changing source or target rechecks the comparison and matching open requests. Never overwrite manual edits with a late generation result. A successful submission offers Open MR/PR. A user who already pushed outside Subfleet enters here directly.

### Non-functional requirements

- [ ] NRQ.01: Keep long operations asynchronous and expose progress in their own context. Preserve drafts and the selected checkout across independent work. Do not let a background update move a new destructive action under the pointer.

## Justification of Requirements

FRQ.01–06 capture the agreed capabilities. FRQ.07–09 separate local preparation, synchronization and review because a single checkout can have work in all three. FRQ.10 and NRQ.01 preserve user intent across external changes and partial failure. Borrow the state-dependent recommendation and suppression of duplicate commands from Orca, not the unattended combined paths available in the reference clients.

## Critical Scenarios

- SCN.01: Stage a fix, then add a debug edit to the same file. Review and generate from the staged version. Commit leaves the debug edit intact. If the index itself changes, require another review before using the old draft. (FRQ.01, 02, 04, 07)
- SCN.02: In the mixed state above, exercise each of the three commands independently. Verify that only operations containing Commit consume the index. (FRQ.03, 08)
- SCN.03: On a new worktree branch, commit and publish. After publication compare against the original base, not the newly assigned upstream. Create a draft request, then reopen it without creating another. (FRQ.02, 03, 05, 09)
- SCN.04: Commit succeeds, push fails, then the agent edits another file. Retry sends the existing commit only. A divergent remote instead requires reconciliation. (FRQ.07, 10, NRQ.01)
- SCN.05: A mixed directory contains two tracked edits and a new file. Bulk Discard preserves the new file. Only Delete Untracked Files lists it for deletion. File hover and both menu triggers preserve action separation. (FRQ.01, 06)
- SCN.06: With no host CLI, prepare and copy text. With an authenticated CLI but a timed-out creation, check for the request before retrying. Changing the target must not reuse an unrelated result. (FRQ.04, 05, 10)
- SCN.07: Fetch reveals a behind-only branch, then a different checkout with divergence. Offer fast-forward only in the first case. Never promote Force Push with Lease to the primary action. (FRQ.03, 08, 09)

## Open Questions

### QST.01: Priority after a partial commit

High impact. When outgoing commits and unrelated unstaged edits coexist, the model recommends Push while keeping file staging accessible. Orca's normal commit-area rule favors Stage All. In the [mockup](mockup.html), select **Partial** and switch **After partial commit** between **Push first** and **Stage first** without resetting the checkout. Compare both outcomes for a developer who wants a second commit before pushing.

### QST.02: Shared and changing state

High impact. Define when to require a fresh review after a checkout, index or remote change. See [research questions](research.md#open-questions) for generation inputs and stale state.

### QST.03: Review when work overlaps

Decide how to surface an existing request or a reviewable published branch while unrelated edits remain. Preserve the separation between published and local changes.

## Technical Supplement

Read-only checks confirmed the local `gh` and `glab` commands expose create, Draft and source/target filtering for open requests. This does not establish host authorization, network availability, or repository permissions. No live review was created. Verify repository identity as well as branch names when resolving existing reviews.

## References

See the [comparison of workflow decisions](research.md#how-the-reference-clients-choose-the-next-action) for the reasoning behind the proposed priorities.

- [GitHub CLI create](https://cli.github.com/manual/gh_pr_create) and [list](https://cli.github.com/manual/gh_pr_list); [GitLab CLI create](https://docs.gitlab.com/cli/mr/create/) and [list](https://docs.gitlab.com/cli/mr/list/).
