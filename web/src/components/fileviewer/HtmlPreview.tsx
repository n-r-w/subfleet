import { fileUrl } from '../../api/client';
import './HtmlPreview.css';

// Route suffix and browser policies shared by rendered HTML frames.
const previewPath = '/preview';
const sandbox = 'allow-scripts';
const referrerPolicy = 'no-referrer';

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
  return (
    <iframe
      key={token}
      className="sf-html-preview"
      title={name}
      src={buildFilePreviewUrl(token)}
      sandbox={sandbox}
      referrerPolicy={referrerPolicy}
    />
  );
}
