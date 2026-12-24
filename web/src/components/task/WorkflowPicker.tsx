import { useQuery } from '@tanstack/react-query';
import { Button, Modal } from 'antd';
import { useState } from 'react';
import { launchOptions } from '../../api/client';
import type { TaskCard } from '../../api/types';
import type { Workbench } from '../../state/useWorkbench';
import { IntentButton } from '../ui/IntentButton';

export function WorkflowPicker({
  id,
  work,
  active,
  disabled,
  close,
}: {
  id: string;
  work: Workbench;
  active?: TaskCard['workflow'];
  disabled: boolean;
  close: () => void;
}) {
  const [original] = useState(active);
  const [choice, setChoice] = useState<{ name: string; revision: string }>();
  const { data, error, isFetching, refetch } = useQuery({
    queryKey: ['launch-options'],
    queryFn: ({ signal }) => launchOptions(signal),
    enabled: work.live,
  });
  const stale =
    active?.run_id !== original?.run_id ||
    active?.revision !== original?.revision ||
    (!!choice && choice.revision !== data?.revision);
  const blocked = disabled || stale || !!error || isFetching;
  async function apply(workflow: string) {
    if (!data || blocked) return;
    const receipt = await work.run({
      kind: 'workflow',
      task: id,
      body: {
        workflow,
        catalog_revision: data.revision,
        run_id: original?.run_id,
        revision: original?.revision,
      },
    });
    if (receipt) close();
  }
  return (
    <Modal title="Choose workflow" open onCancel={close} footer={null}>
      {stale && (
        <div role="alert">Workflow changed. Close and reopen to review the latest choices.</div>
      )}
      {error && (
        <div role="alert">
          {error.message}{' '}
          <Button disabled={!work.live} onClick={() => void refetch()}>
            Retry
          </Button>
        </div>
      )}
      {work.errors[id] && <div role="alert">{work.errors[id].message}</div>}
      {isFetching && 'Loading workflows…'}
      {data && !data.workflows.length && 'No permitted workflows'}
      {choice ? (
        <>
          <p>
            Replace {original?.workflow_id} with {choice.name}?
          </p>
          <IntentButton
            intent={choice.name}
            disabled={blocked}
            onClick={() => void apply(choice.name)}
          >
            Replace workflow
          </IntentButton>
        </>
      ) : (
        <div className="sf-row">
          {data?.workflows.map((name) => (
            <IntentButton
              key={name}
              intent={data.revision}
              disabled={blocked || name === original?.workflow_id}
              onClick={() =>
                original ? setChoice({ name, revision: data.revision }) : void apply(name)
              }
            >
              {name}
            </IntentButton>
          ))}
        </div>
      )}
      <Button size="small" onClick={close}>
        Cancel
      </Button>
    </Modal>
  );
}
