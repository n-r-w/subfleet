# Analysis Results: RM72 runtime protective mechanisms

Which restrictions protect the operator's work, and which make a personal daemon harder to use or maintain? This is a decision inventory for the [proposal](proposal.md), not approval to change behavior.

## Scope

Go daemon, Operator API (including Web routes), and Web Workbench at `3ca3e610`. Grouped by the decision a guard makes, not by every validation branch. No runtime changes, migrations, live probes, host data or authentication files. Existing sessions must remain readable and resumable; old configuration, wire shapes and rebuildable indexes need no compatibility layer.

## Key definitions and abbreviations

- **Keep**: retain the behavior for a product requirement or a concrete operational risk.
- **Simplify**: retain the invariant but narrow the mechanism or remove duplicate policy.
- **Remove**: retire the behavior or artifact, not just its UI.
- **PRD**: product requirements document. A recorded requirement establishes current intent, not who first requested it.

## Executive Summary

**Selected target: remove the Antigravity runtime path policy end to end, including both `restricted` fields.** It hides files from review without controlling what Git commits or what the operator can do in the Workbench terminal. Protect the operator's work against accidental damage rather than restrict deliberate access to their own files. Keep checkout identity, safe I/O, destructive-action checks, session ownership and browser isolation.

## Background and Context

[AGENTS.md](../../../../AGENTS.md) defines a single-owner tool and restricts handling of Antigravity authentication material. That rule remains in force. The following product requirements need revision before implementation, specifically where they mandate or inherit runtime provider exclusions:

- [File viewer NRQ.02](../web-monitor-file-viewer/prd.md), [HTML preview NRQ.02](../web-file-viewer-html-preview/prd.md) and [File browser FRQ.03/15, SCN.11](../web-workbench-file-browser/prd.md) explicitly require token protection, including pre-probe checks for browser operations and aliases. The browser also permits deliberate host opens on local and LAN listeners.
- [Project workspace FRQ.08/09, SCN.07](../web-workbench-project-workspace/prd.md), [editing](../web-workbench-file-editing/prd.md) and [live monitoring](../web-workbench-live-workspace-monitoring/prd.md) inherit the policy. [Terminal FRQ.10](../web-workbench-terminal-panel/prd.md) and [Git drafting FRQ.12](../web-workbench-git-operations/prd.md) record delegated decisions. None of these establishes a need for a general registry of independent deniers.

## Method and Data Sources

Static inspection traced producers through callers, TypeSpec, generated OpenAPI and TypeScript, and non-generated UI consumers. Compared PRDs with implementation and synthetic cases, notably `infra/antigravity/auth_paths_test.go`, `infra/hostfile/service_integration_test.go`, `infra/projectdir/review_integration_test.go` and `infra/gitops/gitops_integration_test.go`. Tests illustrate behavior, not authority. Go paths below are relative to `internal/`; UI paths to `web/src/`. No tests executed. This is a mechanism-level review, not a claim about every platform or driver branch.

## Observations

1. `app/service.go:192` injects one production denier. `infra/antigravity/auth_paths.go` combines built-in, environment and active ACP installation roots, normalizes Darwin aliases, selects the longest match and permits selected config, agent and brain entries. An unavailable, relative or unresolvable home installs an unconditional denial function. This applies even to unrelated checkouts. `infra/driver/acp/service.go:49` collects profile overrides on demand.
2. `infra/hostfile/service.go` checks candidates, symlink rewrites and detours before probes. `ErrDenied` also represents non-absolute inputs, excessive hops and `ELOOP`. `infra/projectdir/status.go:118,168,205` excludes tracked paths before status and filters both rename endpoints; **invalid Git names also set `Restricted`**. Even an unchanged excluded index entry can mark status incomplete.
3. `infra/gitops/status.go:141,223` omits rejected rows from the index fingerprint. `infra/gitops/inspect.go:33` computes it and `usecase/gitops/mutations.go:72,115` checks it; `infra/gitops/write.go:218` invokes commit with a message, not a path selection. With an admitted staged edit and a second already-staged excluded edit, the latter can enter the commit unseen. This follows from the command and data flow, not a live reproduction.
4. [TypeSpec](../../../../api/operator/main.tsp) declares required `WebChanges.restricted` and optional `WebFileDecorations.restricted` (2948, 4410). Both appear in [OpenAPI](../../../../api/operator/openapi.yaml) and `api/schema.gen.ts`. Only Changes has a non-generated UI reader. No corresponding persisted session field was found in the repository layer.

