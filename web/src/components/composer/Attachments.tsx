import {
  CloseOutlined,
  DownloadOutlined,
  ExportOutlined,
  FileImageOutlined,
  LeftOutlined,
  RightOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import { Button, Modal } from 'antd';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { imageUrl } from '../../api/client';
import type { ImageLimits } from '../../api/types';
import type { Attachment } from '../../state/useWorkbench';

// MIME values used to classify local files and label stored images.
const imageMIMEPrefix = 'image/';
const genericBinaryMIME = 'application/octet-stream';

// The file picker offers every image format.
export const imagePickerAccept = 'image/*';

// Local formats allowed to open as a top-level blob document.
const passiveRasterTypes = new Set([
  'image/png',
  'image/jpeg',
  'image/gif',
  'image/webp',
  'image/bmp',
  'image/avif',
  'image/x-icon',
]);

// Attachment action labels and validation messages shared across the tiles and composer.
const downloadLabel = 'Download';
const openInNewTabLabel = 'Open in new tab';
const genericImageLabel = 'Image';
const previewFailedLabel = 'preview failed';
const unavailableImages = 'Images unavailable. Remove images or change the model.';
const emptyFile = 'Remove empty image file.';
const nonImageFile = 'Replace unsupported file. Choose an image.';

// Properties shared by the attachment strip and its tiles.
type Props = {
  // Task owning any stored images.
  task: string;
  // Attachments in message order.
  images: Attachment[];
  // Removes the attachment at the given position, when editable.
  remove?: (index: number) => void;
};

// Extracts the lower-case media type without parameters from a local File.type.
function baseMediaType(type: string) {
  return type.split(';', 1)[0]?.trim().toLowerCase() ?? '';
}

// Rejects empty files and known non-images; an empty or generic MIME label is inconclusive.
function localFileProblem(file: File) {
  if (file.size === 0) return emptyFile;
  const type = baseMediaType(file.type);
  if (type && type !== genericBinaryMIME && !type.startsWith(imageMIMEPrefix)) return nonImageFile;
}

// Labels an attachment by its one-based position in the strip.
function attachmentLabel(index: number) {
  return `Attachment ${index + 1}`;
}

// Extracts a concise display format label from a stored image MIME type.
function mediaLabel(mediaType?: string) {
  const base = mediaType ? baseMediaType(mediaType) : '';
  if (!base.startsWith(imageMIMEPrefix)) return undefined;
  const raw = base.slice(imageMIMEPrefix.length).split('+', 1)[0]?.replace(/^x-/, '') ?? '';
  return raw && raw !== '*' ? raw.toUpperCase() : undefined;
}

// Shows the tile and keeps its remove control independent from the preview trigger.
function Preview({
  task,
  image,
  index,
  remove,
  ready,
  onOpen,
  onReady,
}: Omit<Props, 'images'> & {
  // Local file or stored image shown on this tile.
  image: Attachment;
  // Zero-based position in the attachment strip.
  index: number;
  // Whether this tile has a decoded slide in the viewer.
  ready: boolean;
  // Opens the decoded slide.
  onOpen: (id: string) => void;
  // Registers a decoded URL or removes it from the viewer.
  onReady: (id: string, src: string | undefined) => void;
}) {
  const file = 'file' in image ? image.file : undefined;
  const invalid = !!file && !!localFileProblem(file);
  const [url, setUrl] = useState<string>();
  const [failedSrc, setFailedSrc] = useState<string>();
  useEffect(() => {
    if (!file || invalid) return;
    const localUrl = URL.createObjectURL(file);
    setUrl(localUrl);
    return () => URL.revokeObjectURL(localUrl);
  }, [file, invalid]);
  const src = file ? url : imageUrl(task, image.id);
  useEffect(() => {
    if (!src) return;
    return () => onReady(image.id, undefined);
  }, [image.id, src, onReady]);
  const error = !!src && failedSrc === src;
  const removeLabel = `Remove image ${index + 1}`;
  const label = attachmentLabel(index);
  const storedFormat = 'file' in image ? undefined : mediaLabel(image.media_type);
  const unavailable = file?.name ?? storedFormat ?? genericImageLabel;
  return (
    <div className="sf-preview">
      {src && !error ? (
        <button
          type="button"
          className="sf-preview-trigger"
          aria-label={`Preview ${file?.name ?? label}`}
          disabled={!ready}
          onClick={() => onOpen(image.id)}
        >
          <img
            src={src}
            alt={label}
            title={file?.name}
            onLoad={() => onReady(image.id, src)}
            onError={() => {
              setFailedSrc(src);
              onReady(image.id, undefined);
            }}
          />
        </button>
      ) : (
        <span
          className={
            invalid ? 'sf-preview-unavailable sf-preview-invalid' : 'sf-preview-unavailable'
          }
          title={error ? `${unavailable} · ${previewFailedLabel}` : unavailable}
        >
          {!file && error ? (
            <>
              <span className="sf-preview-meta">
                <FileImageOutlined aria-hidden="true" />
                {storedFormat && <span>{storedFormat}</span>}
              </span>
              <a
                className="sf-action-link"
                href={src}
                download
                aria-label={`${downloadLabel} ${label}`}
              >
                {downloadLabel}
              </a>
            </>
          ) : (
            <>
              {invalid ? (
                <WarningOutlined aria-hidden="true" />
              ) : (
                <FileImageOutlined aria-hidden="true" />
              )}
              <span>{unavailable}</span>
            </>
          )}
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

// Shows attachment tiles and opens decoded images in the lightbox.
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
        const src = urls[image.id];
        if (!src) return [];
        const label = attachmentLabel(index);
        return [
          {
            id: image.id,
            src,
            alt: label,
            title: file?.name ?? label,
            downloadName: file?.name ?? `attachment-${index + 1}`,
            // Stored URLs are sandboxed; local blobs must have a passive raster type.
            canOpenInNewTab: !file || passiveRasterTypes.has(baseMediaType(file.type)),
          },
        ];
      }),
    [images, urls],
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
            ready={!!urls[image.id]}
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
                  aria-label={downloadLabel}
                  title={downloadLabel}
                />
                {current.canOpenInNewTab && (
                  <Button
                    size="small"
                    icon={<ExportOutlined />}
                    href={current.src}
                    target="_blank"
                    rel="noopener noreferrer"
                    aria-label={openInNewTabLabel}
                    title={openInNewTabLabel}
                  />
                )}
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

// Extracts only new uploads, excluding stored attachments retained by ID.
export function uploads(images: Attachment[]) {
  return images.flatMap((part) => ('file' in part ? [part.file] : []));
}

// Explains which published count must be met before submitting.
function countProblem(max: number, scope: 'message' | 'request') {
  return `Remove extra images (maximum ${max} per ${scope}).`;
}

// Edits attachments and validates the message against the selected operation's budget.
export function useImages(
  task: string,
  images: Attachment[],
  update: (next: Attachment[]) => void,
) {
  function problem(limits?: ImageLimits) {
    if (!images.length) return;
    if (!limits) return unavailableImages;
    if (limits.max_per_message !== undefined && images.length > limits.max_per_message)
      return countProblem(limits.max_per_message, 'message');
    if (limits.max_per_request !== undefined && images.length > limits.max_per_request)
      return countProblem(limits.max_per_request, 'request');
    for (const part of images) {
      if (!('file' in part)) continue;
      const issue = localFileProblem(part.file);
      if (issue) return issue;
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
      />
    ),
  };
}
