import { type FileDiffMetadata, getSingularPatch, splitWithNewlines } from '@pierre/diffs';
import { Spin } from 'antd';
import { lazy, Suspense, useLayoutEffect, useRef, useState } from 'react';
import type { Diff, DiffContentSection, DiffContents } from '../../api/types';
import type { DiffSelection } from '../../state/diffRoute';
import type { ThemeMode } from '../../state/theme';
import { Problem } from './useCheckout';

/** Loads the interactive renderer independently so its failure leaves navigation usable. */
const FileDiff = lazy(() =>
  import('@pierre/diffs/react').then((module) => ({ default: module.FileDiff })),
);

/** Explains why the original patch remains unexpanded. */
const mismatchedContent = 'File contents no longer match the patch. Refresh the diff to try again.';

/** Shadow-root styles align the dark canvas and make horizontal scroll affordances persistent. */
const rendererCSS = `
  :host {
    --diffs-dark-bg: var(--sf-bg);
    --diffs-scrollbar-gutter-override: 7px;
    --sf-diff-scroll-thumb: color-mix(in srgb, var(--sf-text-muted) 72%, var(--sf-bg));
    --sf-diff-scroll-track: color-mix(in srgb, var(--sf-text-muted) 15%, var(--sf-bg));
  }
  /* Chromium suppresses its scrollbar pseudo-elements when scrollbar-width is not auto. */
  @supports (-moz-appearance: none) {
    [data-overflow="scroll"] > [data-code] {
      scrollbar-width: thin;
      scrollbar-color: var(--sf-diff-scroll-thumb) var(--sf-diff-scroll-track);
    }
  }
  [data-overflow="scroll"] > [data-code]::-webkit-scrollbar { height: 7px; }
  [data-overflow="scroll"] > [data-code]::-webkit-scrollbar-track { background: var(--sf-diff-scroll-track); }
  [data-overflow="scroll"] > [data-code]::-webkit-scrollbar-thumb {
    background: var(--sf-diff-scroll-thumb);
    border: 0;
    border-radius: 4px;
  }
`;

/** A parsed patch must not reveal gaps that differ or consume the wrong rows. */
function compatibleContents(metadata: FileDiffMetadata, oldContent: string, newContent: string) {
  // The library's hydration wrapper only special-cases empty text before splitting.
  const oldLines = oldContent ? splitWithNewlines(oldContent) : [];
  const newLines = newContent ? splitWithNewlines(newContent) : [];
  let oldEnd = 0;
  let newEnd = 0;
  // Matching gap lengths do not prove hidden text is unchanged (for example, Git ident filters).
  const gapMatches = (oldStart: number, newStart: number) => {
    const count = oldStart - oldEnd;
    if (count < 0 || count !== newStart - newEnd) return false;
    for (let offset = 0; offset < count; offset++) {
      if (oldLines[oldEnd + offset] !== newLines[newEnd + offset]) return false;
    }
    return true;
  };
  for (const hunk of metadata.hunks) {
    // Zero-length hunk sides identify the boundary *after* the numbered line.
    const oldStart = hunk.deletionStart - (hunk.deletionCount ? 1 : 0);
    const newStart = hunk.additionStart - (hunk.additionCount ? 1 : 0);
    if (!gapMatches(oldStart, newStart)) return false;
    oldEnd = oldStart + hunk.deletionCount;
    newEnd = newStart + hunk.additionCount;
    if (oldEnd > oldLines.length || newEnd > newLines.length) return false;
    for (let i = 0; i < hunk.deletionCount; i++) {
      if (metadata.deletionLines[hunk.deletionLineIndex + i] !== oldLines[oldStart + i])
        return false;
    }
    for (let i = 0; i < hunk.additionCount; i++) {
      if (metadata.additionLines[hunk.additionLineIndex + i] !== newLines[newStart + i])
        return false;
    }
  }
  return gapMatches(oldLines.length, newLines.length);
}

/** A visible section and the layer used to retrieve its full contents. */
interface PatchSection {
  /** Concrete transport section. */ section: DiffContentSection;
  /** Unified patch text. */ patch: string;
  /** Distinguishes two sections of the same selected file. */ title?: string;
  /** Renderer metadata; unparseable patches remain on the plain-text fallback. */ metadata?: FileDiffMetadata;
  /** Whether the renderer supports full content for this section. */ expandable: boolean;
}

/** Parses a section once while keeping Git type changes on the plain patch fallback. */
function patchSection(
  section: DiffContentSection,
  patch: string,
  typeChange: boolean,
  title?: string,
): PatchSection {
  let metadata: FileDiffMetadata | undefined;
  if (!typeChange && patch.includes('\n@@ ')) {
    try {
      metadata = getSingularPatch(patch);
    } catch {
      // A malformed patch still has a readable plain-text representation.
    }
  }
  return {
    section,
    patch,
    title,
    metadata,
    expandable: metadata?.type === 'change' || metadata?.type === 'rename-changed',
  };
}