5. `usecase/terminal/service.go:161` starts a terminal after launch checks. `infra/ptyterm/service.go:54-57` runs a host shell in the selected directory with the inherited environment. `usecase/terminal/session.go:229` forwards input to the process. The path denier does not mediate shell commands.

## Analysis and Interpretations

### Filesystem policy and its consumers

**Terminal access.** Rejecting a starting directory does not confine a running shell. The policy can prevent incidental exposure in the viewer, but it does not isolate the operator from host files. Extending it to the shell would change the purpose of the terminal.

**Git review.** `components/changes/ChangesPanel.tsx:179,276-280` counts visible staged files and submits the server's index hash. The omission notice does not identify what else will be committed. A blanket `Restricted` veto would also block valid commits when an excluded file is unchanged (observation 2). Remove the filter so the review, stale-index check and commit refer to the same staged set.

**Ownership.** The ACP profile supplies installation paths to a general filesystem service, which makes file browsing, Git, worktrees, monitoring and UI contracts depend on one provider's layout. Removing only the UI notice would leave both that dependency and the incomplete review in place. Keep provider-specific authentication in the provider integration, not in host file access.

| Mechanism and evidence | Decision and practical consequence |
|---|---|
| Installation discovery, `ProtectedPathsProfile`, `ProtectedRoots`, `PathDenier`, `IsDenied` (observation 1) | **Remove** together. Provider configuration should not determine which unrelated files the owner can inspect. Do not retain an empty plugin interface, replacement blacklist or opt-out setting. |
| Hop walker, `inspectHop`, `deniesDetour`, `finishPath` (`infra/hostfile/service.go`) | **Simplify** to standard physical resolution and metadata checks once pre-probe policy is retired. Preserve absolute inputs, physical `link/..` order, non-directory failures and loop errors; do not clean raw paths first. Map invalid paths and I/O failures by cause, not to a policy refusal. |
| Directory picker, host entries, tree/search, mentions, decorations, navigation, checkout discovery, terminal launch and watches (`infra/projectdir/{browser,host_entries,mention_completion,decorations,git_monitor,browser_monitor}.go`, `infra/gitworktree/checkout.go`, `usecase/{webfile/monitor,liveworkspace/resolution_retry}.go`) | **Remove** provider-only skips, marker checks, watch predicates and retry exceptions. They make the same valid directory disappear across unrelated tools. Retain normal ignored-file preferences, unavailable paths, scope and watch limits. |
| Status pre-scan and exclusion pathspecs, staged projections, rename pairs, history, patch, blame and draft filters (`infra/projectdir/{status,diff}.go`, `infra/gitops/{status,history,patch,blame,draft_diff,write}.go`) | **Simplify**: drop provider filtering and policy-only scans; keep parsing, path validity, rename identity, conflict detection and bounded draft context. Fingerprint and review the actual staged set. If a record cannot be represented, report incomplete inspection and refuse a misleading commit, not a clean result. |
| `WebFileDecorations.restricted` (`infra/projectdir/decorations.go`, `usecase/filebrowser/browse.go`, `controller/web/scoped_workspace_reads.go`) | **Remove** independently. It aggregates omissions without identifying an affected row; the UI consumes individual decorations, not this flag. No need for a deprecated field. |
| `review.Status.Restricted` to `WebChanges.restricted`, `components/changes/{CheckoutIdentity,ChangesTree,DiffViewerPage,DiffView}.tsx` | **Remove** once omissions are gone or surfaced as read failures. Today the notice, suppressed clean state and missing-selection checks matter. Keep stale or missing diff handling; never infer clean from partial output. |
| `protected` in `WebReviewProblem` and `WebGitErrorCode`; `protected_path` in browser, file and terminal enums and workspace error mapping (`controller/web/{review,gitops_errors,workspace_errors,files,file_browser,terminal,file_save}.go`) | **Simplify**: retire policy-only codes, not all 403s. Preserve OS `permission_denied`, invalid grant, missing, non-regular, invalid path and stale checkout distinctions. Remove obsolete branches in `api/client.ts`, `components/ui/CheckoutDiagnostic.tsx`, `components/fileviewer/{snapshotAccess.ts,FileViewer.tsx,FileViewerBody.tsx}` and `components/changes/{DiffView.tsx,checkoutView.ts,useCheckoutIdentity.ts}`. Keep actual revocation and unsaved-buffer handling. Regenerate contracts together, not via aliases. |
| `worktree_status_restricted` and `branch_protected` (`infra/gitworktree/{status,status_index,nested}.go`, `usecase/workspace/remove.go`) | **Simplify** only the denier input. A moved parent, invalid record or populated gitlink hidden by index flags can independently prevent proving cleanliness. **Keep** those refusals and default-branch protection; neither is a provider preference. |

