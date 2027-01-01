import type { StartupBundlePolicy } from './startupBudget';

// Cold-load transfer limits and lazy-load boundaries enforced on every production build.
// Total cap accounts for shared single-file CodeMirror ESM exports in immutable vendor-editor
// and React Router's data-router useBlocker in vendor-router-query while entry stays <= 140 KiB.
export const STARTUP_BUNDLE_POLICY: StartupBundlePolicy = {
  minCompressBytes: 1024,
  maxEntryBrotliBytes: 140 * 1024,
  maxTotalStartupBrotliBytes: 600 * 1024,
  deferredCssSelectors: [
    '.sf-board-grid',
    '.sf-swimlane',
    '.sf-board-card',
    '.sf-stage-manager-content',
    '.sf-search-modal',
    '.sf-findbar',
    '.sf-find-trigger',
    '.sf-find-viewport',
    '.sf-cm-find-match',
    '--sf-find-match-bg',
    '[data-find-match] .sf-payload-fade',
    '.sf-memory-settings',
    '.sf-changes-toolbar',
    '.sf-inspector-checkout',
    '.sf-files-git-marker',
    '.sf-files-coverage',
    '.sf-html-preview-actions',
    '.sf-hosted-review',
    '.sf-git-settings',
    '.sf-notification-settings',
    '.sf-chat-title-settings',
    '.sf-settings-dialog',
    '.sf-project-settings-dialog',
    '.sf-terminal-pane',
    '.sf-project-workspace',
    '.xterm',
    '.sf-code-surface',
    '.sf-cm-blame-gutter',
    '.sf-launch-model-bar',
    '.sf-workflow-picker',
  ],
  deferredModules: [
    {
      label: 'Checkout display and project status scans',
      pattern:
        /(^|\/)src\/components\/(changes\/checkoutView|projects\/worktreeOverview)\.ts(\?|$)/,
    },
    {
      label: 'Git changes, reviews, writing and chat title preferences',
      pattern:
        /(^|\/)src\/components\/(changes\/(InspectorCheckoutBar|ChangesPanel|HostedReviewView|DiffView|DiffViewerPage)|settings\/(SettingsModal|ProjectGitSettingsTab|NotificationSettingsSection|ChatTitlesForm|ProjectChatTitleSettingsTab))\.tsx(\?|$)/,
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
      label: 'Workflow picker and option rows',
      pattern: /(^|\/)src\/components\/(task\/WorkflowPicker|ui\/WorkflowOptionRow)\.tsx(\?|$)/,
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
      label: 'Unified in-view find bar and engines',
      pattern:
        /(^|\/)src\/components\/(find\/(FindBar\.tsx|codeFind\.ts|domFind\.ts)|fileviewer\/FileFindBar\.tsx|changes\/DiffFindBar\.tsx)(\?|$)/,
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
    { label: '@codemirror/merge', pattern: /(^|\/)node_modules\/@codemirror\/merge\// },
    {
      label: '@codemirror/language-data',
      pattern: /(^|\/)node_modules\/@codemirror\/language-data\//,
    },
    { label: '@codemirror/lang-*', pattern: /(^|\/)node_modules\/@codemirror\/lang-[^/]+\// },
    {
      label: '@codemirror/legacy-modes',
      pattern: /(^|\/)node_modules\/@codemirror\/legacy-modes\//,
    },
    { label: '@lezer/lr', pattern: /(^|\/)node_modules\/@lezer\/lr\// },
    { label: 'Unified code editor', pattern: /(^|\/)src\/components\/codeeditor\// },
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
        /(^|\/)src\/components\/projects\/(ProjectCheckoutSwitcher|ProjectWorkspace|ProjectWorktreesPanel|AddProjectModal|ProjectSettingsModal)\.tsx(\?|$)/,
    },
    {
      label: 'FileViewerPage',
      pattern: /(^|\/)src\/components\/fileviewer\/FileViewerPage\.tsx(\?|$)/,
    },
  ],
};
