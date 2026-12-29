import { Button } from 'antd';
import { useLayoutEffect, useRef, useState } from 'react';
import { fileUrl } from '../../api/client';
import type { WebFileResponse } from '../../api/types';
import './HtmlPreview.css';

// Route suffix and browser policies shared by rendered HTML frames.
const previewPath = '/preview';
const sandbox = 'allow-scripts';
const referrerPolicy = 'no-referrer';

// Builds the rendered document URL from a file grant.
export function buildFilePreviewUrl(token: string): string {
  return `${fileUrl(token)}${previewPath}`;
}

/** Identifies the complete, valid UTF-8 bytes returned by an HTML inspection. */
function sameSource(request: WebFileResponse, current?: WebFileResponse) {
  return (
    current?.preview_kind === 'html' &&
    current.path === request.path &&
    current.text !== undefined &&
    current.text === request.text &&
    current.size === request.size
  );
}

/** A frame navigation freezes its grant, bytes and monitor generation. */
interface FrameLoad {
  /** Advances only when the operator explicitly reloads. */
  id: number;
  /** Inspection whose authorized URL and bytes were requested. */
  source: WebFileResponse;
  /** Last dirty hint before navigation. */
  generation: number;
  /** Initial navigations are not explicit reload attempts. */
  state: 'initial' | 'pending' | 'matched' | 'uncertain';
}

/** Recovery labels for interactive HTML. */
const labels = { refresh: 'Refresh', reload: 'Reload', changed: 'Preview may be out of date.' };

/** Keeps the opaque frame independent of source inspections and grant renewals. */
export function HtmlPreviewFrame({
  file,
  generation,
  stale,
  inspect,
}: {
  /** The current successful source inspection or its retained snapshot. */
  file: WebFileResponse;
  /** Advances for every observed change since this frame was mounted. */
  generation: number;
  /** True while no current source inspection is available. */
  stale: boolean;
  /** Reads the source for explicit refresh and after the iframe signals load. */
  inspect: () => Promise<WebFileResponse | undefined>;
}) {
  const [load, setLoad] = useState<FrameLoad>(() => ({
    id: 0,
    source: file,
    generation,
    state: 'initial',
  }));
  const latest = useRef(generation);
  useLayoutEffect(() => {
    latest.current = generation;
  }, [generation]);
  const warning =
    !sameSource(load.source, file) || load.state === 'pending' || load.state === 'uncertain';

  function settle(state: FrameLoad['state']) {
    setLoad((current) =>
      current.id === load.id && current.state !== 'uncertain' ? { ...current, state } : current,
    );
  }
  function navigate(source: WebFileResponse) {
    setLoad((current) =>
      current.id === load.id
        ? { id: current.id + 1, source, generation: latest.current, state: 'pending' }
        : current,
    );
  }
  async function refresh() {
    const source = await inspect();
    if (source?.preview_kind === 'html') navigate(source);
    else settle('uncertain');
  }
  async function verifyLoad() {
    if (load.state !== 'pending') return;
    // An opaque navigation can signal load even on failure. Pair observed source, not HTTP status.
    const inspected = await inspect();
    settle(
      sameSource(load.source, inspected) && load.generation === latest.current
        ? 'matched'
        : 'uncertain',
    );
  }
  return (
    <>
      <div className="sf-html-preview-actions">
        {warning && <span role="status">{labels.changed}</span>}
        {warning && (
          <Button
            size="small"
            onClick={() => navigate(file)}
            disabled={stale || file.preview_kind !== 'html'}
          >
            {labels.reload}
          </Button>
        )}
        <Button
          className="sf-html-preview-refresh"
          size="small"
          type="text"
          onClick={() => void refresh()}
        >
          {labels.refresh}
        </Button>
      </div>
      <iframe
        key={load.id}
        className="sf-html-preview"
        title={load.source.name}
        src={buildFilePreviewUrl(load.source.token)}
        sandbox={sandbox}
        referrerPolicy={referrerPolicy}
        onLoad={() => void verifyLoad()}
        onError={() => settle('uncertain')}
      />
    </>
  );
}
