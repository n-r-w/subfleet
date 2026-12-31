import { act, fireEvent, screen } from '@testing-library/react';
import { vi } from 'vitest';
import type { Controls, ImageLimits, MentionItem, Mentions } from '../api/types';
import { StubEventSource } from './shell';
import { ready } from './workbench';

// PNG recorded in managed queue responses.
export const image = { id: 'a/b', size: 50, width: 10, height: 20, media_type: 'image/png' };

// Editable queued message with a saved image.
export const item = {
  id: 5,
  operation_id: 'queued-review',
  revision: 7,
  text: 'Review',
  images: [image],
};

// Upload limits advertised by the managed session.
export const limits = { max_per_message: 2 } satisfies ImageLimits;

// Managed controls with queued messages, models and commands.
export const controls = {
  steering: [],
  steering_total: 0,
  has_more_steering: false,
  steering_revision: 0,
  queue: [item, { ...item, id: 6, operation_id: 'queued-later', text: 'Later', images: [] }],
  can_queue: true,
  can_edit_settings: true,
  compact: false,
  can_compact: false,
  can_resume: false,
  steer: true,
  can_steer: true,
  paused: false,
  queue_revision: 9,
  settings_revision: 3,
  pending: false,
  capability_revision: 4,
  models: [{ model: 'Vision', thinking: ['low', 'high'], images: true }],
  can_select_workflow: false,
  effective: { model: 'Vision', thinking: 'low' },
  commands: [
    { name: '/explain', description: '', kind: 'standalone' as const, source: 'reviewer' },
    { name: '/new', description: '', kind: 'standalone' as const, source: 'bad' },
  ],
  images: limits,
} satisfies Controls;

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
    images: {},
  },
};

// Working chat with queue and steer controls.
export const working = { ...ready, status: 'working', can_send: false, attempt_id: 11, controls };

// jsdom cannot give its File bytes to the native object URL implementation.
export function stubAttachmentUrls() {
  vi.stubGlobal(
    'URL',
    class extends URL {
      static createObjectURL() {
        return 'blob:screenshot';
      }
      static revokeObjectURL() {}
    },
  );
}

// Paste a screenshot and report a successful thumbnail load.
export async function pasteScreenshot(
  field: HTMLElement,
  scope: Pick<typeof screen, 'findByRole'> = screen,
  index = 1,
) {
  stubAttachmentUrls();
  const file = new File([Uint8Array.of(137, 80, 78, 71, 13, 10, 26, 10)], 'shot.png', {
    type: 'image/png',
  });
  fireEvent.paste(field, { clipboardData: { files: [file] } });
  const preview = await scope.findByRole('img', { name: `Attachment ${index}` });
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
