import { ArrowLeftOutlined } from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import { Button, Modal } from 'antd';
import { useState } from 'react';
import { workflowOptions } from '../../api/client';
import type { TaskCard } from '../../api/types';
import { useManualRead } from '../../state/readFeedback';
import type { Workbench } from '../../state/useWorkbench';
import { IntentButton } from '../ui/IntentButton';
import { ReadStatus } from '../ui/ReadIssue';
import { IconButton, ViewHeader } from '../ui/ViewHeader';
import { WorkflowOptionRow } from '../ui/WorkflowOptionRow';
import './workflow-picker.css';

// Static modal headings, action labels, and feedback copy.
const chooseWorkflowTitle = 'Choose workflow';
const replaceWorkflowTitle = 'Replace workflow';
const backLabel = 'Back';
const cancelLabel = 'Cancel';
const retryLabel = 'Retry';
const loadingWorkflowsText = 'Loading workflows…';
const emptyWorkflowsText = 'No permitted workflows';
const staleWorkflowNotice = 'Workflow changed. Close and reopen to review the latest choices.';

/** Properties for the lazy Choose workflow modal. */
export interface WorkflowPickerProps {
  /** Target chat identifier. */
  id: string;
  /** Workbench command and error controller. */
  work: Workbench;
  /** Currently active workflow run, when replacing rather than starting fresh. */
  active?: TaskCard['workflow'];
  /** Prevents submitting while chat state or network forbids workflow changes. */
  disabled: boolean;
  /** Closes the workflow modal. */
  close: () => void;
}

/** Modal listing permitted workflows with descriptions and confirming active-workflow replacement. */
export function WorkflowPicker({ id, work, active, disabled, close }: WorkflowPickerProps) {
  const [original] = useState(active);
  const [choice, setChoice] = useState<{ name: string; revision: string }>();
  const { data, error, isFetching, refetch } = useQuery({
    queryKey: ['workflow-options'],
    queryFn: ({ signal }) => workflowOptions(signal),
    enabled: work.live,
  });
  const manual = useManualRead(refetch);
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
    <Modal
      open
      className="sf-project-dialog sf-workflow-picker"
      width={520}
      closable={false}
      onCancel={close}
      footer={null}
      title={
        choice ? (
          <ViewHeader
            leading={
              <IconButton
                label={backLabel}
                icon={<ArrowLeftOutlined />}
                onClick={() => setChoice(undefined)}
              />
            }
            heading={<strong>{replaceWorkflowTitle}</strong>}
            onClose={close}
          />
        ) : (
          <ViewHeader heading={<strong>{chooseWorkflowTitle}</strong>} onClose={close} />
        )
      }
    >
      <div className="sf-workflow-picker-body">
        <div className="sf-workflow-picker-notes" aria-live="polite">
          {stale && <div role="alert">{staleWorkflowNotice}</div>}
          {error && (
            <div className="sf-workflow-picker-status">
              {error === manual.failure ? (
                <span role="alert">{error.message}</span>
              ) : (
                <ReadStatus stale={!!data} />
              )}
              <Button
                size="small"
                disabled={!work.live || isFetching}
                loading={isFetching}
                onClick={() => void manual.refresh()}
              >
                {retryLabel}
              </Button>
            </div>
          )}
          {work.errors[id] && <div role="alert">{work.errors[id].message}</div>}
        </div>
        {choice ? (
          <p className="sf-workflow-picker-confirm">
            Replace {original?.workflow_id} with {choice.name}?
          </p>
        ) : isFetching && !data ? (
          <div className="sf-workflow-picker-empty">{loadingWorkflowsText}</div>
        ) : data && !data.workflows.length ? (
          <div className="sf-workflow-picker-empty">{emptyWorkflowsText}</div>
        ) : data ? (
          <div className="sf-workflow-picker-list">
            {data.workflows.map((item) => {
              const isCurrent = item.id === original?.workflow_id;
              return (
                <IntentButton
                  key={item.id}
                  type="text"
                  className="sf-workflow-picker-option"
                  data-active={isCurrent ? 'true' : undefined}
                  intent={data.revision}
                  disabled={blocked || isCurrent}
                  onClick={() =>
                    original
                      ? setChoice({ name: item.id, revision: data.revision })
                      : void apply(item.id)
                  }
                >
                  <WorkflowOptionRow
                    id={item.id}
                    description={item.description}
                    active={isCurrent}
                  />
                </IntentButton>
              );
            })}
          </div>
        ) : null}
      </div>
      <div className="sf-project-footer">
        <Button size="small" onClick={close}>
          {cancelLabel}
        </Button>
        {choice && (
          <IntentButton
            type="primary"
            intent={choice.name}
            disabled={blocked}
            onClick={() => void apply(choice.name)}
          >
            {replaceWorkflowTitle}
          </IntentButton>
        )}
      </div>
    </Modal>
  );
}
