import { ApiError } from '../api/client';
import { type MemoryJump, staleMemoryEntry } from './memoryJump';

/** Accepted landing or diagnostic for a specific navigation intent. */
export interface MemoryArrival {
  /** Whether the route's initial window was replaced. */
  centered: boolean;
  /** Exact display anchor from the authoritative around response. */
  resolvedAnchorCursor?: number;
  /** Present on a stale anchor or failed page read. */
  message?: string;
}

/** Routes a search selection to its loaded entry or requests its centered window. */
export async function runMemoryJump(
  target: MemoryJump,
  contains: (jump: MemoryJump) => boolean,
  around: (cursor: number, signal: AbortSignal) => Promise<boolean | number | undefined>,
  signal: AbortSignal,
): Promise<MemoryArrival | undefined> {
  if (signal.aborted) return;
  if (contains(target)) return { centered: false };
  try {
    const landed = await around(target.aroundCursor, signal);
    if (signal.aborted) return;
    if (typeof landed === 'number') return { centered: true, resolvedAnchorCursor: landed };
    if (landed) return { centered: true };
  } catch (error) {
    return {
      centered: false,
      message: error instanceof ApiError && error.status === 404 ? staleMemoryEntry : String(error),
    };
  }
}
