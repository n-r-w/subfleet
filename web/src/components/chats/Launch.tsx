import { ArrowUpOutlined, PlusOutlined } from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import { Button, Input, Modal, Select } from 'antd';
import { useEffect, useRef, useState } from 'react';
import { Link, useNavigate } from 'react-router';
import { ApiError, launchOptions, listDirectories, resolveWorkspace } from '../../api/client';
import { useStoredValue } from '../../state/usePreference';
import { taskPath } from '../../state/useReview';
import type { Workbench } from '../../state/useWorkbench';
import { abbreviateHomePath } from '../../utils/format';
import { OperationStatus } from '../composer/ManagedControls';
import { EntityIcon } from '../ui/EntityIcon';
import { SearchSelect } from '../ui/SearchSelect';
import { IconButton } from '../ui/ViewHeader';

export function Launch({
  homePath,
  work,
  dismiss,
}: {
  homePath?: string;
  work: Workbench;
  dismiss: () => void;
}) {
  const [open, setOpen] = useState(false);
  const [folder, setFolder] = useState<string>();
  const [typed, setTyped] = useState<string>();
  const [hidden, setHidden] = useState(false);
  const [last, remember] = useStoredValue('subfleet:last-orchestrator', '', String);
  const [choice, setChoice] = useState<string>();
  const [tab, setTab] = useState<'recent' | 'browse'>();
  const [filter, setFilter] = useState('');
  const [workflow, setWorkflow] = useState('');
  const [checking, setChecking] = useState(false);
  const request = useRef<AbortController | null>(null);
  const navigate = useNavigate();
  const options = useQuery({
    queryKey: ['launch-options'],
    queryFn: ({ signal }) => launchOptions(signal),
    enabled: open && work.live,
  });
  const data = options.data;
  const configurations = data?.configurations ?? [];
  const name = choice ?? (configurations.includes(last) ? last : configurations[0]);
  const recent = data?.directories ?? [];
  const browsing = tab ? tab === 'browse' : !!data && !recent.length;
  const search = filter.trim().toLowerCase();
  const matches = search
    ? recent.filter(
        (path) =>
          path.toLowerCase().includes(search) ||
          abbreviateHomePath(path, homePath).toLowerCase().includes(search),
      )
    : recent;
  const listing = useQuery({
    queryKey: ['directories', folder, hidden],
    queryFn: ({ signal }) => listDirectories(folder, hidden, signal),
    enabled: open && work.live && browsing && typed === undefined,
    retry: false,
    refetchOnWindowFocus: false,
  });
  const directory = listing.isSuccess && listing.fetchStatus === 'idle' ? listing.data : undefined;
  const home = directory?.home_path || homePath;
  const path = typed ?? (browsing ? directory?.path : undefined) ?? folder ?? '';
  const cwd =
    home && (path === '~' || path.startsWith('~/'))
      ? home.replace(/\/$/, '') + path.slice(1) || '/'
      : path;
  const error = work.errors.create;
  const field = error instanceof ApiError ? error.field : undefined;
  const blocked =
    !work.enabled ||
    !!work.pending('create') ||
    checking ||
    options.isFetching ||
    (browsing && typed === undefined && !directory);
  const missingWorkflow = workflow && !data?.workflows.includes(workflow);

  // Refresh rejected choices without changing the submitted selection or retrying creation.
  const { refetch } = options;
  useEffect(() => {
    if (
      open &&
      work.live &&
      (field === 'revision' || field === 'configuration' || field === 'workflow')
    )
      void refetch();
  }, [open, work.live, field, refetch]);

  useEffect(() => () => request.current?.abort(), []);
  const { launchIn, setLaunchIn } = work;
  useEffect(() => {
    if (!launchIn) return;
    request.current?.abort();
    setChecking(false);
    setWorkflow('');
    setTab('browse');
    setFilter('');
    setChoice(undefined);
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
  function selectOrchestrator(value: string) {
    clear();
    setChoice(value);
  }
  function selectPath(mode: 'browse' | 'recent' | undefined, path?: string) {
    clear();
    setTab(mode);
    setFolder(path);
    setTyped(undefined);
  }
  function close() {
    setOpen(false);
    setWorkflow('');
    clear();
  }
  async function start() {
    if (!data || !name || blocked) return;
    clear();
    const controller = new AbortController();
    request.current = controller;
    setChecking(true);
    setChoice(name);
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
      remember(resolved.configuration);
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
      <IconButton
        label="New chat"
        disabled={!work.live}
        icon={<PlusOutlined />}
        onClick={() => {
          setChoice(undefined);
          setFilter('');
          selectPath(undefined);
          setOpen(true);
        }}
      />
      {!open && (work.pending('create') || recovered) && (
        <div className="sf-launch-notice">
          {work.pending('create') && <small>Launch pending</small>}
          {recovered}
        </div>
      )}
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
          {!!configurations.length && (
            <div className="sf-orchestrators">
              <strong>Orchestrator</strong>
              {choice && !configurations.includes(choice) && (
                <div role="alert">Orchestrator {choice} unavailable.</div>
              )}
              {configurations.length <= 4 ? (
                <fieldset aria-label="Orchestrator">
                  {configurations.map((value) => (
                    <Button
                      key={value}
                      title={value}
                      size="small"
                      type="text"
                      aria-pressed={value === name}
                      onClick={() => selectOrchestrator(value)}
                    >
                      {value}
                    </Button>
                  ))}
                </fieldset>
              ) : (
                <SearchSelect
                  aria-label="Orchestrator"
                  searchPlaceholder="Filter orchestrators"
                  size="small"
                  listHeight={220}
                  aria-invalid={field === 'configuration' || field === 'revision'}
                  value={name}
                  onChange={selectOrchestrator}
                  options={configurations.map((value) => ({ value, label: value }))}
                />
              )}
            </div>
          )}
          {data && (
            <div className="sf-row">
              <div className="sf-directory-modes sf-tabs">
                <Button
                  type="text"
                  size="small"
                  className="sf-tab"
                  aria-pressed={!browsing}
                  onClick={() => selectPath('recent', cwd || undefined)}
                >
                  Recent
                  {recent.length > 1 && <span className="sf-count">{recent.length}</span>}
                </Button>
                <Button
                  type="text"
                  size="small"
                  className="sf-tab"
                  aria-pressed={browsing}
                  onClick={() => selectPath('browse', cwd || undefined)}
                >
                  Browse
                </Button>
              </div>
              {browsing && (
                <label>
                  <input
                    type="checkbox"
                    checked={hidden}
                    onChange={(e) => setHidden(e.target.checked)}
                  />{' '}
                  Show hidden
                </label>
              )}
            </div>
          )}
          {data && !browsing && (
            <>
              <Input
                size="small"
                allowClear
                placeholder="Filter recent projects…"
                aria-label="Filter recent projects"
                value={filter}
                onChange={(e) => setFilter(e.target.value)}
              />
              <section
                className="sf-directories"
                data-long={recent.length > 7}
                aria-label="Recent workspaces"
              >
                {!matches.length && (
                  <small>{recent.length ? 'No matching projects' : 'No recent projects'}</small>
                )}
                {matches.map((path) => (
                  <button
                    type="button"
                    key={path}
                    title={path}
                    aria-label={path}
                    aria-pressed={cwd === path}
                    onClick={() => selectPath('recent', path)}
                  >
                    <EntityIcon kind="project" />
                    <strong>{path.split('/').filter(Boolean).at(-1) || path}</strong>
                    <small>
                      {abbreviateHomePath(path.slice(0, path.lastIndexOf('/')) || '/', homePath)}
                    </small>
                  </button>
                ))}
              </section>
            </>
          )}
          {browsing && (
            <>
              <div className="sf-path-bar">
                <Button
                  size="small"
                  icon={<ArrowUpOutlined />}
                  aria-label="Up one folder"
                  title="Up one folder"
                  disabled={!directory?.parent_path || typed !== undefined}
                  onClick={() => selectPath('browse', directory?.parent_path)}
                />
                <Input
                  size="small"
                  aria-label="Workspace path"
                  placeholder="~/path/to/project"
                  title={cwd}
                  value={typed ?? abbreviateHomePath(cwd, home)}
                  aria-invalid={field === 'cwd'}
                  onChange={(e) => {
                    clear();
                    setTyped(e.target.value);
                  }}
                  onPressEnter={() => {
                    if (cwd) selectPath('browse', cwd);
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
                    <button
                      key={entry.path}
                      type="button"
                      onClick={() => selectPath('browse', entry.path)}
                    >
                      <EntityIcon kind="project" />
                      <span>{entry.name}</span>
                      {entry.is_git && <b className="sf-pill">git</b>}
                    </button>
                  ))
                )}
              </div>
            </>
          )}
          {!browsing && cwd && (
            <code className="sf-selected" title={cwd}>
              Selected: {abbreviateHomePath(cwd, homePath)}
            </code>
          )}
          {missingWorkflow && (
            <div role="alert">
              Workflow {workflow} unavailable.{' '}
              <Button
                type="text"
                size="small"
                onClick={() => {
                  clear();
                  setWorkflow('');
                }}
              >
                Clear
              </Button>
            </div>
          )}
          {recovered}
          <OperationStatus work={work} id="create" />
          <div className="sf-launch-footer">
            {!!data?.workflows.length && (
              <Select
                size="small"
                aria-label="Workflow"
                allowClear
                placeholder="Workflow: None"
                aria-invalid={field === 'workflow' || !!missingWorkflow}
                value={workflow || undefined}
                onChange={(value) => {
                  clear();
                  setWorkflow(value ?? '');
                }}
                options={data.workflows.map((value) => ({ value, label: value }))}
              />
            )}
            {(!data || !!options.error || !configurations.length || !!missingWorkflow) && (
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
            <Button size="small" onClick={close}>
              Cancel
            </Button>
            <Button
              type="primary"
              size="small"
              disabled={
                blocked ||
                !cwd.trim() ||
                !name ||
                !configurations.includes(name) ||
                !!missingWorkflow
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
