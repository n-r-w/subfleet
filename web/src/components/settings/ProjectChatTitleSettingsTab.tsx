import { ChatTitlesForm } from './ChatTitlesForm';

/** Project overrides for chat title instructions or the suggestion system prompt. */
export default function ProjectChatTitleSettingsTab({
  suggestions,
  projectKey,
  projectName,
  onClose,
}: {
  /** Edit the system prompt instead of title instructions. */
  suggestions?: boolean;
  /** Registered project key. */
  projectKey: string;
  /** Visible project display name substituted into the prompt preview. */
  projectName?: string;
  /** Dismisses the project settings dialog. */
  onClose: () => void;
}) {
  return (
    <ChatTitlesForm
      suggestions={suggestions}
      project={projectKey}
      projectName={projectName}
      onClose={onClose}
    />
  );
}
