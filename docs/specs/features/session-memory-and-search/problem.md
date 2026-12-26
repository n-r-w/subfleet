# Problem Statement

## Key definitions and abbreviations

See [terms.md](terms.md), the [Subfleet glossary](../../../terms.md), and the [Web Workbench glossary](../web-workbench/terms.md).

- **Session memory**: The searchable, verbatim record of past and current managed chats and their delegated subagent sessions that an agent or operator can consult on demand with exact provenance.
- **Task tree**: A managed chat together with all delegated subagent sessions (including nested delegations) launched during that chat.
- **Workspace history**: All recorded managed chats and delegated subagent sessions belonging to the same logical repository (across its main checkout and linked worktrees) or non-Git directory.
- **Provenance**: Source attribution accompanying a retrieved passage or match (originating conversation, subagent role if applicable, timestamp, content category, and turn coordinates).

## Context

Operators conduct multi-day engineering work in Subfleet's Web Workbench through managed chats and delegated subagents across multiple repositories, branches, and worktrees. Over time, finished chats are archived to keep the active sidebar tidy, and long chats undergo manual or automatic context compaction to stay within model limits. Although Subfleet retains the complete verbatim conversation history of every managed chat and delegated subagent until permanent deletion, neither agents nor operators can search, recall, or inspect that recorded history effectively.

## Observed Problem

- **PRM.01**: Managed orchestrators and delegated subagents cannot consult recorded conversation history on demand, causing repeated investigation, loss of rationale across chats and compactions, and manual context restatement.
  - **PRB.01**: Loss of prior decisions and failed experiments across managed chats. An operator starts a new managed chat in the same repository to extend or modify a subsystem worked on earlier. Because the new chat sees only current workspace files and has no way to recall prior conversations in the same workspace history (including archived chats), the agent re-investigates settled trade-offs, proposes previously rejected approaches, or overlooks constraints discovered in earlier work.
  - **PRB.02**: Loss of verbatim details after context compaction. During a long managed chat, context compaction shrinks the active model window (`RM42`). Although Subfleet retains every earlier turn verbatim, the agent sees only the backend's condensed summary and cannot inspect earlier exact error messages, commands, decisions, or tool outputs from the same conversation when later steps depend on them.
  - **PRB.03**: Opaque subagent investigation details and manual context handoff. When a managed orchestrator delegates research or review to subagents, it receives only each subagent's final summary while intermediate evidence stays buried inside the subagent's transcript. Conversely, a newly started subagent cannot inspect earlier parts of the same task tree even when the operator would grant access, forcing the orchestrator to restate background manually or pass ad-hoc scratch files.
  - **PRB.04**: Difficulty orienting inside long past conversations without a narrow query. An agent locating an earlier multi-day chat (whose title usually reflects only the opening prompt and whose topic drifted across many iterative turns) or a long autonomous subagent run has no bounded way to see what happened across the whole conversation; reading everything exhausts context budget, while checking only the start and end misses major intermediate shifts.
- **PRM.02**: Operators using Web Workbench cannot search conversation transcripts across projects, archives, or full paginated streams, nor jump directly to past passages for inspection or reference.
  - **PRB.05**: No full-text or semantic search across managed chats and archives. An operator wants to find where a bug, architectural decision, or command was discussed in an earlier chat (potentially archived, inside a delegated subagent, or phrased in a different language such as Russian discussions referencing English code and specifications). Sidebar filtering matches only conversation metadata (title, project, branch, workflow), forcing manual trial-and-error browsing across active and archived lists.
  - **PRB.06**: Incomplete search inside open long conversations. While reviewing a long active or archived chat or subagent session in Web Workbench, an operator uses the browser's built-in page find to locate a specific error, symbol, or earlier exchange. Because Web Workbench streams are virtualized and paginated (`RM29`), browser find searches only the currently rendered viewport window and silently misses matches in earlier unloaded pages or pre-compaction turns.
  - **PRB.07**: No operator control or visibility over memory inclusion and retrieval health. Operators working across mixed repositories have no way to opt a sensitive project out of memory indexing, verify whether retrieval is operating at full capability or degraded, or trust that permanently deleting an erroneous or sensitive chat removes it from future recall.

## Affected Audience

- Operators managing multi-session engineering work in Web Workbench across multiple repositories (including mixed Russian and English discussions, documentation, code, and tool logs).
- Managed orchestrators and (when granted access) delegated subagents working on multi-turn or multi-session tasks.

## Evidence

