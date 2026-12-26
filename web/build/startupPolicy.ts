import type { StartupBundlePolicy } from './startupBudget';

// Cold-load transfer limits and lazy-load boundaries enforced on every production build.
export const STARTUP_BUNDLE_POLICY: StartupBundlePolicy = {
  minCompressBytes: 1024,
  maxEntryBrotliBytes: 140 * 1024,
  maxTotalStartupBrotliBytes: 550 * 1024,
  deferredCssSelectors: [
    '.sf-board-grid',
    '.sf-swimlane',
    '.sf-board-card',
    '.sf-stage-manager-content',
  ],
  deferredModules: [
    {
      label: 'Workspace board and stage manager',
      pattern:
        /(^|\/)src\/components\/workstages\/(WorkspaceBoardOverlay|BoardCard|DropStagePicker|ManageStagesModal)\.tsx(\?|$)/,
    },
    { label: 'highlight.js', pattern: /(^|\/)node_modules\/highlight\.js\// },
    { label: '@pierre/diffs', pattern: /(^|\/)node_modules\/@pierre\/diffs\// },
    { label: 'shiki', pattern: /(^|\/)node_modules\/(@shikijs|shiki)\// },
    { label: 'FileViewer', pattern: /(^|\/)src\/components\/fileviewer\/FileViewer\.tsx(\?|$)/ },
    {
      label: 'CenterFilePreview',
      pattern: /(^|\/)src\/components\/files\/CenterFilePreview\.tsx(\?|$)/,
    },
    {
      label: 'Project dialogs',
      pattern: /(^|\/)src\/components\/projects\/(AddProjectModal|ProjectSettingsModal)\.tsx(\?|$)/,
    },
    {
      label: 'FileViewerPage',
      pattern: /(^|\/)src\/components\/fileviewer\/FileViewerPage\.tsx(\?|$)/,
    },
  ],
};
