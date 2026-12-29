import { act, fireEvent, screen, within } from '@testing-library/react';
import type { ComponentProps } from 'react';
import { expect, it, vi } from 'vitest';
import { SAMPLE_SESSIONS, snapshot } from '../test/monitorShell';
import { browse, page, StubEventSource } from '../test/shell';
import { activity, connect, managed, peer } from '../test/workbench';

// Observe the actual memoized boundaries rather than the parent render or DOM mutations.
const renders = vi.hoisted(() => ({
  chats: vi.fn(),
  card: vi.fn(),
  toolbar: vi.fn(),
  inspector: vi.fn(),
  group: vi.fn(),
}));

vi.mock('../components/chats/Chats', async (load) => {
  const actual = await load<typeof import('../components/chats/Chats')>();
  const { memo } = await import('react');
  return {
    ...actual,
    Chats: memo((props: ComponentProps<typeof actual.Chats>) => {
      renders.chats();
      return <actual.Chats {...props} />;
    }),
  };
});
vi.mock('../components/chats/TaskLifecycleMenu', async (load) => {
  const actual = await load<typeof import('../components/chats/TaskLifecycleMenu')>();
  return {
    ...actual,
    TaskLifecycleMenu: (props: ComponentProps<typeof actual.TaskLifecycleMenu>) => {
      renders.card(props.task.id);
      return <actual.TaskLifecycleMenu {...props} />;
    },
  };
});
vi.mock('../components/shell/TopBar', async (load) => {
  const actual = await load<typeof import('../components/shell/TopBar')>();
  const { memo } = await import('react');
  const Toolbar = actual.TopBar;
  return {
    ...actual,
    TopBar: memo((props: ComponentProps<typeof Toolbar>) => {
      renders.toolbar();
      return <Toolbar {...props} />;
    }),
  };
});
vi.mock('../components/task/TaskActivity', async (load) => {
  const actual = await load<typeof import('../components/task/TaskActivity')>();
  const { memo } = await import('react');
  const Inspector = actual.Inspector;
  return {
    ...actual,
    Inspector: memo((props: ComponentProps<typeof Inspector>) => {
      renders.inspector();
      return <Inspector {...props} />;
    }),
  };
});
vi.mock('../components/stream/StepGroupRow', async (load) => {
  const actual = await load<typeof import('../components/stream/StepGroupRow')>();
  const { memo } = await import('react');
  const Group = actual.StepGroupRow;
  return {
    ...actual,
    StepGroupRow: memo((props: ComponentProps<typeof Group>) => {
      renders.group();
      return <Group {...props} />;
    }),
  };
});

// Unchanged shell surfaces skip independent streaming updates and still handle real changes.
it('keeps quiet cards, toolbar, inspector and settled groups out of the output render path', async () => {
  // Arrange two sidebar cards, an inspector session and a settled group preceding live text.
  const task = managed.task;
  const other = { ...task, id: 'other', title: 'Other chat' };
  const child = SAMPLE_SESSIONS[0];
  if (!child) throw new Error('Missing fixture session');
  let unread = false;
  peer((path) => {
    if (path === `tasks/${task.id}`)
      return Response.json({
        ...managed,
        cursor: 3,
        sessions: [child],
        count_within: 3,
        history_indices: [0, 1, 2],
        timeline: [
          activity(1, 'thinking', 'first thought', false, 1, 'a'),
          activity(2, 'thinking', 'second thought', false, 1, 'b'),
          activity(3, 'text', 'Answer'),
        ],
      });
    if (path.startsWith('tasks?'))
      return Response.json({
        ...page,
        tasks: [task, other].map((task) => ({ group_key: task.project.key, task })),
      });
    if (path === 'tasks/outcomes' && unread)
      return Response.json({
        outcomes_cut: 'boot:2',
        outcomes: [{ id: other.id, attention_cursor: 4, cursor: 0 }],
      });
    if (!path) return Response.json(snapshot);
  });
  browse(`/tasks/${task.id}`);
  await connect();
  const stream = StubEventSource.instances[0];
  const group = await screen.findByRole('button', { name: /2 thoughts/ });
  await screen.findByRole('button', { name: /^(?!Actions for).*Other chat/ });
  await screen.findByText(child.description);
  for (const counter of Object.values(renders)) {
    expect(counter).toHaveBeenCalled();
    counter.mockClear();
  }

  // Act with separately delivered answers so React cannot batch the publications into one update.
  for (const [cursor, text] of [
    [4, 'Published one'],
    [5, 'Published two'],
  ] as const) {
    await act(async () => stream?.emitEvent('task_activity', activity(cursor, 'text', text)));
    await screen.findByText(text);
  }
  // Assert none of the unrelated memoized boundaries rendered again.
  for (const [boundary, counter] of Object.entries(renders))
    expect(counter, boundary).not.toHaveBeenCalled();

  // Act and assert: a real outcome updates its card, and the group still expands its current members.
  unread = true;
  await act(async () => stream?.emitEvent('outcomes_changed', {}));
  const card = screen.getByRole('button', { name: /^(?!Actions for).*Other chat/ });
  expect(await within(card).findByRole('img', { name: 'Updated' })).toBeVisible();
  expect(renders.card.mock.calls).toEqual([[other.id]]);
  fireEvent.click(group);
  expect(await screen.findByText('first thought')).toBeVisible();
  fireEvent.click(screen.getByText(child.description));
  const session = within(await screen.findByLabelText('Session detail'));
  expect(await session.findByRole('button', { name: 'Find in conversation' })).toBeVisible();
});