- Current Web Workbench sidebar filtering searches only chat, project, and workflow metadata rather than conversation content; history-wide stream navigation (`RM29`, [web-workbench-stream-scrollbar/prd.md](../web-workbench-stream-scrollbar/prd.md)) explicitly excluded transcript search.
- Manual context compaction (`RM42`, [web-workbench-manual-compaction/problem.md](../web-workbench-manual-compaction/problem.md)) shrinks model context in place while keeping full Subfleet history intact, yet agents have no capability to consult pre-compaction turns.
- Chat lifecycle cleanup ([web-workbench-chat-archive-delete/problem.md](../web-workbench-chat-archive-delete/problem.md)) and planned background auto-archiving (`RM32`, [background-auto-archive/problem.md](../background-auto-archive/problem.md)) move finished conversations out of the active sidebar into Archive while preserving their transcripts, increasing the volume of useful historical knowledge outside immediate view.
- Subfleet's current MCP contract ([docs/mcp-contract.md](../../../mcp-contract.md)) exposes only delegation and workflow operations, with no recall, scan, browse, or transcript-reading capabilities.
- Web Workbench transcripts render virtualized paginated slices (`RM29`), leaving unloaded earlier pages unreachable by native browser page find.

## Impact

- **HIGH (Agent continuity and decision quality)**: New chats, post-compaction turns, and delegated subagents repeatedly lose verbatim project rationale, rejected approaches, and earlier findings, resulting in redundant investigation, regressions against prior agreements, and manual re-briefing overhead.
- **HIGH (Operator review and discovery speed)**: Operators cannot reliably locate past decisions, archived discussions, or earlier occurrences inside long conversations, especially across mixed Russian and English technical history.
- **MEDIUM (Trust and workspace hygiene)**: Without clear opt-out boundaries, truthful deletion semantics, and visible retrieval status, operators cannot safely rely on memory across repositories with differing sensitivity.

## Current State

- Subfleet durably records complete normalized conversation history (user inputs, assistant replies, reasoning, tool invocations, tool outputs, and outcomes) for every managed chat and delegated subagent across active and archived states, grouped by logical workspace and task tree.
- Agents have no way to search, browse, scan, overview, or read past conversations or earlier compacted turns of their own conversation; they rely solely on their active model context and current files on disk.
- Operators can filter sidebar lists by metadata, jump within an already-known conversation via the history scrollbar (`RM29`), and browse the Archive manually, with no transcript search across conversations or across unloaded pages of an open conversation.

## Desired State

- Managed orchestrators (and explicitly permitted delegated subagents) can consult recorded conversation history on demand—pulling verbatim passages with provenance and exchange context across their current conversation, task tree, workspace history (including archived chats), or all workspaces, browsing past conversations, performing exact literal scans, reading bounded turn ranges, and obtaining compact overviews of long conversations—without unsolicited per-turn context injection or lossy write-time summarization.
- Operators in Web Workbench can search conversation transcripts across active chats, archived chats, and subagent sessions (handling both exact terms and cross-lingual Russian and English queries), navigate directly to the matching point in the target conversation, search the complete history of any open chat or subagent session, exclude specific projects from memory, rely on permanent deletion to purge unwanted sessions, and inspect truthful indexing and retrieval health.

## Problem Boundary

Covered:

- Managed chats and all delegated subagent sessions spawned under them, across both active and archived states.
- Cross-session recall scoped to workspace history (spanning a repository's linked worktrees) or across workspaces, intra-task recall (including pre-compaction turns and child subagents), and operator transcript search in Web Workbench.
- Mixed-language technical history (including Russian discussions alongside English code, documentation, and tool outputs).
- Lifecycle alignment with existing `Archive` (kept searchable) and `Delete permanently` (purged from durable history and memory), plus per-project exclusion.

Excluded:

- External standalone CLI sessions launched outside Web Workbench (obsolete mode whose primary conversation is not recorded by Subfleet).
- Proactive per-turn memory injection into model prompts or mutable LLM-distilled knowledge graphs that overwrite raw conversation records.
- Cloud dataset publishing, multi-user team sharing, or external secret-scrubbing pipelines (Subfleet is a single-owner local tool).
- Redefining `Archive` or turning `Delete permanently` into a hidden soft-delete state.

## Assumptions

- **ASM.01**: Most cross-session recall needs belong to the current workspace history (including linked worktrees of the same repository) or the current task tree, making workspace-scoped and task-scoped recall the primary everyday defaults.
- **ASM.02**: Operators use `Archive` (and planned `RM32` auto-archiving) for finished work that should remain discoverable, and reserve `Delete permanently` for unwanted, erroneous, or sensitive conversations that should never resurface in memory.
- **ASM.03**: Real Subfleet usage mixes Russian conversational prompts with English code, documentation, and tool outputs, so retrieval must bridge both exact technical strings and cross-lingual phrasing.

## Open Questions

No open questions.
