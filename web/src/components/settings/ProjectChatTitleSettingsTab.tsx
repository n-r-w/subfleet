import { ChatTitlesForm } from './ChatTitlesForm';

/** Project overrides for chat title instructions or the suggestion system prompt. */
export default function ProjectChatTitleSettingsTab({
  suggestions,
  projectKey,
  projectName,
}: {
  /** Edit the system prompt instead of title instructions. */
  suggestions?: boolean;
  /** Registered project key. */
  projectKey: string;
  /** Visible project display name substituted into the prompt preview. */
  projectName?: string;
}) {
  return (
    <ChatTitlesForm suggestions={suggestions} project={projectKey} projectName={projectName} />
  );
}
