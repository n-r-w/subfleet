import { GitWritingForm } from './GitWritingForm';
import './git-settings.css';

/** Project Git writing preferences and field inheritance. */
export default function ProjectGitSettingsTab({
  projectKey,
}: {
  /** Registered project key. */ projectKey: string;
}) {
  return (
    <div role="tabpanel" id="sf-project-git-panel" aria-labelledby="sf-project-git-tab">
      <GitWritingForm project={projectKey} />
    </div>
  );
}
