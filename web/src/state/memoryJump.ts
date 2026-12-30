import type { WebConversationFindMatch } from '../api/types';

/** A durable anchor, a display slot, and a unique request token are separate coordinates. */
export interface MemoryJump {
  /** Durable cursor sent to the server. */
  aroundCursor: number;
  /** Server-resolved display anchor when the requested fact is inside a fold. */
  resolvedAnchorCursor?: number;
  /** Display slot for delegated rows that share a cursor. */
  anchorSlot: number;
  /** Opens the target tool body when landed. */
  expandTool: boolean;
  /** Distinguishes repeated selections of the same entry. */
  token: number;
  /** Literal find text, absent for transient global-search jumps. */
  findQuery?: string;
}

/** Creates a fresh transcript jump from either search endpoint. */
export function memoryJump(
  match: WebConversationFindMatch,
  token: number,
  findQuery?: string,
): MemoryJump {
  return {
    aroundCursor: match.anchor_cursor,
    anchorSlot: match.anchor_slot,
    expandTool: match.block_kind === 'tool_call' || match.block_kind === 'tool_output',
    token,
    findQuery,
  };
}

/** A fallback notice never suggests that the neighboring row was the result. */
export const staleMemoryEntry = 'This entry is no longer available in the conversation.';
