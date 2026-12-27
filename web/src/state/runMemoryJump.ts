import { ApiError } from '../api/client';
import { type MemoryJump, staleMemoryEntry } from './memoryJump';

/** Accepted landing or diagnostic for a specific navigation intent. */
export interface MemoryArrival {
  /** Whether the route's initial window was replaced. */
  centered: boolean;
  /** Present on a stale anchor or failed page read. */
  message?: string;
}

/** Routes a search selection to its loaded entry or requests its centered window. */
export async function runMemoryJump(
  target: MemoryJump,
  contains: (jump: MemoryJump) => boolean,
  around: (cursor: number, signal: AbortSignal) => Promise<boolean | undefined>,
  signal: AbortSignal,
): Promise<MemoryArrival | undefined> {
  if (signal.aborted) return;
  if (contains(target)) return { centered: false };
  try {
    if (await around(target.aroundCursor, signal)) return { centered: true };
  } catch (error) {
    return {
      centered: false,
      message: error instanceof ApiError && error.status === 404 ? staleMemoryEntry : String(error),
    };
  }
}
