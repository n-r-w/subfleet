import { type PointerEvent, useRef, useState } from 'react';
import { unit } from './historyCoordinates';
import type { useStreamScroll } from './useStreamScroll';

// Accessible name of the single history-wide navigation control.
const HISTORY_SCROLL = 'Activity history';

// Pointer capture keeps a thumb drag local until the matching pointer is released.
interface Drag {
  /** Captured pointer identity. */
  pointerId: number;
  /** Original pointer position, to ignore a press without movement. */
  initialY: number;
  /** Offset into the thumb at the moment of capture. */
  grab: number;
  /** Real thumb travel in pixels, including its minimum size. */
  travel: number;
  /** Initial thumb size, held stable until release. */
  share: number;
}

// Previews a drag locally and delegates committed moves to the shared stream navigator.
export function HistoryScrollbar({
  model,
  viewportId,
}: {
  /** Scale and actions for the current stream. */
  model: NonNullable<ReturnType<typeof useStreamScroll>['scrollbar']>;
  /** Associated scrollable region. */
  viewportId: string;
}) {
  const thumb = useRef<HTMLDivElement>(null);
  const drag = useRef<Drag>(undefined);
  const [preview, setPreview] = useState<number>();
  const clear = () => {
    drag.current = undefined;
    setPreview(undefined);
  };
  const relative = (event: PointerEvent<HTMLDivElement>, held: Drag) =>
    unit(
      (event.clientY - event.currentTarget.getBoundingClientRect().top - held.grab) / held.travel,
    );
  const progress = preview ?? model.progress;
  return (
    // The scrollbar itself is the only keyboard stop; the thumb is its visual handle.
    <div
      className="sf-history-scrollbar"
      role="scrollbar"
      aria-label={HISTORY_SCROLL}
      aria-controls={viewportId}
      aria-orientation="vertical"
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round(progress * 100)}
      tabIndex={0}
      data-dragging={preview !== undefined || undefined}
      style={
        {
          '--sf-history-share': `${(drag.current?.share ?? model.share) * 100}%`,
          '--sf-history-top': `${progress * 100}%`,
          '--sf-history-shift': `${-progress * 100}%`,
        } as React.CSSProperties
      }
      onPointerDown={(event) => {
        if (event.button !== 0 || drag.current) return;
        const track = event.currentTarget;
        const bounds = track.getBoundingClientRect();
        if (!bounds.height) return;
        event.preventDefault();
        track.focus({ preventScroll: true });
        const handle = thumb.current;
        if (handle && event.target === handle) {
          const box = handle.getBoundingClientRect();
          const travel = bounds.height - box.height;
          if (travel <= 0) return;
          drag.current = {
            pointerId: event.pointerId,
            initialY: event.clientY,
            grab: event.clientY - box.top,
            travel,
            share: model.share,
          };
          track.setPointerCapture(event.pointerId);
          setPreview(model.progress);
        } else {
          const offset = event.clientY - bounds.top;
          if (offset <= 1) model.jumpTop();
          else if (offset >= bounds.height - 1) model.jumpLatest();
          else model.move(unit(offset / bounds.height) * model.scale);
        }
      }}
      onPointerMove={(event) => {
        const held = drag.current;
        if (held?.pointerId === event.pointerId) setPreview(relative(event, held));
      }}
      onPointerUp={(event) => {
        const held = drag.current;
        if (!held || held.pointerId !== event.pointerId) return;
        clear();
        // Release outside either end commits that exact endpoint, not an approximate seek.
        if (held.initialY === event.clientY) return;
        const next = relative(event, held);
        if (next === 0) model.jumpTop();
        else if (next === 1) model.jumpLatest();
        else model.move(next * (model.range || model.scale));
      }}
      onPointerCancel={(event) => {
        if (drag.current?.pointerId === event.pointerId) clear();
      }}
      onLostPointerCapture={(event) => {
        if (drag.current?.pointerId === event.pointerId) clear();
      }}
      onBlur={clear}
      onKeyDown={(event) => {
        if (event.altKey || event.ctrlKey || event.metaKey) return;
        if (drag.current) {
          if (event.key === 'Escape') {
            event.preventDefault();
            event.stopPropagation();
            clear();
          }
          return;
        }
        switch (event.key) {
          case 'Home':
            model.jumpTop();
            break;
          case 'End':
            model.jumpLatest();
            break;
          case 'ArrowUp':
            model.move(model.start - model.step);
            break;
          case 'ArrowDown':
            model.move(model.start + model.step);
            break;
          case 'PageUp':
            model.move(model.start - model.page);
            break;
          case 'PageDown':
            model.move(model.start + model.page);
            break;
          default:
            return;
        }
        event.preventDefault();
      }}
    >
      <div className="sf-history-scrollbar-thumb" data-testid="history-scroll-thumb" ref={thumb} />
    </div>
  );
}
