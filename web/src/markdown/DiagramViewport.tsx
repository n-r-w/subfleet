import { CompressOutlined, ZoomInOutlined, ZoomOutOutlined } from '@ant-design/icons';
import {
  type ReactNode,
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useRef,
  useState,
} from 'react';
import { IconButton } from '../components/ui/ViewHeader';

// Magnification is relative to the image fitted inside the viewport, not its intrinsic SVG size.
const buttonFactor = 1.2;
const maxScale = 16;
const zoomIn = 'Zoom in';
const zoomOut = 'Zoom out';
const fit = 'Fit to window';

// The parent owns rendering, copy actions and recovery from invalid SVG images.
interface DiagramViewportProps {
  /** Inert SVG image URL. */
  url: string;
  /** Accessible image description. */
  title: string;
  /** Existing action for copying the diagram source. */
  children: ReactNode;
  /** Restore the source view if the browser cannot decode the image. */
  onError: () => void;
}

// Keeps a point on the diagram under the cursor or the center while the image changes size.
export function DiagramViewport({ url, title, children, onError }: DiagramViewportProps) {
  const viewport = useRef<HTMLDivElement>(null);
  const image = useRef<HTMLImageElement>(null);
  const [aspect, setAspect] = useState(1);
  const [scale, setScale] = useState(1);
  const [drag, setDrag] = useState<{ id: number; x: number; y: number }>();
  const anchor = useRef<{ x: number; y: number; u: number; v: number } | null>(null);

  function zoom(factor: number, cursor?: WheelEvent) {
    const area = viewport.current;
    const rect = image.current?.getBoundingClientRect();
    if (!area || !rect) return;
    if (rect.width && rect.height) {
      const bounds = area.getBoundingClientRect();
      const x = cursor?.clientX ?? bounds.left + area.clientWidth / 2;
      const y = cursor?.clientY ?? bounds.top + area.clientHeight / 2;
      anchor.current = { x, y, u: (x - rect.left) / rect.width, v: (y - rect.top) / rect.height };
    }
    setScale((value) => Math.min(maxScale, Math.max(1, value * factor)));
  }

  useLayoutEffect(() => {
    const area = viewport.current;
    const rect = image.current?.getBoundingClientRect();
    const point = anchor.current;
    anchor.current = null;
    if (!area || !rect || !point || scale === 1) return;
    // Native scroll bounds clamp the anchor on axes that still fit without scrolling.
    area.scrollLeft += rect.left + rect.width * point.u - point.x;
    area.scrollTop += rect.top + rect.height * point.v - point.y;
  }, [scale]);

  const onWheel = useEffectEvent((event: WheelEvent) => {
    if (!event.deltaY) return;
    event.preventDefault();
    // Normalize pixel, line and page deltas; small trackpad motions stay proportional.
    const unit = event.deltaMode === 1 ? 16 : event.deltaMode === 2 ? 100 : 1;
    const delta = Math.min(120, Math.max(-120, event.deltaY * unit));
    zoom(Math.exp(-delta / 1000), event);
  });
  useEffect(() => {
    // React's delegated wheel listener is passive and cannot prevent page scroll.
    const area = viewport.current;
    const wheel = (event: WheelEvent) => onWheel(event);
    area?.addEventListener('wheel', wheel, { passive: false });
    return () => area?.removeEventListener('wheel', wheel);
  }, []);

  return (
    <>
      <div className="sf-md-diagram-tools">
        <IconButton
          label={zoomOut}
          icon={<ZoomOutOutlined />}
          disabled={scale === 1}
          onClick={() => zoom(1 / buttonFactor)}
        />
        <output>{Math.round(scale * 100)}%</output>
        <IconButton
          label={zoomIn}
          icon={<ZoomInOutlined />}
          disabled={scale === maxScale}
          onClick={() => zoom(buttonFactor)}
        />
        <IconButton
          label={fit}
          icon={<CompressOutlined />}
          disabled={scale === 1}
          onClick={() => setScale(1)}
        />
        {children}
      </div>
      <div
        ref={viewport}
        className="sf-md-diagram-scroll"
        data-zoomed={scale > 1}
        data-dragging={!!drag}
        onPointerDown={(event) => {
          if (scale === 1 || event.button !== 0 || event.pointerType === 'touch') return;
          const area = event.currentTarget;
          area.setPointerCapture(event.pointerId);
          setDrag({
            id: event.pointerId,
            x: event.clientX + area.scrollLeft,
            y: event.clientY + area.scrollTop,
          });
        }}
        onPointerMove={(event) => {
          if (drag?.id !== event.pointerId) return;
          event.currentTarget.scrollLeft = drag.x - event.clientX;
          event.currentTarget.scrollTop = drag.y - event.clientY;
        }}
        onPointerUp={() => setDrag(undefined)}
        onLostPointerCapture={() => setDrag(undefined)}
      >
        <img
          ref={image}
          src={url}
          alt={title}
          draggable={false}
          style={{ width: `min(${scale * 100}cqw, ${scale * aspect * 100}cqh)` }}
          onLoad={({ currentTarget }) =>
            setAspect(currentTarget.naturalWidth / currentTarget.naturalHeight)
          }
          onError={onError}
        />
      </div>
    </>
  );
}
