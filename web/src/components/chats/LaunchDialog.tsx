import { useQuery } from '@tanstack/react-query';
import { Button, Modal } from 'antd';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate } from 'react-router';
import {
  ApiError,
  getProject,
  getProjects,
  inspectProjectPath,
  launchOptions,
} from '../../api/client';
import type { LaunchOptions, LaunchOrchestrator, WorkflowOption } from '../../api/types';
import { isSelectionSupported } from '../../state/modelSelection';
import { useManualRead } from '../../state/readFeedback';
import { useStoredValue } from '../../state/usePreference';
import type { LaunchPreset, Workbench } from '../../state/useWorkbench';
import { OperationStatus } from '../composer/ManagedControls';
import { EntityIcon } from '../ui/EntityIcon';
import { ReadStatus } from '../ui/ReadIssue';
import { SearchSelect } from '../ui/SearchSelect';
import { ViewHeader } from '../ui/ViewHeader';
import { WorkflowOptionRow } from '../ui/WorkflowOptionRow';
import { LaunchForm } from './LaunchForm';
import {
  initialOrchestratorPick,
  isStaticPresetUnavailable,
  LaunchModelBar,
  type OrchestratorPick,
  reconcileRefreshedPick,
} from './LaunchModelBar';
import { useLaunchProvision } from './useLaunchProvision';
import './launch-controls.css';

// Common launch controls and recovery labels.
const projectSeparator = ' · ';
const orchestratorLabel = 'Orchestrator';
const orchestratorSearch = 'Filter orchestrators';
const workflowLabel = 'Workflow';
const workflowSearch = 'Filter workflows';
const noWorkflow = 'Workflow: None';
const refreshChoices = 'Refresh choices';
const noOrchestrators = 'Configure a managed orchestrator and reload config to start a chat.';
const rememberedOrchestrator = 'subfleet:last-orchestrator';
const unavailable = (name: string) => `${name} unavailable.`;
const workflowUnavailable = (name: string) =>
  `Workflow ${name} is unavailable. Choose another workflow or clear it.`;

/** Monotonic counter isolating each New chat modal open into its own frozen launch-options read. */
let launchOpenCounter = 0;

