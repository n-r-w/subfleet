import { ReadIssue } from '../ui/ReadIssue';
import '@xterm/xterm/css/xterm.css';
import './TerminalPane.css';
import { CompressOutlined, ExpandOutlined, PlusOutlined } from '@ant-design/icons';
import { useIsMutating, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Button } from 'antd';
import { type ReactNode, useEffect, useEffectEvent, useRef, useState } from 'react';
import {
  closeWebTerminal,
  createWebTerminal,
  listWebTerminals,
  TerminalApiError,
} from '../../api/client';
import {
  type WebTerminalListResponse,
  type WebTerminalSession,
  type WorkspaceTarget,
  workspaceTargetKey,
} from '../../api/types';
import type { ThemeMode } from '../../state/theme';
import { abbreviateHomePath } from '../../utils/format';
import { CheckoutDiagnostic, checkoutMessage } from '../ui/CheckoutDiagnostic';
import { ChunkLoading } from '../ui/ChunkErrorBoundary';
import { focusWidthLabels, HeaderNavigation, IconButton } from '../ui/ViewHeader';
import { defaultGrid, type TerminalGrid, TerminalViewport } from './TerminalViewport';

/** Workbench context for the selected terminal scope. */
interface TerminalPaneProps {
  /** History while the terminal occupies the workspace. */
  historyButtons?: ReactNode;
  /** Target for resolving the canonical working directory. */
  target: WorkspaceTarget;
  /** Home directory used for display only. */
  homePath?: string;
  /** Current workbench palette. */
  themeMode: ThemeMode;
  /** Canonical scopes explicitly emptied during this Workbench visit. */
  emptiedScopes: Set<string>;
  /** Whether the terminal occupies the full workspace. */
  focusExpanded?: boolean;
  /** Whether the host offers full-width terminal layout. */
  canToggleFocus?: boolean;
  /** Changes the terminal width without remounting its viewport. */
  onToggleFocus?: () => void;
  /** Reports that the selected scope settled with no terminal sessions. */
  onSessionsEmpty?: () => void;
}

/** Labels shared by terminal states and controls. */
const labels = {
  sessions: 'Terminal sessions',
  newTab: 'New terminal tab',
  newTerminal: 'New terminal',
  empty: 'No terminal sessions open in this worktree.',
  unavailable: 'Terminal unavailable',
  retry: 'Retry',
};

/** Refresh cadence for open shells that have no active attachment in this pane. */
const INACTIVE_TERMINAL_REFRESH_MS = 4000;

/** Resolves the visible tab, falling back when no selected tab exists in this list. */
function activeTerminal(sessions: WebTerminalSession[], selected: string | undefined) {
  return sessions.find((session) => session.id === selected) ?? sessions[0];
}

/** Shared list family spanning every alias of a physical terminal pool. */
const terminalLists = { queryKey: ['webTerminals'] };

/** Operation and canonical scope captured at admission, even if the viewer later detaches. */
type TabOperation = {
  /** Canonical working directory at the start of the operation. */
  scope: string;
} & (
  | {
      /** Launches a new shell in the captured scope. */
      kind: 'create';
      /** Most recently measured grid, or the default before measurement. */
      grid: TerminalGrid;
    }
  | {
      /** Closes an existing shell tab. */
      kind: 'close';
      /** Daemon ID of the tab to close. */
      id: string;
      /** Whether this was the only tab in the scope before the close request. */
      last: boolean;
    }
);

/** Discards route-local selection and observers when the target changes. */
export default function TerminalPane(props: TerminalPaneProps) {
  return <ScopedTerminalPane key={workspaceTargetKey(props.target)} {...props} />;
}

