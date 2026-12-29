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
    '.sf-search-modal',
    '.sf-findbar',
    '.sf-memory-settings',
    '.sf-changes-toolbar',
    '.sf-files-git-marker',
    '.sf-files-coverage',
    '.sf-html-preview-actions',
    '.sf-hosted-review',
    '.sf-git-settings',
    '.sf-settings-dialog',
    '.sf-terminal-pane',
    '.sf-project-workspace',
    '.xterm',
  ],
  deferredModules: [
    {
      label: 'Git changes, reviews and writing preferences',
      pattern:
        /(^|\/)src\/components\/(changes\/(ChangesPanel|HostedReviewView|DiffView|DiffViewerPage)|settings\/(SettingsModal|ProjectGitSettingsTab))\.tsx(\?|$)/,
    },
    {
      label: 'xterm.js and addons',
      pattern: /(^|\/)node_modules\/@xterm\/(xterm|addon-fit|addon-web-links)\//,
    },
    { label: 'TerminalPane', pattern: /(^|\/)src\/components\/terminal\/TerminalPane\.tsx(\?|$)/ },
    {
      label: 'Files browser and decorations',
      pattern:
        /(^|\/)src\/components\/files\/(FilesPane|ProjectTree|HostBrowser|FileRows|CoverageNotice)\.tsx(\?|$)/,
    },
    {
      label: 'New chat launch dialog',
      pattern: /(^|\/)src\/components\/chats\/LaunchDialog\.tsx(\?|$)/,
    },
    {
      label: 'Sending preferences',
      pattern: /(^|\/)src\/components\/shell\/SendingPreferences\.tsx(\?|$)/,
    },
    {
      label: 'Memory and search panels',
      pattern:
        /(^|\/)src\/components\/memory\/(GlobalSearchOverlay|ConversationFindBar|MemorySettingsSection|ProjectMemoryTab)\.tsx(\?|$)/,
    },
    {
      label: 'Workspace board and stage manager',
      pattern:
        /(^|\/)src\/components\/workstages\/(WorkspaceBoardOverlay|BoardCard|DropStagePicker|ManageStagesModal)\.tsx(\?|$)/,
    },
    {
      label: 'Markdown diagram and math renderers',
      pattern:
        /(^|\/)node_modules\/(mermaid|@mermaid-js|@plantuml\/core|@viz-js\/viz|@d2lang\/d2|nomnoml|katex)\//,
    },
    { label: 'highlight.js', pattern: /(^|\/)node_modules\/highlight\.js\// },
    { label: '@pierre/diffs', pattern: /(^|\/)node_modules\/@pierre\/diffs\// },
    { label: 'shiki', pattern: /(^|\/)node_modules\/(@shikijs|shiki)\// },
    {
      label: 'File viewer and interactive preview',
      pattern: /(^|\/)src\/components\/fileviewer\/(FileViewer|HtmlPreview)\.tsx(\?|$)/,
    },
    {
      label: '@react-symbols/icons',
      pattern: /(^|\/)node_modules\/@react-symbols\/icons\//,
    },
    {
      label: 'Project Workspace and dialogs',
      pattern:
        /(^|\/)src\/components\/projects\/(ProjectWorkspace|ProjectWorktreesPanel|AddProjectModal|ProjectSettingsModal)\.tsx(\?|$)/,
    },
    {
      label: 'FileViewerPage',
      pattern: /(^|\/)src\/components\/fileviewer\/FileViewerPage\.tsx(\?|$)/,
    },
  ],
};
