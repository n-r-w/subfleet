import { useEffect, useState } from 'react';
import { fileUrl } from '../../api/client';
import './HtmlPreview.css';

// Route suffix, browser policies, and reveal bounds shared by rendered HTML frames.
const previewPath = '/preview';
const sandbox = 'allow-scripts';
const referrerPolicy = 'no-referrer';
const revealFallbackMs = 400;
const readyState = 'true';
const loadingState = 'false';

// Builds the rendered document URL from a file grant.
export function buildFilePreviewUrl(token: string): string {
  return `${fileUrl(token)}${previewPath}`;
}

// Metadata required to load and label the embedded document.
interface HtmlPreviewProps {
  // Grant authorizing the rendered document request.
  token: string;
  // File name used as the accessible iframe title.
  name: string;
}

// Renders the file in an opaque-origin frame that can run its own scripts.
export function HtmlPreviewFrame({ token, name }: HtmlPreviewProps) {
  const [readyToken, setReadyToken] = useState<string | null>(null);
  const ready = readyToken === token;

  // Reveal the frame even if a slow external subresource delays the document load event.
  useEffect(() => {
    if (ready) return;
    const timer = window.setTimeout(() => setReadyToken(token), revealFallbackMs);
    return () => window.clearTimeout(timer);
  }, [ready, token]);

  return (
    <iframe
      key={token}
      className="sf-html-preview"
      data-ready={ready ? readyState : loadingState}
      title={name}
      src={buildFilePreviewUrl(token)}
      sandbox={sandbox}
      referrerPolicy={referrerPolicy}
      onLoad={() => setReadyToken(token)}
    />
  );
}