/** Lists and mutates daemon sessions, treating targets with the same cwd as one scope. */
function ScopedTerminalPane({
  historyButtons,
  target,
  themeMode,
  homePath,
  emptiedScopes,
  focusExpanded,
  canToggleFocus,
  onToggleFocus,
  onSessionsEmpty,
}: TerminalPaneProps) {
  const client = useQueryClient();
  const [selected, select] = useState<string>();
  const query = useQuery({
    queryKey: [...terminalLists.queryKey, workspaceTargetKey(target)],
    queryFn: ({ signal }) => listWebTerminals(target, signal),
    refetchInterval: ({ state }) => {
      const sessions = state.data?.sessions ?? [];
      const activeId = activeTerminal(sessions, selected)?.id;
      return sessions.some((tab) => tab.id !== activeId && tab.status === 'running')
        ? INACTIVE_TERMINAL_REFRESH_MS
        : false;
    },
  });
  const data = query.data;
  const scope = data?.cwd;
  const canLaunch = Boolean(scope && !data?.launch_error && !query.isError);
  const grid = useRef(defaultGrid);
  const sessions = data?.sessions ?? [];
  const active = activeTerminal(sessions, selected);
  const mutationKey = ['webTerminalTabs', scope];
  const busy = useIsMutating({ mutationKey, exact: true }) > 0;
  const mutation = useMutation({
    mutationKey,
    mutationFn: async (operation: TabOperation) => {
      if (operation.kind === 'create') {
        return createWebTerminal(target, operation.grid);
      }
      await closeWebTerminal(operation.id);
      return undefined;
    },
    onSuccess: (_tab, operation) => {
      if (operation.kind === 'create') emptiedScopes.delete(operation.scope);
      else if (operation.last) emptiedScopes.add(operation.scope);
    },
    // Discard pre-mutation reads, including an alias's first read with no cached data.
    onSettled: async (_result, error, operation) => {
      await client.cancelQueries(terminalLists);
      if (!error && operation.kind === 'close') {
        // Preserve failed list status: a successful close does not restore launch eligibility.
        for (const entry of client.getQueryCache().findAll(terminalLists)) {
          const cached = entry.state.data as WebTerminalListResponse | undefined;
          if (cached?.sessions.some((tab) => tab.id === operation.id))
            entry.setState({
              data: {
                ...cached,
                sessions: cached.sessions.filter((tab) => tab.id !== operation.id),
              },
            });
        }
      }
      await client.invalidateQueries(terminalLists);
    },
  });

  function openTab() {
    if (!scope || !canLaunch || client.isMutating({ mutationKey, exact: true })) return;
    mutation.mutate(
      { kind: 'create', scope, grid: grid.current },
      {
        // A detached observer must not select the returned tab in a different route.
        onSuccess: (tab) => {
          if (tab && tab.cwd === scope) select(tab.id);
        },
      },
    );
  }
  function closeTab(id: string) {
    if (!scope || client.isMutating({ mutationKey, exact: true })) return;
    mutation.mutate({ kind: 'close', scope, id, last: sessions.length === 1 });
  }

  // Wait for a fresh scoped list, not a cached empty result from before a mutation.
  const startFirst = useEffectEvent(openTab);
  const autoStart =
    canLaunch &&
    !sessions.length &&
    !busy &&
    query.isSuccess &&
    !query.isFetching &&
    !mutation.isError &&
    !emptiedScopes.has(scope ?? '');
  useEffect(() => {
    if (autoStart) startFirst();
  }, [autoStart]);

  const reportEmpty = useEffectEvent(() => onSessionsEmpty?.());
  const settledEmpty =
    query.isSuccess && !query.isFetching && !busy && !sessions.length && !autoStart;
  useEffect(() => {
    if (settledEmpty) reportEmpty();
  }, [settledEmpty]);

  async function markExited(id: string, exitCode: number) {
    await client.cancelQueries(terminalLists);
    client.setQueriesData<WebTerminalListResponse>(terminalLists, (cached) => {
      if (!cached?.sessions.some((tab) => tab.id === id)) return cached;
      return {
        ...cached,
        sessions: cached.sessions.map((tab) =>
          tab.id === id ? { ...tab, status: 'exited', exit_code: exitCode } : tab,
        ),
      };
    });
    await client.invalidateQueries(terminalLists);
  }

  const code = query.error instanceof TerminalApiError ? query.error.code : undefined;
  const launch = query.isError ? undefined : data?.launch_error;
  const diagnostics = new Map<string, string | undefined>();
  if (mutation.error)
    diagnostics.set(
      mutation.error.message,
      mutation.error instanceof TerminalApiError ? mutation.error.code : undefined,
    );
  if (launch) diagnostics.set(launch.error, launch.code);
  return (
    <div className="sf-terminal-pane">
      {(sessions.length > 0 || focusExpanded) && (
        <div className="sf-terminal-header">
          <fieldset className="sf-terminal-tabs" aria-label={labels.sessions}>
            {sessions.map((tab) => (
              <TerminalTab
                key={tab.id}
                tab={tab}
                selected={active?.id === tab.id}
                busy={busy}
                onSelect={() => select(tab.id)}
                onClose={() => closeTab(tab.id)}
              />
            ))}
          </fieldset>
          <IconButton
            label={labels.newTab}
            icon={<PlusOutlined />}
            disabled={!canLaunch || busy}
            onClick={openTab}
          />
          {canToggleFocus && (
            <IconButton
              label={focusExpanded ? focusWidthLabels.restore : focusWidthLabels.expand}
              icon={focusExpanded ? <CompressOutlined /> : <ExpandOutlined />}
              onClick={onToggleFocus}
            />
          )}
          {historyButtons && <HeaderNavigation historyButtons={historyButtons} />}
        </div>
      )}
      {scope && (
        <code className="sf-terminal-cwd" title={scope}>
          {abbreviateHomePath(scope, homePath)}
        </code>
      )}
      {query.isError && (
        <div className="sf-terminal-alert sf-terminal-unavailable">
          <strong>{labels.unavailable}</strong>
          <ReadIssue
            query={query}
            diagnostic={
              checkoutMessage(code) ? (
                <div role="alert">
                  <CheckoutDiagnostic code={code} message={query.error.message} />
                </div>
              ) : undefined
            }
          />
        </div>
      )}
      {diagnostics.size > 0 && (
        <div className={active ? 'sf-terminal-status' : 'sf-terminal-state sf-terminal-failure'}>
          <div className="sf-terminal-alert" role="alert">
            {!query.isError && (!active || data?.launch_error) && (
              <strong>{labels.unavailable}</strong>
            )}
            {[...diagnostics].map(([message, code]) => (
              <CheckoutDiagnostic key={message} code={code} message={message} />
            ))}
          </div>

          {!active && canLaunch && mutation.isError && !query.isError && (
            <Button size="small" disabled={busy} onClick={openTab}>
              {labels.newTerminal}
            </Button>
          )}
        </div>
      )}
      {active ? (
        <TerminalViewport
          key={active.id}
          session={active}
          themeMode={themeMode}
          canLaunch={canLaunch}
          busy={busy}
          onGrid={(size) => {
            grid.current = size;
          }}
          onExit={(code) => markExited(active.id, code)}
          onNew={openTab}
          onClose={() => closeTab(active.id)}
        />
      ) : !diagnostics.size && canLaunch && scope && emptiedScopes.has(scope) && !busy ? (
        <div className="sf-terminal-state">
          <span>{labels.empty}</span>
          <Button size="small" onClick={openTab}>
            {labels.newTerminal}
          </Button>
        </div>
      ) : (
        !query.isError && !diagnostics.size && <ChunkLoading />
      )}
    </div>
  );
}

/** A selectable shell label with an independent close target. */
function TerminalTab({
  tab,
  selected,
  busy,
  onSelect,
  onClose,
}: {
  /** Session metadata, including its running or exited status. */
  tab: WebTerminalSession;
  /** Whether this tab owns the visible viewport. */
  selected: boolean;
  /** Whether a tab mutation is already running. */
  busy: boolean;
  /** Selects this shell for viewing. */
  onSelect: () => void;
  /** Closes this shell, without selecting it first. */
  onClose: () => void;
}) {
  const label = `${tab.title} · ${tab.status}`;
  const closeLabel = `Close ${tab.title}`;
  const button = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (selected) button.current?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' });
  }, [selected]);
  return (
    <div className="sf-terminal-tab" data-selected={selected}>
      <button
        type="button"
        className="sf-terminal-tab-select"
        ref={button}
        aria-label={label}
        aria-pressed={selected}
        title={label}
        onClick={onSelect}
      >
        <span className="sf-terminal-dot" data-status={tab.status} aria-hidden="true" />
        <span className="sf-terminal-tab-name">{tab.title}</span>
      </button>
      <IconButton label={closeLabel} icon="×" disabled={busy} onClick={onClose} />
    </div>
  );
}
