import type { ProjectGroupsResponse, TaskCard } from '../api/types';
import { task } from './shell';

/** Shared project fixtures spanning multiple project groups and an ungrouped observed directory. */
export const workProject: TaskCard['project'] = {
  key: 'proj-work',
  name: 'work-api',
  path: '/home/dev/work/work-api',
  is_git: true,
  registered: true,
  memory_excluded: false,
};

/** Registered project assigned to Work and Infra. */
export const authProject: TaskCard['project'] = {
  key: 'proj-auth',
  name: 'auth-service',
  path: '/home/dev/work/auth-service',
  is_git: true,
  registered: true,
  memory_excluded: false,
};

/** Registered project assigned to Personal. */
export const personalProject: TaskCard['project'] = {
  key: 'proj-personal',
  name: 'personal-app',
  path: '/home/dev/personal/personal-app',
  is_git: true,
  registered: true,
  memory_excluded: false,
};

/** Unregistered observed directory classified as Ungrouped. */
export const ungroupedProject: TaskCard['project'] = {
  key: 'proj-observed',
  name: 'scratch-dir',
  path: '/tmp/scratch-dir',
  is_git: false,
  registered: false,
  memory_excluded: false,
};

/** Default multi-group catalog fixture used across shell integration scenarios. */
export function makeProjectGroupsCatalog(
  overrides: Partial<ProjectGroupsResponse> = {},
): ProjectGroupsResponse {
  return {
    groups: [
      { id: 'grp_alpha', name: 'Alpha', project_count: 1, project_names: ['work-api'] },
      { id: 'grp_beta', name: 'Beta', project_count: 1, project_names: ['auth-service'] },
      { id: 'grp_gamma', name: 'Gamma', project_count: 1, project_names: ['personal-app'] },
      { id: 'grp_infra', name: 'Infra', project_count: 1, project_names: ['auth-service'] },
      { id: 'grp_personal', name: 'Personal', project_count: 1, project_names: ['personal-app'] },
      { id: 'grp_side', name: 'Side quests', project_count: 0, project_names: [] },
      {
        id: 'grp_work',
        name: 'Work',
        project_count: 2,
        project_names: ['auth-service', 'work-api'],
      },
    ],
    ungrouped_count: 1,
    total_project_count: 4,
    ...overrides,
  };
}

/** Builds a realistic managed task card for the requested project. */
export function makeGroupedTask(
  id: string,
  title: string,
  project: TaskCard['project'],
  extra: Partial<TaskCard> = {},
): TaskCard {
  return {
    ...task,
    id,
    title,
    kind: 'managed',
    origin: project.registered ? 'registered' : 'observed',
    status: 'finished',
    cwd: project.path ?? '',
    physical_cwd: project.path ?? '',
    project,
    ...extra,
  };
}

/** Supplies default shell background endpoint responses when a scenario does not override them. */
export function defaultProjectGroupsShellResponse(url: URL): Response | undefined {
  if (url.pathname.endsWith('/project-groups')) {
    return Response.json(makeProjectGroupsCatalog());
  }
  if (url.pathname.endsWith('/outcomes')) {
    return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
  }
  if (url.pathname.endsWith('/memory/status')) {
    return Response.json({ enabled: false });
  }
  if (url.pathname.endsWith('/quota')) {
    return Response.json({
      display_mode: 'remaining',
      refreshing: false,
      disabled_subscriptions: [],
      subscriptions: [],
    });
  }
  return undefined;
}
