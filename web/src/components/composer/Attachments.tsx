import {
  CloseOutlined,
  DownloadOutlined,
  ExportOutlined,
  LeftOutlined,
  RightOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import { Button, Modal } from 'antd';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { imageUrl } from '../../api/client';
import type { ImageLimits } from '../../api/types';
import type { Attachment } from '../../state/useWorkbench';

// Image media types are unchanged on upload; these names are for validation copy only.
const formatNames: Readonly<Record<string, string>> = { 'image/png': 'PNG', 'image/jpeg': 'JPEG' };

// A preview's decoded pixel dimensions.
type Dimensions = { width: number; height: number };
type Props = {
  task: string;
  images: Attachment[];
  remove?: (index: number) => void;
  measured?: (id: string, size: Dimensions) => void;
};

// Browsers can preview other formats even when a file claims to be PNG.
async function matchesType(file: File) {
  const signature = file.type === 'image/png' ? [137, 80, 78, 71, 13, 10, 26, 10] : [255, 216, 255];
  const bytes = new Uint8Array(await file.slice(0, signature.length).arrayBuffer());
  return signature.every((v, i) => bytes[i] === v);
}

// Shows the tile and keeps its remove control independent from the preview trigger.
function Preview({
  task,
  image,
  index,
  remove,
  measured,
  onOpen,
  onReady,
}: Omit<Props, 'images'> & {
  image: Attachment;
  index: number;
  onOpen: (id: string) => void;
  onReady: (id: string, src: string | undefined) => void;
}) {
  const file = 'file' in image ? image.file : undefined;
  const [url, setUrl] = useState<string>();
  const [error, setError] = useState(false);
  useEffect(() => {
    if (!file || !['image/png', 'image/jpeg'].includes(file.type)) return;
    let active = true;
    let src: string | undefined;
    void matchesType(file)
      .catch(() => false)
      .then((valid) => {
        if (!active) return;
        if (!valid) {
          setError(true);
          measured?.(image.id, { width: 0, height: 0 });
          return;
        }
        src = URL.createObjectURL(file);
        setUrl(src);
      });
    return () => {
      active = false;
      if (src) URL.revokeObjectURL(src);
    };
  }, [file, image.id, measured]);
  const src = file ? url : imageUrl(task, image.id);
  useEffect(() => {
    onReady(image.id, src && !error ? src : undefined);
    return () => onReady(image.id, undefined);
  }, [image.id, src, error, onReady]);
  const removeLabel = `Remove image ${index + 1}`;
  const unavailable = file?.name ?? 'Image';
  return (
    <div className="sf-preview">
      {src && !error ? (
        <button
          type="button"
          className="sf-preview-trigger"
          aria-label={`Preview ${file?.name ?? `Attachment ${index + 1}`}`}
          onClick={() => onOpen(image.id)}
        >
          <img
            src={src}
            alt={`Attachment ${index + 1}`}
            title={file?.name}
            onLoad={({ currentTarget: el }) => {
              if (file) measured?.(image.id, { width: el.naturalWidth, height: el.naturalHeight });
            }}
            onError={() => {
              setError(true);
              if (file) measured?.(image.id, { width: 0, height: 0 });
            }}
          />
        </button>
      ) : (
        <span
          className="sf-preview-unavailable"
          title={error ? `${unavailable} · preview failed` : unavailable}
        >
          <WarningOutlined aria-hidden="true" />
          <span>{unavailable}</span>
        </span>
      )}
      {remove && (
        <button
          type="button"
          className="sf-preview-remove"
          aria-label={removeLabel}
          title={removeLabel}
          onClick={() => remove(index)}
        >
          <CloseOutlined aria-hidden="true" />
        </button>
      )}
    </div>
  );
}

export function Attachments({ images, ...props }: Props) {
  const [urls, setUrls] = useState<Record<string, string>>({});
  const [activeId, setActiveId] = useState<string | null>(null);
  const handleReady = useCallback((id: string, src: string | undefined) => {
    setUrls((old) => {
      if (src === undefined) {
        if (!(id in old)) return old;
        const next = { ...old };
        delete next[id];
        return next;
      }
      if (old[id] === src) return old;
      return { ...old, [id]: src };
    });
  }, []);
  const viewable = useMemo(
    () =>
      images.flatMap((image, index) => {
        const file = 'file' in image ? image.file : undefined;
        const src = urls[image.id] ?? (file ? undefined : imageUrl(props.task, image.id));
        if (!src) return [];
        return [
          {
            id: image.id,
            src,
            alt: `Attachment ${index + 1}`,
            title: file?.name ?? `Attachment ${index + 1}`,
            downloadName: file?.name ?? `attachment-${index + 1}`,
          },
        ];
      }),
    [images, urls, props.task],
  );
  const activePos = activeId ? viewable.findIndex((item) => item.id === activeId) : -1;
  const current = activePos >= 0 ? viewable[activePos] : undefined;
  const step = useCallback(
    (delta: number) => {
      if (viewable.length < 2 || activePos < 0) return;
      const next = viewable[(activePos + delta + viewable.length) % viewable.length];
      if (next) setActiveId(next.id);
    },
    [viewable, activePos],
  );
  useEffect(() => {
    if (!current || viewable.length < 2) return;
    function onKeyDown(event: KeyboardEvent) {
      if (event.key === 'ArrowLeft') {
        event.preventDefault();
        step(-1);
      } else if (event.key === 'ArrowRight') {
        event.preventDefault();
        step(1);
      }
    }
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [current, viewable.length, step]);
  return images.length ? (
    <>
      <div className="sf-images">
        {images.map((image, index) => (
          <Preview
            key={image.id}
            image={image}
            index={index}
            onOpen={setActiveId}
            onReady={handleReady}
            {...props}
          />
        ))}
      </div>
      <Modal
        open={!!current}
        footer={null}
        closable={false}
        onCancel={() => setActiveId(null)}
        centered
        width="auto"
        className="sf-lightbox-modal"
        destroyOnHidden
        title={
          current && (
            <div className="sf-lightbox-toolbar">
              <span className="sf-lightbox-title">
                {current.title}
                {viewable.length > 1 ? ` (${activePos + 1} / ${viewable.length})` : ''}
              </span>
              <div className="sf-lightbox-actions">
                {viewable.length > 1 && (
                  <>
                    <Button
                      size="small"
                      icon={<LeftOutlined />}
                      aria-label="Previous image"
                      title="Previous image"
                      onClick={() => step(-1)}
                    />
                    <Button
                      size="small"
                      icon={<RightOutlined />}
                      aria-label="Next image"
                      title="Next image"
                      onClick={() => step(1)}
                    />
                  </>
                )}
                <Button
                  size="small"
                  icon={<DownloadOutlined />}
                  href={current.src}
                  download={current.downloadName}
                  aria-label="Download"
                  title="Download"
                />
                <Button
                  size="small"
                  icon={<ExportOutlined />}
                  href={current.src}
                  target="_blank"
                  rel="noopener noreferrer"
                  aria-label="Open in new tab"
                  title="Open in new tab"
                />
                <Button
                  size="small"
                  icon={<CloseOutlined />}
                  aria-label="Close"
                  title="Close"
                  onClick={() => setActiveId(null)}
                />
              </div>
            </div>
          )
        }
      >
        {current && (
          <div className="sf-lightbox-body">
            <img className="sf-lightbox-image" src={current.src} alt={current.alt} />
          </div>
        )}
      </Modal>
    </>
  ) : null;
}

export function uploads(images: Attachment[]) {
  return images.flatMap((part) => ('file' in part ? [part.file] : []));
}

// Measure through the actual preview. A late decode can only report on
// its own immutable attachment, never the item replacing it in the editor.
export function useImages(
  task: string,
  images: Attachment[],
  update: (next: Attachment[]) => void,
) {
  const [sizes, setSizes] = useState<Record<string, Dimensions>>({});
  const measured = useCallback(
    (id: string, size: Dimensions) => setSizes((old) => ({ ...old, [id]: size })),
    [],
  );
  function problem(limits?: ImageLimits) {
    if (!images.length) return;
    if (!limits) return 'Images unavailable. Remove images or change the model.';
    if (images.length > limits.max_count)
      return `Remove extra images (maximum ${limits.max_count}).`;
    let total = 0;
    for (const part of images) {
      const size = 'file' in part ? part.file.size : part.size;
      const type = 'file' in part ? part.file.type : part.media_type;
      if (!limits.media_types.includes(type))
        return `Replace unsupported image. Choose ${limits.media_types.map((type) => formatNames[type] ?? type).join(' or ')}.`;
      if (size > limits.max_bytes) return `Choose an image under ${limits.max_bytes} bytes.`;
      total += size;
      if (total > limits.max_total_bytes)
        return `Remove images to stay within ${limits.max_total_bytes} bytes.`;
      const dimensions = 'file' in part ? sizes[part.id] : part;
      if (!dimensions) return 'Checking image…';
      const pixels = dimensions.width * dimensions.height;
      if (!pixels) return 'Cannot read image. Remove or replace it.';
      if (pixels > limits.max_pixels)
        return `Choose a smaller image (maximum ${limits.max_pixels} pixels).`;
    }
  }
  function attach(files: File[]) {
    update([
      ...images,
      ...files.map((file) => ({ file, id: crypto.getRandomValues(new Uint32Array(4)).join('-') })),
    ]);
  }
  return {
    problem,
    attach,
    previews: (
      <Attachments
        task={task}
        images={images}
        remove={(i) => update(images.filter((_, index) => index !== i))}
        measured={measured}
      />
    ),
  };
}
