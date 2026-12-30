// Stable timestamp for fixtures that predate the current view.
export const PRIOR_DAY_ISO = '2026-12-10T14:22:05Z';

// Project shared by the default task and its list page.
export const ALPHA_PROJECT = {
  key: 'p_alpha',
  name: 'alpha-repo',
  path: '/work/alpha-repo',
  is_git: true,
  registered: false,
  memory_excluded: false,
};

// Default observed task used in list and detail responses.
export const task = {
  archived: false,
  id: 'orch-alpha',
  title: 'Plan migration',
  status: 'external',
  kind: 'external',
  origin: 'observed',
  project: ALPHA_PROJECT,
  waiting: false,
  active_count: 0,
  created_at: PRIOR_DAY_ISO,
  latest_activity_at: PRIOR_DAY_ISO,
};

// Single-page task list with the default task in its project.
export const page = {
  fleet_cut: 'boot:1:1',
  archived_count: 0,
  activity: { running_chats: 0, active_subagents: 0, items: [] },
  tasks: [{ group_key: task.project.key, task }],
  projects: [ALPHA_PROJECT],
  groups: [{ key: task.project.key, count: 1, waiting_count: 0, on_hold_count: 0 }],
  has_more: false,
  total: 1,
  matching: 1,
};

/** Sidebar page for a registered project that has no chats yet. */
export function emptyProjectPage(project: {
  key: string;
  name: string;
  root_path: string;
  is_git: boolean;
}) {
  return {
    ...page,
    tasks: [],
    groups: [{ key: project.key, count: 0, waiting_count: 0, on_hold_count: 0 }],
    projects: [
      {
        key: project.key,
        name: project.name,
        path: project.root_path,
        is_git: project.is_git,
        registered: true,
        memory_excluded: false,
      },
    ],
    total: 0,
    matching: 0,
  };
}

// Default task snapshot with one workflow transition and no sessions.
export const detail = {
  metadata_digest: 'boot:task',
  task,
  cursor: 9,
  count_before: 0,
  count_within: 1,
  count_after: 0,
  history_indices: [0],
  sessions: [],
  workflows: [],
  timeline: [
    {
      cursor: 7,
      created_at: PRIOR_DAY_ISO,
      kind: 'workflow',
      workflow: {
        workflow_id: 'planning',
        kind: 'transition',
        to: { id: 'research' },
        basis: 'Check dependencies',
      },
    },
  ],
  has_before: false,
  has_after: false,
};
