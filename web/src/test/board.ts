import type { BoardCell, BoardLane, BoardResponse, TaskCard, WorkStage } from '../api/types';
import { page, task } from './fixtures';

/** Catalog exercising each adaptive drop rule. */
export const research = {
  id: 'research',
  name: 'Research',
  category: 'research',
  sort_order: 0,
  active_task_count: 2,
  archived_task_count: 1,
} satisfies WorkStage;
export const waiting = {
  ...research,
  id: 'review',
  name: 'PR review',
  category: 'waiting',
} satisfies WorkStage;
export const qa = { ...waiting, id: 'qa', name: 'QA review', sort_order: 1 };
export const stages: WorkStage[] = [research, waiting, qa];

/** Board fixtures use the generated task summary contract. */
export const boardTask: TaskCard = {
  ...task,
  kind: 'managed',
  origin: 'registered',
  status: 'finished',
};

/** Another lane with a duplicate display name. */
export const otherProject = { ...task.project, key: 'other', path: '/work/other' };

/** Cell totals can exceed the server's visible slice. */
export function cell(tasks: TaskCard[] = [], total = tasks.length): BoardCell {
  return { tasks, total, has_more: total > tasks.length };
}

/** A lane shaped like the bounded board response. */
export function lane(item: TaskCard = boardTask, cells: Partial<BoardLane> = {}): BoardLane {
  return {
    project: item.project,
    unstaged: cell(item.work_stage ? [] : [item]),
    research: cell(item.work_stage?.category === 'research' ? [item] : []),
    waiting: cell(item.work_stage?.category === 'waiting' ? [item] : []),
    active: cell(),
    on_hold: cell(),
    ...cells,
    counts: { unstaged: 0, research: 0, active: 0, waiting: 0, on_hold: 0, ...cells.counts },
  };
}

/** A page with authoritative counts and project options. */
export function board(
  lanes: BoardLane[] = [],
  overrides: Partial<BoardResponse> = {},
): BoardResponse {
  return {
    lanes,
    counts: { unstaged: 0, research: 0, active: 0, waiting: 0, on_hold: 0 },
    projects: [task.project, otherProject],
    total_lanes: lanes.length,
    has_more_lanes: false,
    ...overrides,
  };
}

/** Projects raw task rows in the shape returned by the continuation endpoint. */
export function taskRows(items: TaskCard[], hasMore: boolean, matching: number) {
  return {
    ...page,
    tasks: items.map((item) => ({ group_key: item.project.key, task: item })),
    has_more: hasMore,
    matching,
  };
}