### Independent operational boundaries

| Evidence and behavior | Decision and reason |
|---|---|
| `infra/projectdir/{browser,write}.go`, `infra/gitops/service.go:167`, `usecase/checkout/service.go`: rooted project paths, no project symlink traversal, `.git` exclusion, live membership | **Keep**. Project scope excludes Git metadata including linked-worktree marker files. Host browsing is a separate explicit choice, not a project fallback. These are not a host-wide `.git` ban. |
| `infra/hostfile/{service,write}.go`, `usecase/webfile/save.go`: regular-file checks, nonblocking/no-follow open, descriptor recheck, bounded text, expected hash and atomic replacement | **Keep**. A FIFO can hang a request; a changed file or retargeted link can lose edits. Preserve write provenance and conflict reporting independently of denial rules. |
| `usecase/webfile/{grants,service,browser,monitor}.go`: bounded expiring references, explicit opens, origin revocation and checkout revalidation | **Keep**. Grants identify the selected file, its owner and write scope across tabs and nested links. They do not authenticate the local user. Losing a grant is not an OS permission failure. |
| `infra/gitops/{write,remote}.go`, `usecase/gitops/mutations.go`, `usecase/workspace/remove.go`, `infra/gitworktree/nested.go`: literal selections, verified untracked leaves, branch/index checks, lease, managed-root, lock, dirty, nested and merge checks | **Keep**. Concurrent CLI changes and nested repositories are real even for one owner. Avoid deleting unrelated work, overwriting upstream changes or acting on a different checkout. |
| `infra/{fswatch/service,codenav/engine}.go`, `usecase/terminal/{service,session}.go`: watch, parse, cache and terminal limits, detached/exited input refusal | **Keep**. Large trees, stale tabs and long-lived shells consume finite resources or misdirect input. No evidence that broader access requires unbounded work. |
| `controller/http/{service,web_admission}.go`: loopback authority and optional Origin checks, LAN cross-origin protection | **Keep**. A foreign page is not the operator. LAN mode deliberately trusts the network; these checks are not user authentication. |
| `controller/web/{service,files,images}.go`, `markdown/render.ts`, `components/{fileviewer/HtmlPreview,composer/Attachments}.tsx`: CSP, URL/HTML sanitization, script-only opaque sandbox, referrer and download controls, passive blob types | **Keep**. Agent output and opened documents can execute active content. Preserve deliberate isolated HTML rendering without granting the Workbench origin. |
| `utils/externalEditor.ts`, `state/DirtyGuardContext.tsx`, `components/{codeeditor/EditorContextMenu,terminal/TerminalViewport}.tsx`: editor schemes, SSH validation, exit prompts, clipboard capability checks | **Keep**. These control external launches, edit loss and actual browser capabilities. The clipboard's “restricted” label is unrelated to Git. |

### Daemon, agents and stored data

