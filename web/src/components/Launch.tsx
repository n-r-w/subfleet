import { PlusOutlined } from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import { Button, Input, Modal } from 'antd';
import { useEffect, useRef, useState } from 'react';
import { Link, useNavigate } from 'react-router';
import { ApiError, launchOptions, resolveWorkspace } from '../api/client';
import type { Resolution } from '../api/types';
import { taskPath } from '../state/useReview';
import type { Workbench } from '../state/useWorkbench';
import { OperationStatus } from './ManagedControls';

export function Launch({ work, dismiss }: { work: Workbench; dismiss: () => void }) {
  const [open, setOpen] = useState(false);
  const [cwd, setCwd] = useState('');
  const [name, setName] = useState('');
  const [workflow, setWorkflow] = useState('');
  const [review, setReview] = useState<Resolution>();
  const [checking, setChecking] = useState(false);
  const request = useRef<AbortController | null>(null);
  const navigate = useNavigate();
  const options = useQuery({
    queryKey: ['launch-options'],
    queryFn: ({ signal }) => launchOptions(signal),
    enabled: open && work.live,
  });
  const data = options.data;
  const error = work.errors.create;
  const field = error instanceof ApiError ? error.field : undefined;
  const blocked = !work.enabled || !!work.pending('create') || checking || options.isFetching;
  const approved = review && review.revision === data?.revision ? review : undefined;

  useEffect(() => () => request.current?.abort(), []);
  const { launchIn, setLaunchIn } = work;
  useEffect(() => {
    if (!launchIn) return;
    request.current?.abort();
    setChecking(false);
    setReview(undefined);
    setWorkflow('');
    setCwd(launchIn);
    setOpen(true);
    setLaunchIn(undefined);
  }, [launchIn, setLaunchIn]);
  function clear() {
    request.current?.abort();
    setChecking(false);
    setReview(undefined);
    work.report('create');
  }
  async function resolve() {
    if (!data) return;
    clear();
    const controller = new AbortController();
    request.current = controller;
    setChecking(true);
    try {
      const result = await resolveWorkspace(
        { cwd, configuration: name, revision: data.revision },
        controller.signal,
      );
      if (!controller.signal.aborted) setReview(result);
    } catch (error) {
      if (!controller.signal.aborted) work.report('create', error as Error);
    } finally {
      if (!controller.signal.aborted) setChecking(false);
    }
  }
  function close() {
    setOpen(false);
    clear();
  }
  async function start() {
    if (!approved) return;
    const source = request.current;
    const receipt = await work.run({
      kind: 'create',
      body: {
        cwd: approved.cwd,
        physical_cwd: approved.physical_cwd,
        configuration: approved.configuration,
        revision: approved.revision,
        workflow: workflow || undefined,
      },
    });
    if (source?.signal.aborted) return;
    if (!receipt) {
      setReview(undefined);
      return;
    }
    close();
    work.acknowledgeCreation();
    setWorkflow('');
    dismiss();
    void navigate(taskPath(receipt.task_id));
  }
  const recovered = work.local.created && (
    <Link
      to={taskPath(work.local.created)}
      onClick={() => {
        close();
        work.acknowledgeCreation();
        dismiss();
      }}
    >
      Open new chat
    </Link>
  );
  return (
    <>
      <Button
        type="primary"
        size="small"
        aria-label="New chat"
        title="New chat"
        disabled={!work.live}
        icon={<PlusOutlined />}
        onClick={() => setOpen(true)}
      />
      {!open && work.pending('create') && <small>Launch pending</small>}
      {!open && recovered}
      <Modal open={open} title="New chat" onCancel={close} footer={null}>
        <div className="sf-launch">
          {options.error && <div role="alert">{options.error.message}</div>}
          {data && !data.configurations.length && (
            <div role="alert">
              Configure a managed orchestrator and reload config to start a chat.
            </div>
          )}
          <label>
            Workspace
            <select
              value={data?.directories.includes(cwd) ? cwd : ''}
              onChange={(e) => {
                clear();
                setCwd(e.target.value);
              }}
            >
              <option value="">Other folder…</option>
              {data?.directories.map((path) => (
                <option key={path}>{path}</option>
              ))}
            </select>
          </label>
          <Input
            aria-label="Workspace path"
            placeholder="/path/on/subfleet/host"
            value={cwd}
            aria-invalid={field === 'cwd'}
            onChange={(e) => {
              clear();
              setCwd(e.target.value);
            }}
          />
          <label>
            Orchestrator
            <select
              value={name}
              aria-invalid={field === 'configuration'}
              onChange={(e) => {
                clear();
                setName(e.target.value);
              }}
            >
              <option value="">Choose configuration</option>
              {data?.configurations.map((choice) => (
                <option key={choice}>{choice}</option>
              ))}
            </select>
          </label>
          {approved && (
            <>
              <div>
                On the Subfleet host · <strong>{approved.configuration}</strong>
                <br />
                <code>{approved.physical_cwd}</code>
              </div>
              {!!approved.workflows.length && (
                <label>
                  Initial workflow
                  <select
                    value={workflow}
                    aria-invalid={field === 'workflow'}
                    onChange={(e) => setWorkflow(e.target.value)}
                  >
                    <option value="">None</option>
                    {approved.workflows.map((choice) => (
                      <option key={choice}>{choice}</option>
                    ))}
                  </select>
                </label>
              )}
              {workflow && !approved.workflows.includes(workflow) && (
                <div role="alert">
                  {workflow} is no longer available.{' '}
                  <Button onClick={() => setWorkflow('')}>Remove workflow</Button>
                </div>
              )}
            </>
          )}
          {recovered}
          <OperationStatus work={work} id="create" />
          <div className="sf-row">
            <Button onClick={close}>Cancel</Button>
            <Button
              onClick={() => {
                clear();
                void options.refetch();
              }}
              disabled={!work.live}
            >
              Refresh choices
            </Button>
            {approved ? (
              <Button
                type="primary"
                disabled={blocked || (!!workflow && !approved.workflows.includes(workflow))}
                onClick={start}
              >
                Start chat
              </Button>
            ) : (
              <Button
                type="primary"
                disabled={blocked || !cwd.trim() || !data?.configurations.includes(name)}
                onClick={resolve}
              >
                Review workspace
              </Button>
            )}
          </div>
        </div>
      </Modal>
    </>
  );
}
