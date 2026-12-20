import { Button } from 'antd';
import type { TaskCard } from '../api/types';
import { ConfirmItemDelete } from './TaskLifecycleMenu';
import type { TaskLifecycle } from './useTaskLifecycle';

// Read-only replacement for the composer, with one route back to active work.
export function ArchivedBar({ task, lifecycle }: { task: TaskCard; lifecycle: TaskLifecycle }) {
  const chat = task.kind === 'managed';
  return (
    <div className="sf-archived-bar">
      <span>{chat ? 'This chat is archived' : 'This session is archived'}</span>
      <Button size="small" type="primary" onClick={() => void lifecycle.restore(task)}>
        {chat ? 'Restore chat' : 'Restore session'}
      </Button>
      <ConfirmItemDelete task={task} lifecycle={lifecycle}>
        <Button size="small" danger>
          Delete
        </Button>
      </ConfirmItemDelete>
    </div>
  );
}
