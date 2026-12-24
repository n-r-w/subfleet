// Stable timestamp for fixtures that predate the current view.
export const PRIOR_DAY_ISO = '2026-12-10T14:22:05Z';

// Project shared by the default task and its list page.
export const ALPHA_PROJECT = {
  key: 'p_alpha',
  name: 'alpha-repo',
  path: '/work/alpha-repo',
  is_git: true,
  registered: false,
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

// Single-page task list with the default task in the feed group.
export const page = {
  archived_count: 0,
  tasks: [{ group_key: 'feed', task }],
  projects: [ALPHA_PROJECT],
  groups: [{ key: 'feed', count: 1 }],
  has_more: false,
  total: 1,
  matching: 1,
};

// Default task snapshot with one workflow transition and no sessions.
export const detail = {
  task,
  cursor: 9,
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
