# Ticket TKT.01: Compact references to conversations and individual memory blocks

RM57 extends [session memory](prd.md) so a person can point an agent to one exact passage without copying its contents or asking the agent to search.

## Key definitions and abbreviations

- Conversation reference: an opaque `mref_…` identifying a managed chat or delegated subagent conversation.
- Block reference: an opaque `mref_…` identifying one block readable by `memory_get` in a settled turn. A turn can contain several blocks of the same kind.

## Problem Statement

A conversation reference does not distinguish an approved answer from an earlier draft or a tool result from the call that produced it. Searching by quotation is ambiguous when text repeats and impractical for long outputs.

## Current State

[Copy reference](../../../operation.md) identifies a conversation. Global Search also copies a citation and snippet. [memory_get](../../../mcp-contract.md#memory_get) reads turns, not a single addressed block. Search already distinguishes blocks by position and kind, but its navigation coordinates are not agent-facing references.

## Target Picture

A person copies a reference beside the intended block and pastes it into a prompt. The agent passes the token unchanged as `memory_get.target_id`, reads just that block and reuses the same token to read surrounding turns, get an overview or search.

## Scope

In scope: conversation references across Web Workbench and MCP, block copying in managed chats and Subagent Detail, exact reads, validation and documentation.

Out of scope: ranges of blocks, browser deep links, snapshots of deleted history, a new MCP tool, legacy decoding and rewriting references embedded in historical text.

## Dependencies and Preconditions

RM49 is implemented. Global Search keeps its conversation citation action. Existing memory availability, project exclusions, caller scope, history retention, text sanitization and error handling for invalid references and access denials apply. Search indexing and embeddings are not prerequisites for an exact read.

## Requirements

### Goals

- Make the intended passage unambiguous and keep tokens short enough to relay intact.
- Preserve the choice between reading one block and exploring its conversation.

### Functional Requirements

- [X] FRQ.01: Issue compact opaque references for both conversations and blocks. Replace the old conversation format everywhere it is issued, including search, recall, session listings and child references. Reject old tokens. Preserve existing conversation operations and independent direct child ID handling.
- [X] FRQ.02: Offer Copy reference for individual readable user, assistant, thinking, tool call, tool output and outcome blocks. Distinguish the call and its output even when displayed together. Keep conversation-level copying available.
- [X] FRQ.03: When starting a `memory_get` read with a block reference as `target_id` and no `from`, `to` or `tail`, return only the addressed block under the normal read policy, including its type, timestamp and original turn number. Do not require parsing the token or searching for text.
- [X] FRQ.04: With `from`, `to` or `tail`, `memory_get` treats a block reference exactly like the containing conversation reference. `memory_sketch`, `memory_scan` and `memory_recall` do the same, preserving each tool's existing scope and filters. Ignore the block position in these operations. No new MCP tool, parameter or separate `conversation_target_id` response field is needed.
- [X] FRQ.04.1: Honor `max_chars`. With the same `target_id` and a continuation `cursor`, resume the original read: stay within the addressed block for an exact read or continue the selected turns for a conversation read.
- [X] FRQ.05: For an otherwise eligible block, keep the Copy reference menu item visible but disabled while its turn is in progress. Enable the same item only once the turn has settled and the block is readable through `memory_get`.

### Non-Functional Requirements

- [X] NRQ.01: Use `mref_` with a versioned binary payload, compact variable-length integers, CRC16 and unpadded URL-safe Base64. Keep the version and block coordinates opaque. No lookup table, history migration or index rebuild. CRC16 detects accidental corruption, not authorization or every possible substitution.
- [X] NRQ.02: A reference to retained settled history must resolve to the same block after more turns, restart, archiving and index rebuild, subject to current access. If the original block is unavailable, an exact read must return an error, never another block or the whole conversation. Compatibility across future changes to history projection is not guaranteed.

## Scenarios

### SCN.01: Select one of several similar blocks

- Requirements: FRQ.02, FRQ.03, FRQ.05.
- Actor: Workbench user and receiving agent.
- Pre-condition: A managed chat or subagent contains repeated text and a tool row with both input and output.
- Trigger: Inspect the block menu during the turn and again after settlement. Copy each supported block kind and pass its token to `memory_get`.
- Required behavior: Copy reference is visible but disabled during the turn, even for an already completed tool call. Once the turn settles and the block is readable, the same item is enabled. Only the selected block is returned.
- Example input and expected output: Copy the output of the second identical call. The result contains that output, not the arguments or the first result.

### SCN.02: Finish a long read and inspect context

- Requirements: FRQ.03, FRQ.04, FRQ.04.1.
- Actor: Receiving agent.
- Pre-condition: A tool output in turn 15 exceeds the read budget.
- Trigger: Read by reference, continue until complete, then request surrounding turns.
- Required behavior: Pages reconstruct only the selected text. A new request with turn selectors uses the same token to read conversation history.
- Example input and expected output: With `max_chars: 100`, continue via `next_cursor` and the same target. Then reuse the block target with `from: 14, to: 16` to read three turns, or `tail: 2` to read the last two turns. Continue a paginated range without reverting to the single block.

### SCN.03: Replace conversation tokens and reject incorrect targets

- Requirements: FRQ.01, NRQ.01, NRQ.02.
- Actor: Workbench user and MCP caller.
- Pre-condition: Existing history and search index, including a delegated conversation.
- Trigger: Copy a conversation citation or use an MCP-issued conversation target. Repeat with an old token, a checksum mismatch, an unsupported version and a valid target outside caller scope.
- Required behavior: New conversation references work immediately with existing conversation tools. Invalid or unauthorized requests return errors without content.
- Example input and expected output: A newly issued child reference opens its history; a legacy `mref_YzpvcmNoLTQy` does not.

### SCN.04: Reuse a saved reference

- Requirements: NRQ.02.
- Actor: Receiving agent.
- Pre-condition: A reference was copied from a settled turn, including a subagent case with multiple entries at one cursor.
- Trigger: Append turns, archive, restart and rebuild the index. Read again, then repeat after removing access.
- Required behavior: The original reference resolves independently of index state while permitted, then fails without returning text.
- Example input and expected output: The second entry at a shared cursor still resolves to that entry, not its neighbor.

### SCN.05: Explore the conversation with the same token

- Requirements: FRQ.04.
- Actor: Receiving agent.
- Pre-condition: The agent has a block reference from a managed chat or subagent conversation.
- Trigger: Use it as `target_id` in `memory_sketch`, `memory_scan` and `memory_recall`.
- Required behavior: Each operation has the same scope as with the corresponding conversation reference. For `memory_recall`, a managed chat includes its subagents; a subagent target selects only that session.
- Example input and expected output: A literal `memory_scan` query matching only an earlier turn finds that turn even though the referenced block does not contain the query.

## Solution

Extend Copy reference and reuse the existing `target_id` across memory tools. Document exact reads, conversation operations with the same token, continuation and intentional invalidation of previously copied references in user and MCP documentation when shipped.

## Constraints and Risks

- MEDIUM: Previously saved prompts can contain unusable links. Users must copy fresh references; old history text stays verbatim.
- HIGH: A position alone can identify both a call and its result. A projection change could also reassign a subagent slot without invalidating the checksum. Validate identity against retained history, not a search hit or current display order alone.

## Assumptions

No additional assumptions. Token length varies with identifier size; the examples discussed are not a fixed length guarantee.

## Open Questions

None.

## References

- [Conversation format](../../../../internal/domain/memory/ref.go): current locator validation.
- [History reads](../../../../internal/usecase/memory/get.go): settled history and continuation.
- [Memory projection](solution.md): block identity, paired results and search navigation.
- [Subagent replay](../../../../internal/pkg/projection/transcript/delegated.go): slot assignment before visibility filtering.