/** Opens a top-anchored launcher for the preset's project. */
export default function LaunchDialog({
  work,
  title,
  homePath,
  preset,
  close,
  dismiss,
  destination,
  recovered,
}: {
  work: Workbench;
  /** Title shared with the host's fallback dialog. */
  title: string;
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
  const [openSeq] = useState(() => ++launchOpenCounter);
  const [checking, setChecking] = useState(false);
  const provision = useLaunchProvision();
  const { projectKey, cwd } = preset;
  const projects = useQuery({
    queryKey: ['projects'],
    queryFn: ({ signal }) => getProjects(signal),
    enabled: !!projectKey,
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
  });
  const project = registeredProject ?? lookup.data;
  const registered = !!registeredProject || !!lookup.data?.registered;
  const options = useQuery({
    queryKey: ['launch-options', openSeq],
    queryFn: ({ signal }) => launchOptions(signal),
    enabled: work.live,
    refetchOnWindowFocus: false,
  });
  // Freeze the first completed response per modal open so background refreshes never shift controls.
  const [snapshot, setSnapshot] = useState<LaunchOptions>();
  const snapshotRef = useRef<LaunchOptions | undefined>(undefined);
  snapshotRef.current = snapshot;
  useEffect(() => {
    if (!snapshot && options.data) {
      snapshotRef.current = options.data;
      setSnapshot(options.data);
    }
  }, [snapshot, options.data]);

  const catalog = snapshot;
  const [last, remember] = useStoredValue(rememberedOrchestrator, '', String);
  const [choice, setChoice] = useState<string>();
  const [workflow, setWorkflow] = useState('');
  const [picks, setPicks] = useState<Record<string, OrchestratorPick>>({});
  const picksRef = useRef<Record<string, OrchestratorPick>>({});
  picksRef.current = picks;
  const choices = catalog?.configurations ?? [];
  const configuration = choice ?? (choices.includes(last) ? last : choices[0]);
  const activeOrch = catalog?.orchestrators?.find((item) => item.name === configuration);
  const activePick =
    (configuration ? picks[configuration] : undefined) ?? initialOrchestratorPick(activeOrch);
  const hasCatalog = Boolean(activeOrch && activeOrch.models.length > 0);
  const pickValid = Boolean(activeOrch && isSelectionSupported(activeOrch.models, activePick));
  const staticUnavailable = isStaticPresetUnavailable(activeOrch);
  const modelBlocked =
    hasCatalog &&
    (Boolean(activePick.choosing) ||
      Boolean(activePick.required) ||
      (staticUnavailable && !pickValid));
  const modelSelection =
    hasCatalog && !activePick.choosing && !activePick.implicit && pickValid
      ? { model: activePick.model, thinking: activePick.thinking || undefined }
      : undefined;

  const workflowItems = useMemo<WorkflowOption[]>(
    () => catalog?.workflow_options ?? [],
    [catalog?.workflow_options],
  );
  const workflowMap = useMemo(
    () => new Map(workflowItems.map((item) => [item.id, item])),
    [workflowItems],
  );

  const field = work.errors.create instanceof ApiError ? work.errors.create.field : undefined;
  const busy = checking || provision.running;
  const navigate = useNavigate();
  const { refetch } = options;

  const refreshSnapshot = useCallback(async () => {
    const result = await refetch();
    if (result.data && !result.error) {
      snapshotRef.current = result.data;
      picksRef.current = {};
      setSnapshot(result.data);
      setPicks({});
    }
    return result;
  }, [refetch]);

  const manual = useManualRead(refreshSnapshot);
  useEffect(() => {
    if (work.live && (field === 'revision' || field === 'configuration' || field === 'workflow'))
      void refreshSnapshot();
  }, [work.live, field, refreshSnapshot]);

  const handlePickChange = useCallback((name: string, next: OrchestratorPick) => {
    picksRef.current = { ...picksRef.current, [name]: next };
    setPicks((prev) => ({ ...prev, [name]: next }));
  }, []);

  const handleOrchestratorRefreshed = useCallback((updated: LaunchOrchestrator) => {
    const prevSnapshot = snapshotRef.current;
    const prevOrch = prevSnapshot?.orchestrators?.find((item) => item.name === updated.name);
    const latestPick = picksRef.current[updated.name] ?? initialOrchestratorPick(prevOrch);
    const reconciled = reconcileRefreshedPick(updated, latestPick, prevOrch);

    if (prevSnapshot) {
      const list = prevSnapshot.orchestrators ?? [];
      const exists = list.some((item) => item.name === updated.name);
      const nextSnapshot: LaunchOptions = {
        ...prevSnapshot,
        orchestrators: exists
          ? list.map((item) => (item.name === updated.name ? updated : item))
          : [...list, updated],
      };
      snapshotRef.current = nextSnapshot;
      setSnapshot(nextSnapshot);
    }
    picksRef.current = { ...picksRef.current, [updated.name]: reconciled.pick };
    setPicks((prev) => ({ ...prev, [updated.name]: reconciled.pick }));
    return reconciled.notice;
  }, []);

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
        modelSelection={modelSelection}
        modelBlocked={modelBlocked}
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
          {catalog && (
            <LaunchModelBar
              openSeq={openSeq}
              revision={catalog.revision}
              orchestrator={activeOrch}
              pick={activePick}
              live={work.live}
              busy={busy}
              onPickChange={handlePickChange}
              onOrchestratorRefreshed={handleOrchestratorRefreshed}
            />
          )}
        </div>
        <div className="sf-launch-notes" aria-live="polite">
          {lookup.error && <small role="alert">{lookup.error.message}</small>}
          {options.error &&
            (options.error === manual.failure ? (
              <small role="alert">{options.error.message}</small>
            ) : (
              <ReadStatus stale={!!catalog} />
            ))}
          {catalog && !choices.length && <small role="alert">{noOrchestrators}</small>}
          {choice && !choices.includes(choice) && <small role="alert">{unavailable(choice)}</small>}
          {workflow && catalog && !catalog.workflows.includes(workflow) && (
            <small role="alert">{workflowUnavailable(workflow)}</small>
          )}
          <OperationStatus work={work} id="create" />
          {recovered}
        </div>
        {catalog && (!!workflowItems.length || workflow) && (
          <SearchSelect
            aria-label={workflowLabel}
            size="small"
            allowClear
            placeholder={noWorkflow}
            searchPlaceholder={workflowSearch}
            popupMatchSelectWidth={false}
            classNames={{ popup: { root: 'sf-workflow-select-popup' } }}
            listHeight={240}
            value={workflow || undefined}
            disabled={busy}
            status={workflow && !catalog.workflows.includes(workflow) ? 'error' : undefined}
            onChange={(value) => {
              work.report('create');
              setWorkflow(value ?? '');
            }}
            options={workflowItems.map((item) => ({
              value: item.id,
              label: item.id,
              searchText: item.description ? `${item.id} ${item.description}` : item.id,
            }))}
            renderOption={(opt) => (
              <WorkflowOptionRow
                id={opt.value}
                description={workflowMap.get(opt.value)?.description ?? ''}
              />
            )}
          />
        )}
        {(!catalog || !!options.error) && (
          <Button
            type="text"
            size="small"
            disabled={!work.live || busy || options.isFetching}
            loading={options.isFetching}
            onClick={() => void manual.refresh()}
          >
            {refreshChoices}
          </Button>
        )}
      </LaunchForm>
    </Modal>
  );
}
