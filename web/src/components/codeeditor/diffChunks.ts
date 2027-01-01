/** Classification of a changed diff chunk for overview markers and tooltips. */
export type DiffChunkKind = 'add' | 'del' | 'mod';

/** Visual geometry and line span of one changed chunk inside a single CodeDiffSurface. */
export interface DiffChunkMetric {
  /** Independent text extents in Split, excluding alignment spacers. */
  splitRanges?: readonly {
    /** Original or modified document lane. */
    kind: 'add' | 'del';
    /** First changed line's top in scroll content coordinates. */
    top: number;
    /** Bottom edge of the last changed line. */
    bottom: number;
  }[];
  /** Whether the chunk adds lines, deletes lines, or modifies existing lines. */
  kind: DiffChunkKind;
  /** 1-based start line on the representative side (new side for add/mod, old side for del). */
  startLine: number;
  /** 1-based inclusive end line on the representative side. */
  endLine: number;
  /** Vertical offset in CSS pixels from the top of the CodeDiffSurface container. */
  top: number;
  /** Visual height in CSS pixels inside the CodeDiffSurface container. */
  height: number;
}

/** Classifies a chunk from whether its baseline (A) and target (B) sides contain lines. */
export function classifyDiffChunk(hasDeleted: boolean, hasAdded: boolean): DiffChunkKind {
  if (hasDeleted && hasAdded) return 'mod';
  return hasDeleted ? 'del' : 'add';
}
