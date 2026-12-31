import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { render, screen } from '@testing-library/react';
import { App, ConfigProvider } from 'antd';
import { MemoryRouter } from 'react-router';
import { vi } from 'vitest';
import type { WebFileBlameResponse, WebFileResponse } from '../../api/types';
import { LiveWorkspaceProvider, type useLiveWorkspace } from '../../state/useLiveWorkspace';
import { FindShortcutProvider } from '../find/FindShortcutContext';
import { FileViewer } from './FileViewer';

/** A readable inspection before any Git requests complete. */
export const file: WebFileResponse = {
  token: 'file',
  path: '/repo/file.ts',
  name: 'file.ts',
  preview_kind: 'text',
  size: 12,
  text: 'const x = 1;',
  content_hash: 'first',
  media_type: 'text/plain',
  origin: { kind: 'task', id: 'task' },
};

/** A matching single-line attribution. */
export const attribution: WebFileBlameResponse = {
  content_hash: 'first',
  line_count: 1,
  commits: [],
  blocks: [{ start_line: 1, end_line: 1 }],
};

/** A one-line result that identifies which HEAD supplied the attribution. */
export function committedAttribution(author: string): WebFileBlameResponse {
  const oid = author.charCodeAt(0).toString(16).repeat(20);
  return {
    ...attribution,
    commits: [
      {
        oid,
        short_oid: oid.slice(0, 7),
        author,
        subject: 'Edit source',
        authored_at: '2025-11-14T16:42:00Z',
      },
    ],
    blocks: [{ start_line: 1, end_line: 1, commit_oid: oid }],
  };
}

/** Opens a granted source through the real request and viewer lifecycle. */
export function openViewer(monitor?: ReturnType<typeof useLiveWorkspace>) {
  const client = new QueryClient({ defaultOptions: { queries: { retryDelay: 0 } } });
  render(
    <ConfigProvider theme={{ token: { motion: false } }}>
      <QueryClientProvider client={client}>
        <MemoryRouter>
          <App>
            <FindShortcutProvider>
              <LiveWorkspaceProvider.Provider value={monitor ?? null}>
                <FileViewer
                  token={file.token}
                  presentation="embedded"
                  positions={new Map()}
                  gitFilesTarget={monitor ? { kind: 'task', taskId: 'task' } : undefined}
                  registeredBase="/repo"
                  onNavigateFile={() => {}}
                />
              </LiveWorkspaceProvider.Provider>
            </FindShortcutProvider>
          </App>
        </MemoryRouter>
      </QueryClientProvider>
    </ConfigProvider>,
  );
}

/** Finds the dedicated attribution toggle. */
export const toggle = () => screen.findByRole('button', { name: 'Git blame' });

/** Handles the two inspection-independent Git routes without mocking query behavior. */
export function fileRequests(
  status: () => Response | Promise<Response>,
  blame: () => Response | Promise<Response>,
  inspection: () => Response | Promise<Response> = () => Response.json(file),
) {
  const request = vi.fn(async (url: string, _init?: RequestInit) => {
    if (url.endsWith('/monitor/demand')) return Response.json({});
    if (url.endsWith('/blame/status')) return status();
    if (url.endsWith('/blame')) return blame();
    if (url.endsWith('/files/file')) return inspection();
    throw new Error(`Unexpected request: ${url}`);
  });
  vi.stubGlobal('fetch', request);
  return request;
}

/** Defers one response so tests can inspect its pending UI. */
export function pendingResponse() {
  let resolve!: (value: Response) => void;
  const promise = new Promise<Response>((complete) => {
    resolve = complete;
  });
  return { promise, resolve };
}
