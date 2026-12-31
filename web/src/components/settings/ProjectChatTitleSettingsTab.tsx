import { ChatTitlesForm } from './ChatTitlesForm';

/** Project chat title instruction override tab inside ProjectSettingsModal. */
export default function ProjectChatTitleSettingsTab({
  projectKey,
  projectName,
  active,
  onClose,
}: {
  /** Registered project key. */
  projectKey: string;
  /** Visible project display name substituted into the prompt preview. */
  projectName?: string;
  /** Whether the Chat titles tab is currently active inside the modal. */
  active: boolean;
  /** Dismisses the project settings dialog. */
  onClose: () => void;
}) {
  return (
    <ChatTitlesForm
      project={projectKey}
      projectName={projectName}
      active={active}
      onClose={onClose}
    />
  );
}
