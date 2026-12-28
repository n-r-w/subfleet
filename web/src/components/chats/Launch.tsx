import { useQuery } from '@tanstack/react-query';
import { Button, Modal, Select } from 'antd';
import { useEffect, useState } from 'react';
import { Link, useNavigate } from 'react-router';
import {
  ApiError,
  getProject,
  getProjects,
  inspectProjectPath,
  launchOptions,
} from '../../api/client';
import { useStoredValue } from '../../state/usePreference';
import { taskDestination } from '../../state/useReview';
import type { LaunchPreset, Workbench } from '../../state/useWorkbench';
import { OperationStatus } from '../composer/ManagedControls';
import { EntityIcon } from '../ui/EntityIcon';
import { SearchSelect } from '../ui/SearchSelect';
import { ViewHeader } from '../ui/ViewHeader';
import { LaunchForm } from './LaunchForm';
import { useLaunchProvision } from './useLaunchProvision';

// Common launch controls and recovery labels.
const title = 'New chat';
const projectSeparator = ' · ';
const orchestratorLabel = 'Orchestrator';
const orchestratorSearch = 'Filter orchestrators';
const workflowLabel = 'Workflow';
const noWorkflow = 'Workflow: None';
const refreshChoices = 'Refresh choices';
const noOrchestrators = 'Configure a managed orchestrator and reload config to start a chat.';
const openCreated = 'Open new chat';
const launchPending = 'Launch pending';
const rememberedOrchestrator = 'subfleet:last-orchestrator';
const unavailable = (name: string) => `${name} unavailable.`;
const workflowUnavailable = (name: string) =>
  `Workflow ${name} is unavailable. Choose another workflow or clear it.`;

/** Shared launch dialog for project and checkout presets, with receipt recovery. */
export function Launch({
  homePath,
  work,
  dismiss,
  showNotice,
  projectSearch,
}: {
  /** Home directory used for display paths. */
  homePath?: string;
  work: Workbench;
  /** Dismisses any overlay after navigation. */
  dismiss: () => void;
  /** Keep the active sidebar informed of a pending or recovered creation. */
  showNotice: boolean;
  /** Query of the current Project View, if any. */
  projectSearch?: string;
}) {
  const preset = work.launchPreset;
  const destination = (id: string) => taskDestination(id, projectSearch ?? '');
  function close() {
    work.report('create');
    work.setLaunchPreset(undefined);
  }
  const recovered = work.local.created && (
    <Link
      to={destination(work.local.created)}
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
      {showNotice && !preset && (work.pending('create') || recovered) && (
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
          destination={destination}
          recovered={recovered || undefined}
        />
      )}
    </>
  );
}

/** Opens a top-anchored launcher for the preset's project. */
function LaunchDialog({
  work,
  homePath,
  preset,
  close,
  dismiss,
  destination,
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
  /** Destination shared by normal admission and receipt recovery. */
  destination: (id: string) => string;
  /** Recovery link for an admitted task following a lost response. */
  recovered?: React.ReactNode;
}) {
  const [checking, setChecking] = useState(false);
  const provision = useLaunchProvision();
  const { projectKey, cwd } = preset;
  const projects = useQuery({
    queryKey: ['projects'],
    queryFn: ({ signal }) => getProjects(signal),
    enabled: !!projectKey,
    retry: false,
  });
  const registeredProject = projects.data?.find(({ key }) => key === projectKey);
  const lookup = useQuery({
    queryKey: ['launchProject', projectKey, cwd],
    queryFn: async ({ signal }) => {
      const path = cwd ?? (await getProject(projectKey ?? '', signal)).root_path;
      try {
        return await inspectProjectPath(path, signal);
      } catch (error) {
        if (!cwd || !projectKey || signal.aborted) throw error;
        // Navigation may point to Git metadata; detail resolves the checkout, not registration.
        const { root_path: root } = await getProject(projectKey, signal);
        if (root === path) throw error;
        return inspectProjectPath(root, signal);
      }
    },
    enabled: !registeredProject && (!!cwd || !!projectKey) && (!projectKey || !projects.isPending),
    retry: false,
  });
  const project = registeredProject ?? lookup.data;
  const registered = !!registeredProject || !!lookup.data?.registered;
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
  const navigate = useNavigate();
  const { refetch } = options;
  useEffect(() => {
    if (work.live && (field === 'revision' || field === 'configuration' || field === 'workflow'))
      void refetch();
  }, [work.live, field, refetch]);

  function admit(id: string) {
    if (configuration) remember(configuration);
    close();
    work.acknowledgeCreation();
    dismiss();
    void navigate(destination(id));
  }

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
              {project && (
                <>
                  {projectSeparator}
                  <EntityIcon kind="project" />
                  <span className="sf-project-ellipsis" title={project.root_path}>
                    {project.name}
                  </span>
                </>
              )}
            </div>
          }
          onClose={busy ? undefined : close}
        />
      }
    >
      <LaunchForm
        work={work}
        project={project}
        registered={registered}
        preset={preset}
        homePath={homePath}
        provision={provision}
        catalog={catalog}
        setChecking={setChecking}
        configuration={configuration}
        workflow={workflow}
        busy={busy}
        onAdmitted={admit}
        close={close}
      >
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
          {choice && !choices.includes(choice) && <small role="alert">{unavailable(choice)}</small>}
          {workflow && catalog && !catalog.workflows.includes(workflow) && (
            <small role="alert">{workflowUnavailable(workflow)}</small>
          )}
          <OperationStatus work={work} id="create" />
          {recovered}
        </div>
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
