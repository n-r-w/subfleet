import { DownOutlined, PlusOutlined } from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import { Button, Modal, Popover, Select } from 'antd';
import { useEffect, useState } from 'react';
import { Link, useNavigate } from 'react-router';
import {
  ApiError,
  getProject,
  getProjects,
  inspectProjectPath,
  launchOptions,
  WorkspaceApiError,
} from '../../api/client';
import type { Project, ProjectInspection } from '../../api/types';
import { useStoredValue } from '../../state/usePreference';
import { taskPath } from '../../state/useReview';
import type { LaunchPreset, Workbench } from '../../state/useWorkbench';
import { OperationStatus } from '../composer/ManagedControls';
import { EntityIcon } from '../ui/EntityIcon';
import { SearchSelect } from '../ui/SearchSelect';
import { IconButton, ViewHeader } from '../ui/ViewHeader';
import { LaunchBrowser } from './LaunchBrowser';
import { LaunchForm } from './LaunchForm';
import { useLaunchProvision } from './useLaunchProvision';

// Common launch controls and recovery labels.
const title = 'New chat';
const switchProject = 'Switch project';
const chooseProject = 'Choose project';
const browseFolder = 'Browse folder…';
const orchestratorLabel = 'Orchestrator';
const orchestratorSearch = 'Filter orchestrators';
const workflowLabel = 'Workflow';
const noWorkflow = 'Workflow: None';
const retryLabel = 'Retry';
const refreshChoices = 'Refresh choices';
const noOrchestrators = 'Configure a managed orchestrator and reload config to start a chat.';
const openCreated = 'Open new chat';
const launchPending = 'Launch pending';
const rememberedOrchestrator = 'subfleet:last-orchestrator';
const unavailable = (name: string) => `${name} unavailable.`;
const workflowUnavailable = (name: string) =>
  `Workflow ${name} is unavailable. Choose another workflow or clear it.`;

/** Sidebar launch trigger and shared entry point for all checkout presets. */
export function Launch({
  homePath,
  work,
  dismiss,
  showTrigger,
}: {
  /** Home directory used for display paths. */
  homePath?: string;
  work: Workbench;
  /** Dismisses any overlay after navigation. */
  dismiss: () => void;
  /** Sidebar launch chrome is hidden in Archive, but presets can still open the modal. */
  showTrigger: boolean;
}) {
  const preset = work.launchPreset;
  function close() {
    work.report('create');
    work.setLaunchPreset(undefined);
  }
  function open() {
    work.report('create');
    work.setLaunchPreset({});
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
      {openCreated}
    </Link>
  );
  return (
    <>
      {showTrigger && (
        <IconButton label={title} disabled={!work.live} icon={<PlusOutlined />} onClick={open} />
      )}
      {showTrigger && !preset && (work.pending('create') || recovered) && (
        <div className="sf-launch-notice">
          {work.pending('create') && <small>{launchPending}</small>}
          {recovered}
        </div>
      )}
      {preset && (
        <LaunchDialog
          work={work}
          homePath={homePath}
          preset={preset}
          close={close}
          dismiss={dismiss}
          recovered={recovered || undefined}
        />
      )}
    </>
  );
}

