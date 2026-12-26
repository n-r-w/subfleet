import type { TaskWorkStage } from '../../api/types';
import { WorkStageIcon } from './WorkStageIcon';

/** Read-only inline assignment with its full name available when truncated. */
export function WorkStageBadge({
  stage,
}: {
  /** Current stage assignment whose name and category are displayed. */
  stage: TaskWorkStage;
}) {
  return (
    <span className="sf-stage-badge" title={stage.name}>
      <WorkStageIcon category={stage.category} size={12} />
      <span className="sf-stage-name">{stage.name}</span>
    </span>
  );
}