/** Maps wire patch sections in their presentation order. */
export function patchSections(diff: Diff, layer: DiffSelection['layer']): PatchSection[] {
  const both = layer === 'local' && !!diff.index && !!diff.worktree;
  const parts: PatchSection[] = [];
  if ((layer === 'local' || layer === 'staged') && diff.index) {
    parts.push(
      patchSection(
        'staged',
        diff.index,
        diff.file.index.status === 'T',
        both ? 'Staged' : undefined,
      ),
    );
  }
  if ((layer === 'local' || layer === 'unstaged') && diff.worktree) {
    parts.push(
      patchSection(
        'unstaged',
        diff.worktree,
        diff.file.worktree.status === 'T',
        both ? (diff.file.worktree.status === '?' ? 'Untracked' : 'Unstaged') : undefined,
      ),
    );
  }
  if ((layer === 'committed' || layer === 'commit') && diff.committed) {
    parts.push(patchSection(layer, diff.committed, diff.committed_layer?.status === 'T'));
  }
  return parts;
}

/** Renderer options shared by sections of one patch. */
interface PatchOptions {
  /** Workbench theme. */ theme: ThemeMode;
  /** Effective layout, including automatic narrow fallback. */ style: 'split' | 'unified';
  /** Preference for long lines. */ overflow: 'wrap' | 'scroll';
  /** Lets the renderer fetch before/after text only on demand. */ read?: (
    section: DiffContentSection,
    signal: AbortSignal,
  ) => Promise<DiffContents>;
  /** Provides the file name fallback for missing content labels. */ path: string;
  /** Disables hydration and shows the reason for this section's failed read. */ failure?: Error;
  /** Whether the file-wide toggle requests full context. */ expandAll: boolean;
  /** Revision of the last file-wide collapse, which clears prior separator expansions. */ collapse: number;
  /** Accounts for the start or end of one section's initial hydration. */ onHydrationChange: (
    delta: 1 | -1,
  ) => void;
  /** Reports a section failure to the owner of the file-wide toggle. */ onFailure: (
    section: DiffContentSection,
    reason: unknown,
  ) => void;
}

/** Owns one section's contents read; the renderer alone hydrates its metadata. */
export function PatchPart({
  part,
  theme,
  style,
  overflow,
  read,
  path,
  failure,
  expandAll,
  collapse,
  onHydrationChange,
  onFailure,
}: PatchOptions & {
  /** Patch section to render. */ part: PatchSection;
}) {
  const { patch, section, metadata, expandable } = part;
  const [collapseKey, setCollapseKey] = useState(collapse);
  useLayoutEffect(() => {
    // Hydrated metadata survives the remount, but the renderer's incremental map does not.
    if (metadata && !metadata.isPartial) setCollapseKey(collapse);
  }, [collapse, metadata]);
  const inFlight = useRef<AbortController | null>(null);
  const latest = useRef(read);
  useLayoutEffect(() => {
    latest.current = read;
  }, [read]);
  const enabled = !!read;
  useLayoutEffect(() => {
    if (!enabled) inFlight.current?.abort();
    return () => inFlight.current?.abort();
  }, [enabled]);
  const loadDiffFiles =
    read && expandable && !failure
      ? async (fileDiff: FileDiffMetadata) => {
          const controller = new AbortController();
          inFlight.current = controller;
          const settle = () => {
            if (inFlight.current !== controller) return;
            inFlight.current = null;
            onHydrationChange(-1);
          };
          onHydrationChange(1);
          controller.signal.addEventListener('abort', settle, { once: true });
          try {
            const contents = await read(section, controller.signal);
            if (controller.signal.aborted || !latest.current)
              throw new DOMException('Diff changed', 'AbortError');
            if (
              contents.preview !== 'text' ||
              contents.old_content === undefined ||
              contents.new_content === undefined
            )
              throw Error(contents.diagnostic || 'Full file contents are unavailable.');
            if (!compatibleContents(fileDiff, contents.old_content, contents.new_content))
              throw Error(mismatchedContent);
            return {
              oldFile: { name: contents.old_name ?? path, contents: contents.old_content },
              newFile: { name: contents.new_name ?? path, contents: contents.new_content },
            };
          } catch (reason) {
            if (!controller.signal.aborted) onFailure(section, reason);
            throw reason;
          } finally {
            settle();
          }
        }
      : undefined;
  return (
    <section>
      {part.title && <h4>{part.title}</h4>}
      {failure && <Problem error={failure} />}
      {metadata ? (
        <Suspense fallback={<Spin />}>
          <FileDiff
            key={collapseKey}
            fileDiff={metadata}
            options={{
              themeType: theme,
              diffStyle: style,
              overflow,
              preferredHighlighter: 'shiki-js',
              disableFileHeader: true,
              expandUnchanged: enabled && expandable && expandAll && !failure,
              loadDiffFiles,
              unsafeCSS: rendererCSS,
            }}
          />
        </Suspense>
      ) : (
        <pre className="sf-plain-text">{patch}</pre>
      )}
    </section>
  );
}
