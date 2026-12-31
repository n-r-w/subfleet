import { jsonBody, requestJson, webUrl } from './transport';
import type {
  CreateProjectGroupRequest,
  ProjectGroup,
  ProjectGroupDeleteResult,
  ProjectGroupsResponse,
  UpdateProjectGroupRequest,
} from './types';

/** Collection URL for the operator's durable project groups catalog. */
const PROJECT_GROUPS_URL = `${webUrl}/project-groups`;

/** Addresses a single project group by opaque identifier. */
function projectGroupUrl(id: string) {
  return `${PROJECT_GROUPS_URL}/${encodeURIComponent(id)}`;
}

/** Reads the alphabetical project groups catalog and workspace ungrouped totals. */
export function getProjectGroups(signal?: AbortSignal) {
  return requestJson<ProjectGroupsResponse>(PROJECT_GROUPS_URL, { signal });
}

/** Creates a new project group in the catalog. */
export function createProjectGroup(name: string) {
  const body: CreateProjectGroupRequest = { name };
  return requestJson<ProjectGroup>(PROJECT_GROUPS_URL, jsonBody(body));
}

/** Renames an existing project group while preserving memberships. */
export function updateProjectGroup(id: string, name: string) {
  const body: UpdateProjectGroupRequest = { name };
  return requestJson<ProjectGroup>(projectGroupUrl(id), jsonBody(body, 'PATCH'));
}

/** Deletes a project group and removes only its membership links. */
export function deleteProjectGroup(id: string) {
  return requestJson<ProjectGroupDeleteResult>(projectGroupUrl(id), { method: 'DELETE' });
}