/** A single top-anchored modal containing both the launcher and its folder browser. */
function LaunchDialog({
  work,
  homePath,
  preset,
  close,
  dismiss,
  recovered,
}: {
  work: Workbench;
  /** Home directory used for display paths. */
  homePath?: string;
  /** Initial choices supplied by the originating action. */
  preset: LaunchPreset;
  /** Closes this modal and clears transient launch feedback. */
  close: () => void;
  /** Dismisses project navigation on successful chat creation. */
  dismiss: () => void;
  /** Recovery link for an admitted task following a lost response. */
  recovered?: React.ReactNode;
}) {
  const [picked, setPicked] = useState<
    { key: string } | { project: Project; registered: boolean }
  >();
  const [initialKey, setInitialKey] = useState<string>();
  const [browsing, setBrowsing] = useState(false);
  const [pickerOpen, setPickerOpen] = useState(false);
  const [checking, setChecking] = useState(false);
  const provision = useLaunchProvision();
  const projects = useQuery({
    queryKey: ['projects'],
    queryFn: ({ signal }) => getProjects(signal),
    retry: false,
  });
  const [projectKey, cwd] = [preset.projectKey, preset.cwd];
  // Pin the first available default before the form renders; later lists supply metadata only.
  const initialProject = projectKey
    ? projects.data?.find(({ key }) => key === projectKey)
    : !cwd
      ? projects.data?.[0]
      : undefined;
  if (!initialKey && !picked && initialProject) setInitialKey(initialProject.key);
  const selectedKey = picked
    ? 'key' in picked
      ? picked.key
      : picked.project.key
    : (projectKey ?? initialKey);
  const registeredProject = projects.data?.find(({ key }) => key === selectedKey);
  const lookup = useQuery({
    queryKey: ['launchProject', projectKey, cwd],
    queryFn: async ({ signal }) => {
      if (projectKey) {
        try {
          return { project: await getProject(projectKey, signal), registered: true };
        } catch (error) {
          if (!cwd || !(error instanceof WorkspaceApiError) || error.status !== 404) throw error;
        }
      }
      const project = await inspectProjectPath(cwd ?? '', signal);
      return { project, registered: project.registered };
    },
    enabled:
      !picked &&
      !projects.isPending &&
      !initialKey &&
      !registeredProject &&
      (!!projectKey || !!cwd),
    retry: false,
  });
  const project =
    registeredProject ??
    (picked
      ? 'project' in picked
        ? picked.project
        : undefined
      : !initialKey
        ? lookup.data?.project
        : undefined);
  const registered =
    !!registeredProject ||
    (picked && 'project' in picked
      ? picked.registered
      : !initialKey && !picked && !!lookup.data?.registered);
  const options = useQuery({
    queryKey: ['launch-options'],
    queryFn: ({ signal }) => launchOptions(signal),
    enabled: work.live,
    retry: false,
  });
  const catalog = options.data;
  const [last, remember] = useStoredValue(rememberedOrchestrator, '', String);
  const [choice, setChoice] = useState<string>();
  const [workflow, setWorkflow] = useState('');
  const choices = catalog?.configurations ?? [];
  const configuration = choice ?? (choices.includes(last) ? last : choices[0]);
  const field = work.errors.create instanceof ApiError ? work.errors.create.field : undefined;
  const busy = checking || provision.running;
  const lockTarget =
    busy || provision.operation?.status === 'succeeded' || !!work.pending('create');
  const navigate = useNavigate();
  const { refetch } = options;
  useEffect(() => {
    if (work.live && (field === 'revision' || field === 'configuration' || field === 'workflow'))
      void refetch();
  }, [work.live, field, refetch]);

  function select(project: Project, registered: boolean) {
    work.report('create');
    provision.reset();
    // An inspected directory may be registered without appearing in the project list yet.
    setPicked(
      registered && projects.data?.some(({ key }) => key === project.key)
        ? { key: project.key }
        : { project, registered },
    );
    setPickerOpen(false);
    setBrowsing(false);
  }

  function admit(id: string) {
    if (configuration) remember(configuration);
    close();
    work.acknowledgeCreation();
    dismiss();
    void navigate(taskPath(id));
  }

  const selector = (
    <Popover
      trigger="click"
      placement="bottomLeft"
      open={pickerOpen}
      onOpenChange={setPickerOpen}
      content={
        <div className="sf-launch-project-menu">
          {projects.error && (
            <small role="alert">
              {projects.error.message}{' '}
              <Button size="small" type="text" onClick={() => void projects.refetch()}>
                {retryLabel}
              </Button>
            </small>
          )}
          {projects.data?.map((row) => (
            <button
              type="button"
              className="sf-project-pick"
              aria-pressed={project?.key === row.key}
              key={row.key}
              title={row.root_path}
              onClick={() => select(row, true)}
            >
              <EntityIcon kind="project" /> <span className="sf-project-ellipsis">{row.name}</span>
            </button>
          ))}
          <Button
            type="text"
            size="small"
            onClick={() => {
              setPickerOpen(false);
              setBrowsing(true);
            }}
          >
            {browseFolder}
          </Button>
        </div>
      }
    >
      <button
        type="button"
        className="sf-launch-project-pill"
        aria-label={switchProject}
        aria-expanded={pickerOpen}
        title={project?.root_path}
        disabled={lockTarget || browsing}
      >
        <EntityIcon kind="project" />
        <span className="sf-project-ellipsis">{project?.name ?? chooseProject}</span>
        <DownOutlined />
      </button>
    </Popover>
  );

  return (
    <Modal
      open
      className="sf-project-dialog sf-launch-dialog"
      width={620}
      closable={false}
      keyboard={!busy}
      mask={{ closable: !busy }}
      onCancel={close}
      footer={null}
      title={
        <ViewHeader
          heading={
            <div className="sf-launch-heading">
              <strong>{title}</strong>
              {selector}
            </div>
          }
          onClose={busy ? undefined : close}
        />
      }
    >
      <LaunchForm
        key={`${selectedKey ?? project?.key ?? ''}:${picked ? 'picked' : 'initial'}`}
        work={work}
        project={project}
        registered={registered}
        preset={picked ? {} : preset}
        homePath={homePath}
        provision={provision}
        catalog={catalog}
        setChecking={setChecking}
        configuration={configuration}
        workflow={workflow}
        busy={busy}
        onAdmitted={admit}
        close={close}
        browsing={browsing}
      >
        {browsing ? (
          <LaunchBrowser
            initialPath={project?.root_path ?? preset.cwd}
            homePath={homePath}
            recent={catalog?.directories ?? []}
            onBack={() => setBrowsing(false)}
            onSelect={(value: ProjectInspection) => select(value, value.registered)}
          />
        ) : (
          <>
            <div className="sf-launch-field">
              <strong>{orchestratorLabel}</strong>
              {choices.length <= 4 ? (
                <fieldset className="sf-launch-orchestrators" aria-label={orchestratorLabel}>
                  {choices.map((name) => (
                    <Button
                      key={name}
                      title={name}
                      type="text"
                      size="small"
                      aria-pressed={name === configuration}
                      disabled={busy}
                      onClick={() => {
                        work.report('create');
                        setChoice(name);
                      }}
                    >
                      {name}
                    </Button>
                  ))}
                </fieldset>
              ) : (
                <SearchSelect
                  aria-label={orchestratorLabel}
                  searchPlaceholder={orchestratorSearch}
                  size="small"
                  listHeight={220}
                  disabled={busy}
                  value={configuration}
                  onChange={(name) => {
                    work.report('create');
                    setChoice(name);
                  }}
                  options={choices.map((name) => ({ value: name, label: name }))}
                />
              )}
            </div>
            <div className="sf-launch-notes" aria-live="polite">
              {lookup.error && <small role="alert">{lookup.error.message}</small>}
              {options.error && <small role="alert">{options.error.message}</small>}
              {catalog && !choices.length && <small role="alert">{noOrchestrators}</small>}
              {choice && !choices.includes(choice) && (
                <small role="alert">{unavailable(choice)}</small>
              )}
              {workflow && catalog && !catalog.workflows.includes(workflow) && (
                <small role="alert">{workflowUnavailable(workflow)}</small>
              )}
              <OperationStatus work={work} id="create" />
              {recovered}
            </div>
          </>
        )}
        {catalog && (!!catalog.workflows.length || workflow) && (
          <Select
            aria-label={workflowLabel}
            size="small"
            allowClear
            placeholder={noWorkflow}
            value={workflow || undefined}
            disabled={busy}
            status={workflow && !catalog.workflows.includes(workflow) ? 'error' : undefined}
            onChange={(value) => {
              work.report('create');
              setWorkflow(value ?? '');
            }}
            options={catalog.workflows.map((value) => ({ value, label: value }))}
          />
        )}
        {(!catalog || !!options.error) && (
          <Button
            type="text"
            size="small"
            disabled={!work.live || busy}
            onClick={() => void refetch()}
          >
            {refreshChoices}
          </Button>
        )}
      </LaunchForm>
    </Modal>
  );
}