| Evidence and behavior | Decision and reason |
|---|---|
| `config/service.go:116,171`, `config/fields/fields.go:108`: special rejection of `callers`, `strict_callers`, `default_caller` before unknown-key validation | **Remove** the bespoke migration message and branch. The same extra-key map already rejects unknown names, including null entries. Keep strict schema, usable paths, driver compatibility and launch-flag validation. |
| `controller/http/service.go:130` explicitly rejects obsolete `caller` on Operator reads; `controller/mcp/service.go` separately checks bridge transport, headers and selectors | **Simplify** Operator handling by retiring the obsolete-name exception with old clients; a stale filter may then be ignored. Keep malformed query and active `agent` validation. **Keep** the separate [MCP transport contract](../workflows/prd.md) including selector rejection; the marker prevents accidental direct use, not impersonation. |
| `usecase/orchestrator/binding.go`, `usecase/catalog/launch.go`, `usecase/workflow/{activate,read,change}.go`, `usecase/execution/{runtime,checkout}.go`: live launch binding, ownership, grants/depth, revision and resume gates | **Keep**. One operator runs concurrent agents. Stale ownership, double delivery, conflicting runs and resuming in a different checkout are not multi-tenant concerns. |
| `infra/driver/{acp/antigravity/permissions,acp/generic/profile,codex/requests/server_requests,acp/textgen,proc/process_tree}.go`, `usecase/setup/pi/service.go`: noninteractive approvals, unsupported requests, isolated generation, owned descendants and managed files | **Keep**. Do not silently answer user questions, grant unsupported capabilities, run tools during drafting, kill unrelated processes or overwrite manual setup. Provider CLI authentication remains separate from browsing. |
| `infra/driver/pi/submission/redaction.go`, `infra/driver/common/redact.go`: matching MCP HTTP notices lose the entire same-line body; changed errors lose their original unwrap chain, with selected classifications retained | **Simplify**. Preserve known proofs/credential masking and useful non-secret diagnostics at source. Keep suppression for opaque or truncated header dumps, not every ordinary diagnostic. `infra/driver/pi/submission/managed_session_test.go:601` illustrates cookies and arbitrary headers; simply deleting the regex would expose them. Do not reattach secret-bearing causes or add a general secret parser. |
| `usecase/lifecycle/{policy,delete,auto_archive}.go`, `repository/sqlite/{service,migrate}.go`: scope confirmation, fences, drain checks, reversible archive, transactional session storage and version checks | **Keep**. Protect existing conversations, events, identity and resume metadata. An index reset is never a reason to reset the session database or drop its migrations. |
| `usecase/memory/{agent_tools,service,indexer,embedder,hygiene}.go`, `pkg/texthygiene/hygiene.go`: scope limits, excluded roots, generation fences, projection cleanup | **Keep**. Enforce configured access, avoid reintroducing deleted material, and omit transport payloads from derived text without rewriting original history. Title preparation is a separate projection. |
| `infra/memoryhttp/service.go`: redirect refusal, non-replayable POST, timeouts, 16 MiB response and 64 KiB error limits, key masking | **Keep**. Requests carry conversation text to a configured external destination. A direct endpoint and bounded responses are cheaper than redirect policy or unbounded decoding. No demonstrated valid workload needs a larger ceiling. |
| `repository/memorydb/{migrate,service}.go`, migrations 002-005: selective vector deletion, index changes and cursor resets, alongside derived-only `Recreate` | **Simplify** on incompatible schema changes: prefer a current schema and explicit derived rebuild to maintaining old layouts. Retain cheap compatible updates where they avoid re-embedding costs. Do not reset on arbitrary I/O failures or discard session data. |

## Options and Trade-offs

- **OPT.01: Retire runtime provider exclusions** (selected). Removes the cross-cutting dependency and restores consistent operator visibility. Formerly omitted paths become eligible for discovery, preview, edits and draft input, including over trusted LAN. This gives up the specific pre-probe guarantee; it is not equivalent to narrowing the allowlist.
- **OPT.02: Retain the documented guarantee** (rejected). Keep one concrete policy and the necessary pre-probe checks, partial-status reporting and draft exclusions. Remove unused propagation and prevent commits of hidden staged changes. Costs include continued provider coupling and false refusals. A guessed list of token filenames or a final-path-only check is not an equivalent substitute.

## Recommendation

Adopt **OPT.01** without a replacement denier, compatibility switch or blanket commit veto. Revise the conflicting PRDs listed above to distinguish host file access from provider authentication. Preserve the development rule against direct credential handling and the existing session data.

## Action Plan

The target is settled; the PRD revisions and implementation remain separate work. For any later change, use synthetic fixtures for mixed staged sets, invalid names, symlink parents, FIFOs, grant revocation and stale writes. Verify previously stored sessions still open and resume after a derived-only rebuild. No implementation is part of RM72's audit.

## Assumptions

One trusted operator and trusted configured LAN, not a public service. Browser content, external providers and concurrent processes remain distinct operational boundaries. Historical authorship of the restrictions is not established by the repository snapshot.

## Open Questions

None for the audit. QST.01 is resolved in favor of OPT.01.

## References

- [RM72 proposal](proposal.md) and linked PRDs above: investigation boundary and inherited requirements.
- [Checkout control](../web-workbench-unified-checkout-control/prd.md), [worktrees](../web-workbench-worktrees/prd.md), [blame](../web-workbench-git-blame/prd.md): operational scope, destructive actions and invalidation.
- [Workflows](../workflows/prd.md), [ACP](../acp-driver/prd.md), [launch controls](../web-workbench-launch-controls-and-workflow-descriptions/prd.md): ownership, noninteractive behavior and credential handling.
- [Archive/delete](../web-workbench-chat-archive-delete/prd.md), [memory](../session-memory-and-search/prd.md), [title generation](../web-workbench-chat-title-generation/prd.md): durable history versus derived data.
