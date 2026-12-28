import { GitWritingForm } from './GitWritingForm';
import './git-settings.css';

/** Project Git writing preferences and field inheritance. */
export default function ProjectGitSettingsTab({
  projectKey,
  onClose,
}: {
  /** Registered project key. */ projectKey: string;
  /** Dismisses the project settings dialog. */ onClose: () => void;
}) {
  return (
    <div
      role="tabpanel"
      id="sf-project-git-panel"
      aria-labelledby="sf-project-git-tab"
      className="sf-settings-panel"
    >
      <GitWritingForm project={projectKey} onClose={onClose} />
    </div>
  );
}
