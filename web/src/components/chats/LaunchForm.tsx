import { Button } from 'antd';
import { useEffect, useEffectEvent, useRef } from 'react';
import { type launchOptions, resolveWorkspace } from '../../api/client';
import type { Project } from '../../api/types';
import type { LaunchPreset, Workbench } from '../../state/useWorkbench';
import launchStyles from './LaunchDialog.module.css';
import { LaunchWorkspace } from './LaunchWorkspace';
import type { LaunchProvision } from './useLaunchProvision';
import { useLaunchWorkspace } from './useLaunchWorkspace';

// The modal footer changes its primary action only after the checkout is ready.
const cancelLabel = 'Cancel';
const startLabel = 'Start chat';
const retryLabel = 'Retry';

/** Launch-options response used to admit a chat against the displayed revision. */
type LaunchCatalog = Awaited<ReturnType<typeof launchOptions>>;

/** Owns per-project launch inputs and submits a chat only after any required checkout is ready. */
export function LaunchForm({
  work,
  project,
  registered,
  preset,
  homePath,
  provision,
  catalog,
  setChecking,
  configuration,
  workflow,
  modelSelection,
  modelBlocked = false,
  busy,
  onAdmitted,
  close,
  children,
}: {
  work: Workbench;
  /** Project targeted by the launch preset. */
  project?: Project;
  /** The project can be addressed by its key instead of by a host path. */
  registered: boolean;
  /** Initial choices for the targeted checkout. */
  preset: LaunchPreset;
  /** Home directory used for display paths. */
  homePath?: string;
  /** Provisioning retained even if chat admission fails. */
  provision: LaunchProvision;
  /** Current orchestrator and workflow catalog. */
  catalog?: LaunchCatalog;
  /** Locks the surrounding modal while admitting the chat. */
  setChecking: (value: boolean) => void;
  /** Configured orchestrator choice. */
  configuration?: string;
  /** Optional workflow choice. */
  workflow: string;
  /** Explicit launch model/thinking override chosen from a loaded catalog. */
  modelSelection?: { model: string; thinking?: string };
  /** True while the operator must finish choosing a thinking tier before launching. */
  modelBlocked?: boolean;
  /** Prevents modifying workspace controls during submission. */
  busy: boolean;
  /** Navigates to the admitted chat. */
  onAdmitted: (id: string) => void;
  /** Dismisses New chat. */
  close: () => void;
  /** Orchestrator controls, launch feedback, and footer controls supplied by the modal. */
  children: [
    orchestrator: React.ReactNode,
    feedback: React.ReactNode,
    workflow: React.ReactNode,
    refresh: React.ReactNode,
  ];
}) {
  const workspace = useLaunchWorkspace(project, registered, preset, provision.rejection);
  const request = useRef<AbortController | null>(null);
  const submitted = useRef<string>(undefined);
  useEffect(() => () => request.current?.abort(), []);
  const provisionedWorktree =
    provision.operation?.status === 'succeeded' ? provision.operation.worktree : undefined;
  const branchConflict = workspace.occupied || workspace.localExists || workspace.nameConflict;
  const checkout =
    provisionedWorktree ?? (workspace.mode === 'existing' ? workspace.existing : undefined);
  const cwd = checkout?.path ?? (workspace.mode === 'main' ? project?.root_path : undefined);
  const canLaunch =
    !!catalog &&
    !!configuration &&
    catalog.configurations.includes(configuration) &&
    (!workflow || catalog.workflows.includes(workflow)) &&
    !modelBlocked;
  const canProvision = workspace.mode === 'new_worktree' && !!workspace.ref && !branchConflict;
  const blocked =
    !work.enabled ||
    !!work.pending('create') ||
    busy ||
    !canLaunch ||
    !project ||
    !(cwd || canProvision);

  async function submitChat(path: string, worktreeId?: string, alreadyResolved = false) {
    if (!catalog || !configuration || request.current) return;
    const controller = new AbortController();
    request.current = controller;
    work.report('create');
    setChecking(true);
    try {
      const selected = {
        cwd: path,
        configuration,
        revision: catalog.revision,
        worktree_id: worktreeId,
      };
      const resolved = alreadyResolved
        ? { ...selected, physical_cwd: path }
        : await resolveWorkspace(selected, controller.signal);
      if (controller.signal.aborted) return;
      const receipt = await work.run({
        kind: 'create',
        body: {
          ...selected,
          cwd: resolved.cwd,
          physical_cwd: resolved.physical_cwd,
          configuration: resolved.configuration,
          revision: resolved.revision,
          workflow: workflow || undefined,
          ...(modelSelection?.model
            ? { model: modelSelection.model, thinking: modelSelection.thinking || undefined }
            : {}),
        },
      });
      if (receipt && !controller.signal.aborted) onAdmitted(receipt.task_id);
    } catch (error) {
      if (!controller.signal.aborted) work.report('create', error as Error);
    } finally {
      request.current = null;
      if (!controller.signal.aborted) setChecking(false);
    }
  }

  // Provisioning success advances once; later clicks can only retry the chat request.
  const ready = provisionedWorktree;
  const operationId = provision.operation?.operation_id;
  const canAdvance = canLaunch && work.enabled && !provision.cancelRequested;
  const openProvisioned = useEffectEvent(
    (path: string, id: string) => void submitChat(path, id, true),
  );
  useEffect(() => {
    if (!ready?.id || !operationId || submitted.current === operationId || !canAdvance) return;
    submitted.current = operationId;
    openProvisioned(ready.path, ready.id);
  }, [ready, operationId, canAdvance]);

  function start() {
    if (blocked || !project) return;
    if (cwd) {
      void submitChat(cwd, checkout?.id, !!provisionedWorktree);
      return;
    }
    if (!workspace.ref) return;
    work.report('create');
    const cached =
      workspace.useCachedRefs || provision.operation?.error_code === 'git_fetch_failed';
    provision.begin({
      ...(registered ? { project_key: project.key } : { project_path: project.root_path }),
      base_ref: workspace.ref.ref,
      branch_name: workspace.directly ? undefined : workspace.branchName.trim() || undefined,
      checkout_directly: workspace.directly,
      run_setup_script: project.has_setup_script ? workspace.runSetup : undefined,
      // Fetch only when Git reported an owner; the ref namespace is not a remote name.
      fetch_before_create: !!workspace.ref.remote && !cached,
    });
  }

  const [orchestrator, feedback, workflowControl, refreshControl] = children;
  return (
    <>
      <div className={launchStyles.body}>
        {orchestrator}
        <LaunchWorkspace
          workspace={workspace}
          project={project}
          homePath={homePath}
          provision={provision}
          disabled={busy || !!work.pending('create')}
        />
        {feedback}
      </div>
      <div className={`sf-project-footer ${launchStyles.actions}`}>
        {workflowControl}
        {refreshControl}
        <span className={launchStyles.spacer} />
        <Button size="small" onClick={close} disabled={busy}>
          {cancelLabel}
        </Button>
        <Button size="small" type="primary" disabled={blocked} onClick={start}>
          {ready ? retryLabel : startLabel}
        </Button>
      </div>
    </>
  );
}
