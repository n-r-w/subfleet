import { FolderOutlined, PlusOutlined } from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import { Button, Input, Modal } from 'antd';
import { useEffect, useRef, useState } from 'react';
import { Link, useNavigate } from 'react-router';
import { ApiError, launchOptions, listDirectories, resolveWorkspace } from '../api/client';
import { taskPath } from '../state/useReview';
import type { Workbench } from '../state/useWorkbench';
import { OperationStatus } from './ManagedControls';

export function Launch({ work, dismiss }: { work: Workbench; dismiss: () => void }) {
  const [open, setOpen] = useState(false);
  const [folder, setFolder] = useState<string>();
  const [typed, setTyped] = useState<string>();
  const [hidden, setHidden] = useState(false);
  const [name, setName] = useState('');
  const [workflow, setWorkflow] = useState('');
  const [checking, setChecking] = useState(false);
  const request = useRef<AbortController | null>(null);
  const navigate = useNavigate();
  const options = useQuery({
    queryKey: ['launch-options'],
    queryFn: ({ signal }) => launchOptions(signal),
    enabled: open && work.live,
  });
  const listing = useQuery({
    queryKey: ['directories', folder, hidden],
    queryFn: ({ signal }) => listDirectories(folder, hidden, signal),
    enabled: open && work.live,
    retry: false,
    refetchOnWindowFocus: false,
  });
  const directory = listing.isSuccess && listing.fetchStatus === 'idle' ? listing.data : undefined;
  const cwd = typed ?? directory?.path ?? folder ?? '';
  const data = options.data;
  const error = work.errors.create;
  const field = error instanceof ApiError ? error.field : undefined;
  const blocked =
    !work.enabled ||
    !!work.pending('create') ||
    checking ||
    options.isFetching ||
    (typed === undefined && !directory);
  const missingWorkflow = workflow && !data?.workflows.includes(workflow);

  useEffect(() => () => request.current?.abort(), []);
  const { launchIn, setLaunchIn } = work;
  useEffect(() => {
    if (!launchIn) return;
    request.current?.abort();
    setChecking(false);
    setWorkflow('');
    setFolder(launchIn);
    setTyped(undefined);
    setOpen(true);
    setLaunchIn(undefined);
  }, [launchIn, setLaunchIn]);

  function clear() {
    request.current?.abort();
    setChecking(false);
    work.report('create');
  }
  function browse(path?: string) {
    clear();
    setFolder(path);
    setTyped(undefined);
  }
  function close() {
    setOpen(false);
    setWorkflow('');
    clear();
  }
  async function start() {
    if (!data || blocked) return;
    clear();
    const controller = new AbortController();
    request.current = controller;
    setChecking(true);
    try {
      const resolved = await resolveWorkspace(
        { cwd, configuration: name, revision: data.revision },
        controller.signal,
      );
      if (controller.signal.aborted) return;
      const receipt = await work.run({
        kind: 'create',
        body: {
          cwd: resolved.cwd,
          physical_cwd: resolved.physical_cwd,
          configuration: resolved.configuration,
          revision: resolved.revision,
          workflow: workflow || undefined,
        },
      });
      if (!receipt || controller.signal.aborted) return;
      close();
      work.acknowledgeCreation();
      dismiss();
      void navigate(taskPath(receipt.task_id));
    } catch (error) {
      if (!controller.signal.aborted) work.report('create', error as Error);
    } finally {
      if (!controller.signal.aborted) setChecking(false);
    }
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
        onClick={() => {
          browse();
          setOpen(true);
        }}
      >
        New
      </Button>
      {!open && work.pending('create') && <small>Launch pending</small>}
      {!open && recovered}
      <Modal
        open={open}
        destroyOnHidden
        centered
        width={460}
        title="New chat"
        onCancel={close}
        footer={null}
      >
        <div className="sf-launch">
          {options.error && <div role="alert">{options.error.message}</div>}
          {data && !data.configurations.length && (
            <div role="alert">
              Configure a managed orchestrator and reload config to start a chat.
            </div>
          )}
          <div className="sf-row">
            <strong>Workspace</strong>
            <label>
              <input
                type="checkbox"
                checked={hidden}
                onChange={(e) => setHidden(e.target.checked)}
              />{' '}
              Show hidden
            </label>
          </div>
          {!!data?.directories.length && (
            <section className="sf-recent" aria-label="Recent workspaces">
              <small>Recent</small>
              {data.directories.map((path) => (
                <Button
                  size="small"
                  key={path}
                  title={path}
                  aria-label={path}
                  onClick={() => browse(path)}
                >
                  {path.split('/').filter(Boolean).at(-1) || path}
                </Button>
              ))}
            </section>
          )}
          <div className="sf-browser">
            <div className="sf-path-bar">
              <Button
                size="small"
                type="text"
                aria-label="Up one folder"
                title="Up one folder"
                disabled={!directory?.parent_path || typed !== undefined}
                onClick={() => browse(directory?.parent_path)}
              >
                ↑
              </Button>
              <Input
                size="small"
                aria-label="Workspace path"
                placeholder="/path/on/subfleet/host"
                value={cwd}
                aria-invalid={field === 'cwd'}
                onChange={(e) => {
                  clear();
                  setTyped(e.target.value);
                }}
                onPressEnter={() => {
                  if (cwd) browse(cwd);
                }}
              />
            </div>
            <div className="sf-directories" key={folder}>
              {typed !== undefined ? (
                <small>Press Enter to browse this path.</small>
              ) : listing.error ? (
                !error && <div role="alert">{listing.error.message}</div>
              ) : !directory ? (
                <small>Loading folders…</small>
              ) : !directory.entries.length ? (
                <small>No subfolders</small>
              ) : (
                directory.entries.map((entry) => (
                  <button key={entry.path} type="button" onClick={() => browse(entry.path)}>
                    <FolderOutlined aria-hidden="true" />
                    <span>{entry.name}</span>
                    {entry.is_git && <b className="sf-pill">git</b>}
                  </button>
                ))
              )}
            </div>
          </div>
          <div className="sf-launch-choices">
            <label>
              Orchestrator
              <select
                value={name}
                aria-invalid={field === 'configuration' || field === 'revision'}
                onChange={(e) => {
                  clear();
                  setName(e.target.value);
                }}
              >
                <option value="">Choose configuration</option>
                {name && !data?.configurations.includes(name) && (
                  <option disabled value={name}>
                    {name} (unavailable)
                  </option>
                )}
                {data?.configurations.map((choice) => (
                  <option key={choice}>{choice}</option>
                ))}
              </select>
            </label>
            <label>
              Workflow (optional)
              <select
                value={workflow}
                aria-invalid={field === 'workflow' || !!missingWorkflow}
                onChange={(e) => {
                  clear();
                  setWorkflow(e.target.value);
                }}
              >
                <option value="">None</option>
                {missingWorkflow && (
                  <option disabled value={workflow}>
                    {workflow} (unavailable)
                  </option>
                )}
                {data?.workflows.map((choice) => (
                  <option key={choice}>{choice}</option>
                ))}
              </select>
            </label>
          </div>
          {recovered}
          <OperationStatus work={work} id="create" />
          <div className="sf-launch-footer">
            {(options.error ||
              field === 'revision' ||
              field === 'configuration' ||
              field === 'workflow' ||
              !!missingWorkflow) && (
              <Button
                type="text"
                size="small"
                className="sf-launch-refresh"
                onClick={() => {
                  clear();
                  void options.refetch();
                }}
                disabled={!work.live}
              >
                Refresh choices
              </Button>
            )}
            <Button onClick={close}>Cancel</Button>
            <Button
              type="primary"
              disabled={
                blocked || !cwd.trim() || !data?.configurations.includes(name) || !!missingWorkflow
              }
              onClick={start}
            >
              Start chat
            </Button>
          </div>
        </div>
      </Modal>
    </>
  );
}
