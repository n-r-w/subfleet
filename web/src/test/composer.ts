import { act, fireEvent, screen } from '@testing-library/react';
import { vi } from 'vitest';
import type { MentionItem, Mentions } from '../api/types';
import { StubEventSource } from './shell';
import { ready } from './workbench';

// PNG recorded in managed queue responses.
export const image = { id: 'a/b', size: 50, width: 10, height: 20, media_type: 'image/png' };

// Editable queued message with a saved image.
export const item = { id: 5, revision: 7, text: 'Review', images: [image] };

// Upload limits advertised by the managed session.
export const limits = {
  max_count: 2,
  max_bytes: 1024,
  max_total_bytes: 1536,
  max_pixels: 1000,
  media_types: ['image/png'],
};

// Managed controls with queued messages, models and commands.
export const controls = {
  queue: [item, { ...item, id: 6, text: 'Later', images: [] }],
  can_queue: true,
  compact: false,
  can_compact: false,
  can_resume: false,
  steer: true,
  can_steer: true,
  paused: false,
  queue_revision: 9,
  settings_revision: 3,
  capability_revision: 4,
  models: [{ model: 'Vision', thinking: ['low', 'high'] }],
  effective: { model: 'Vision', thinking: 'low' },
  commands: [
    { name: '/explain', description: '', kind: 'standalone' as const, source: 'reviewer' },
    { name: '/new', description: '', kind: 'standalone' as const, source: 'bad' },
  ],
  images: limits,
};

// Host limits available before a session reports capabilities.
const hostImages = {
  max_count: 4,
  max_bytes: 5 * 1024 * 1024,
  max_total_bytes: 12 * 1024 * 1024,
  max_pixels: 24_000_000,
  media_types: ['image/png', 'image/jpeg'],
};

// Starting chat before native controls are ready.
export const starting = {
  ...ready,
  status: 'starting',
  can_send: false,
  controls: {
    ...controls,
    can_select_workflow: false,
    queue: [],
    can_queue: false,
    steer: false,
    can_steer: false,
    capability_revision: 0,
    models: [],
    effective: undefined,
    commands: [],
    images: hostImages,
  },
};

// Working chat with queue and steer controls.
export const working = { ...ready, status: 'working', can_send: false, attempt_id: 11, controls };

// Paste a PNG and let the preview report its dimensions as it would in the browser.
export async function pasteScreenshot(
  field: HTMLElement,
  scope: Pick<typeof screen, 'findByRole'> = screen,
  index = 1,
) {
  // jsdom cannot give its Blob bytes to the native object URL implementation.
  vi.stubGlobal(
    'URL',
    class extends URL {
      static createObjectURL() {
        return 'blob:screenshot';
      }
    },
  );
  const file = new File([Uint8Array.of(137, 80, 78, 71, 13, 10, 26, 10)], 'shot.png', {
    type: 'image/png',
  });
  fireEvent.paste(field, { clipboardData: { files: [file] } });
  const preview = await scope.findByRole('img', { name: `Attachment ${index}` });
  Object.defineProperties(preview, { naturalWidth: { value: 10 }, naturalHeight: { value: 10 } });
  fireEvent.load(preview);
}

// Returns a structured suggestion envelope anchored to the fixture's registered directory.
export function mentionResults(items: MentionItem[], truncated = false, base_path = '/actual') {
  return Response.json({ base_path, items, truncated } satisfies Mentions);
}

// A nested file returned for the search `src/i`.
export const invoiceMention: MentionItem = {
  kind: 'file',
  abs_path: '/actual/src/invoice.ts',
  name: 'invoice.ts',
  parent: 'src',
};

// Notify the shell that the task snapshot changed.
export const changed = () =>
  act(() => StubEventSource.instances.at(-1)?.emitEvent('task_changed', {}));

// Choose a composer delivery mode through the settings UI.
export async function chooseMode(mode: string) {
  fireEvent.click(screen.getByLabelText('Settings'));
  fireEvent.click(await screen.findByRole('radio', { name: mode }));
  fireEvent.click(screen.getByLabelText('Settings'));
}
