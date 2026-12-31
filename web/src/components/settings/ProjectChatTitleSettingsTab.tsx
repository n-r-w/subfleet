import { ChatTitlesForm } from './ChatTitlesForm';

/** Project chat title instruction override tab inside ProjectSettingsModal. */
export default function ProjectChatTitleSettingsTab({
  projectKey,
  projectName,
  onClose,
}: {
  /** Registered project key. */
  projectKey: string;
  /** Visible project display name substituted into the prompt preview. */
  projectName?: string;
  /** Dismisses the project settings dialog. */
  onClose: () => void;
}) {
  return (
    <div
      role="tabpanel"
      id="sf-project-titles-panel"
      aria-labelledby="sf-project-titles-tab"
      className="sf-settings-panel"
    >
      <ChatTitlesForm project={projectKey} projectName={projectName} onClose={onClose} />
    </div>
  );
}
