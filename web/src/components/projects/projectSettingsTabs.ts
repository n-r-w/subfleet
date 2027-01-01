/** Ordered project navigation and availability. */
export const tabs = [
  { key: 'worktrees', label: 'Worktrees', git: true },
  { key: 'general', label: 'General' },
  { key: 'setup', label: 'Setup script', git: true },
  { key: 'memory', label: 'Memory' },
  { key: 'git', label: 'Git writing', git: true },
  { key: 'titles', label: 'Chat titles' },
  { key: 'suggestions', label: 'Prompt suggestions' },
] as const;
/** Resolve unknown or absent preferences to the first available tab. */
export function projectSettingsTab(isGit: boolean, params: URLSearchParams) {
  return (
    tabs.find((item) => (isGit || !('git' in item)) && item.key === params.get('tab'))?.key ??
    (isGit ? 'worktrees' : 'general')
  );
}
