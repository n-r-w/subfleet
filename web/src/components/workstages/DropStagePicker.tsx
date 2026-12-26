import { useLayoutEffect, useRef } from 'react';
import { createPortal } from 'react-dom';
import type { WorkStage } from '../../api/types';
import { usePopconfirmEscape } from '../ui/usePopconfirmEscape';
import { STAGE_SEARCH_AUTOFOCUS_THRESHOLD, StagePickerList } from './StagePickerPopover';

/** Pointer coordinates in the same viewport space as a fixed popover. */
export interface DropPoint {
  /** Distance from the viewport's left edge. */
  x: number;
  /** Distance from the viewport's top edge. */
  y: number;
}

/** Keeps the entire picker on screen, even for drops near a viewport edge. */
function positionPicker(node: HTMLElement, { x, y }: DropPoint) {
  const gap = 8;
  const { width, height } = node.getBoundingClientRect();
  node.style.left = `${Math.max(gap, Math.min(x, window.innerWidth - width - gap))}px`;
  node.style.top = `${Math.max(gap, Math.min(y, window.innerHeight - height - gap))}px`;
}

/** Category-local picker that never occupies space in the source or target cell. */
export function DropStagePicker({
  point,
  stages,
  label,
  onSelect,
  onDismiss,
}: {
  /** Drop point, or the target cell's edge if no pointer coordinates are available. */
  point: DropPoint;
  /** Only the target category's currently available stages. */
  stages: readonly WorkStage[];
  /** Accessible name of the target category. */
  label: string;
  /** Commits the selected stage. */
  onSelect: (id: string) => void;
  /** Cancels without a write. */
  onDismiss: () => void;
}) {
  const picker = useRef<HTMLDivElement>(null);
  usePopconfirmEscape(true, onDismiss);

  useLayoutEffect(() => {
    const node = picker.current;
    if (!node) return;
    function reposition() {
      if (node) positionPicker(node, point);
    }
    reposition();
    window.addEventListener('resize', reposition);
    return () => window.removeEventListener('resize', reposition);
  }, [point]);

  useLayoutEffect(() => {
    function closeOutside(event: PointerEvent) {
      if (event.target instanceof Node && !picker.current?.contains(event.target)) onDismiss();
    }
    document.addEventListener('pointerdown', closeOutside);
    return () => document.removeEventListener('pointerdown', closeOutside);
  }, [onDismiss]);

  return createPortal(
    <div role="dialog" aria-label={label} ref={picker} className="sf-drop-stage-picker">
      <StagePickerList
        stages={stages}
        searchable={stages.length > STAGE_SEARCH_AUTOFOCUS_THRESHOLD}
        groupByCategory={false}
        onDismiss={onDismiss}
        onSelect={(id) => {
          if (id !== undefined) onSelect(id);
        }}
      />
    </div>,
    document.body,
  );
}
