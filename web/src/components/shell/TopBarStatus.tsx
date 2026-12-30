import { Button, Popover } from 'antd';
import { useEffect, useRef, useState } from 'react';
import type { ActiveAgent, FleetActivity } from '../../api/types';
import type { StreamConnectionState } from '../../state/useWebStream';
import { detachedCheckoutLabel, formatCount, taskCardTitle } from '../../utils/format';
import { ActiveSubagentCount, EntityIcon, WorktreeLabel } from '../ui/EntityIcon';
import { usePopconfirmEscape } from '../ui/usePopconfirmEscape';
import { IconButton } from '../ui/ViewHeader';
import { WorkflowBadge } from '../ui/WorkflowBadge';

// Accessible labels, nouns, and copy shared by the TopBar connection and global activity controls.
const CONNECTED_LABEL = 'Connected';
const RECONNECTING_LABEL = 'Reconnecting…';
const RECONNECT_LABEL = 'Reconnect';
const RECONNECT_TITLE = 'Connection lost. Showing cached data. Click to reconnect.';
const ACTIVE_AGENTS_LABEL = 'Active agents';
const NO_ACTIVE_AGENTS_LABEL = 'No active agents';
const IDLE_LABEL = 'Idle';
const EMPTY_ACTIVITY_MESSAGE = 'No running chats or subagents.';
const EXTERNAL_SESSION_LABEL = 'External session';
const CHAT_SINGULAR = 'chat';
const CHAT_PLURAL = 'chats';
const SUBAGENT_SINGULAR = 'subagent';
const SUBAGENT_PLURAL = 'subagents';
const REMOVED_SUFFIX = ' (removed)';

/** Summarizes running root chats and active subagents, omitting zero categories when active. */
function formatActivityBreakdown(runningChats: number, activeSubagents: number): string {
  const parts: string[] = [];
  if (runningChats > 0) parts.push(formatCount(runningChats, CHAT_SINGULAR, CHAT_PLURAL));
  if (activeSubagents > 0) {
    parts.push(formatCount(activeSubagents, SUBAGENT_SINGULAR, SUBAGENT_PLURAL));
  }
  return parts.length > 0 ? parts.join(' · ') : IDLE_LABEL;
}

/** Renders the connected Wi-Fi glyph matched in geometry to WifiOffIcon. */
function WifiIcon() {
  return (
    <svg
      width="16"
      height="16"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.9"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <path d="M2 8.82a15 15 0 0 1 20 0" />
      <path d="M5 12.86a10 10 0 0 1 14 0" />
      <path d="M8.5 16.5a5 5 0 0 1 7 0" />
      <circle cx="12" cy="20" r="1.15" fill="currentColor" stroke="none" />
    </svg>
  );
}

/** Renders the disconnected crossed Wi-Fi glyph matched in geometry to WifiIcon. */
function WifiOffIcon() {
  return (
    <svg
      width="16"
      height="16"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.9"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <path d="M2 2 22 22" />
      <path d="M8.5 16.5a5 5 0 0 1 7 0" />
      <path d="M2 8.82a15 15 0 0 1 4.17-2.65" />
      <path d="M10.66 5c4.01-.36 8.14.9 11.34 3.76" />
      <path d="M16.85 11.25a10 10 0 0 1 2.22 1.68" />
      <path d="M5 12.86a10 10 0 0 1 5.17-2.89" />
      <circle cx="12" cy="20" r="1.15" fill="currentColor" stroke="none" />
    </svg>
  );
}

/** Renders the pulse waveform glyph representing daemon-wide agent activity. */
function ActivityIcon({
  pulsing,
}: {
  /** Applies gentle pulse animation while agents are active. */
  pulsing: boolean;
}) {
  return (
    <svg
      className={pulsing ? 'sf-activity-pulse-svg' : undefined}
      width="16"
      height="16"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.9"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <path d="M22 12h-4l-3 9L9 3l-3 9H2" />
    </svg>
  );
}

/** Renders one clickable active task row inside the global activity popover. */
function ActivityItemRow({
  item,
  current,
  onSelect,
}: {
  /** Active task metadata from the daemon-wide activity summary. */
  item: ActiveAgent;
  /** Whether this task is currently open in the main pane. */
  current: boolean;
  /** Navigates to the chosen task and closes the popover. */
  onSelect: (item: ActiveAgent) => void;
}) {
  const title = taskCardTitle(item);
  const branchLabel = item.worktree ? (item.worktree.branch ?? detachedCheckoutLabel) : undefined;
  const branchTitle =
    item.worktree && branchLabel
      ? item.worktree.removed
        ? `${branchLabel}${REMOVED_SUFFIX}`
        : branchLabel
      : undefined;
  return (
    <li>
      <button
        type="button"
        className="sf-activity-pop-item"
        aria-current={current ? 'true' : undefined}
        onClick={() => onSelect(item)}
      >
        <span className="sf-activity-pop-icon">
          {item.kind === 'managed' ? (
            <EntityIcon
              kind="chat"
              callState={item.running_chat ? 'pending' : undefined}
              data-state={item.running_chat ? 'working' : undefined}
            />
          ) : (
            <EntityIcon kind="external" />
          )}
        </span>
        <span className="sf-activity-pop-body">
          <span className="sf-activity-pop-row1">
            <span className="sf-activity-pop-name" title={title.label}>
              {title.untitled ? <em>{title.label}</em> : title.label}
            </span>
            {item.active_subagents > 0 && <ActiveSubagentCount count={item.active_subagents} />}
          </span>
          <span className="sf-activity-pop-meta">
            <span className="sf-activity-pop-project" title={item.project_name}>
              {item.project_name}
            </span>
            {item.worktree && branchLabel && (
              <>
                <span aria-hidden="true">·</span>
                <span className="sf-activity-pop-wt" title={branchTitle}>
                  <WorktreeLabel>
                    <span className="sf-activity-pop-wt-label">
                      {item.worktree.removed ? <del>{branchLabel}</del> : branchLabel}
                    </span>
                  </WorktreeLabel>
                </span>
              </>
            )}
            {item.workflow ? (
              <>
                <span aria-hidden="true">·</span>
                <span className="sf-activity-pop-wf">
                  <WorkflowBadge
                    workflow={item.workflow.workflow_id}
                    stage={item.workflow.stage_id}
                    title={`${item.workflow.workflow_id} · ${item.workflow.stage_id}`}
                  />
                </span>
              </>
            ) : (
              item.kind === 'external' && (
                <>
                  <span aria-hidden="true">·</span>
                  <span>{EXTERNAL_SESSION_LABEL}</span>
                </>
              )
            )}
          </span>
        </span>
      </button>
    </li>
  );
}

/** Props for the left-side TopBar connection and global agent activity controls. */
export interface TopBarStatusProps {
  /** Live stream state governing connection display and activity visibility. */
  connectionState: StreamConnectionState;
  /** Unfiltered daemon-wide active agent summary when loaded. */
  activity?: FleetActivity;
  /** Currently selected task ID for highlighting the active row in the popover. */
  selectedTaskId?: string;
  /** Reopens the live connection when disconnected. */
  onReconnect: () => void;
  /** Navigates to an active task chosen from the global activity popover. */
  onSelectTask?: (taskId: string, projectKey: string) => void;
}

/** Renders the connection status slot and daemon-wide agent activity control. */
export function TopBarStatus({
  connectionState,
  activity,
  selectedTaskId,
  onReconnect,
  onSelectTask,
}: TopBarStatusProps) {
  const [popoverOpen, setPopoverOpen] = useState(false);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const dialogRef = useRef<HTMLDivElement>(null);

  // Close the popover whenever the live connection drops so reconnect never reopens stale state.
  useEffect(() => {
    if (connectionState !== 'live') setPopoverOpen(false);
  }, [connectionState]);

  const showActivity = connectionState === 'live' && activity !== undefined;
  const open = popoverOpen && showActivity;

  // Move focus into the portaled dialog container once on open so keyboard Tab enters the rows without
  // showing a focus outline on mouse clicks or stealing focus during live refreshes.
  useEffect(() => {
    if (!open) return;
    const frame = requestAnimationFrame(() => {
      const dialog = dialogRef.current;
      if (!dialog || dialog.contains(document.activeElement)) return;
      dialog.focus({ preventScroll: true });
    });
    return () => cancelAnimationFrame(frame);
  }, [open]);

  function handleOpenChange(next: boolean) {
    setPopoverOpen(next);
    if (!next) triggerRef.current?.focus();
  }

  usePopconfirmEscape(open, () => handleOpenChange(false));

  function handleSelectItem(item: ActiveAgent) {
    setPopoverOpen(false);
    onSelectTask?.(item.id, item.project_key);
  }

  const total = activity ? activity.running_chats + activity.active_subagents : 0;
  const hasActive = total > 0;
  const countsLabel = activity
    ? formatActivityBreakdown(activity.running_chats, activity.active_subagents)
    : IDLE_LABEL;
  const triggerLabel = hasActive
    ? `${ACTIVE_AGENTS_LABEL} · ${countsLabel}`
    : NO_ACTIVE_AGENTS_LABEL;

  return (
    <>
      <span className="sf-view-header-divider" aria-hidden="true" />
      <div className="sf-topbar-status">
        {connectionState === 'disconnected' ? (
          <IconButton
            tone="danger"
            label={RECONNECT_LABEL}
            title={RECONNECT_TITLE}
            icon={<WifiOffIcon />}
            onClick={onReconnect}
          />
        ) : connectionState === 'connecting' ? (
          <span
            className="sf-status-icon"
            data-conn="connecting"
            role="status"
            aria-label={RECONNECTING_LABEL}
            title={RECONNECTING_LABEL}
          >
            <span className="sf-spin-ring sf-spin-icon" aria-hidden="true" />
          </span>
        ) : (
          <span
            className="sf-status-icon"
            data-conn="live"
            role="status"
            aria-label={CONNECTED_LABEL}
            title={CONNECTED_LABEL}
          >
            <WifiIcon />
          </span>
        )}

        {showActivity && activity && (
          <Popover
            fresh
            trigger="click"
            placement="bottomLeft"
            align={{ overflow: { adjustX: false, shiftX: true, adjustY: true } }}
            arrow={false}
            open={open}
            onOpenChange={handleOpenChange}
            destroyOnHidden
            classNames={{
              root: 'sf-activity-popover-root',
              container: 'sf-activity-popover-container',
            }}
            content={
              open && (
                <div
                  ref={dialogRef}
                  tabIndex={-1}
                  className="sf-activity-popover"
                  role="dialog"
                  aria-label={ACTIVE_AGENTS_LABEL}
                >
                  <div className="sf-activity-pop-head">
                    <span className="sf-activity-pop-title">{ACTIVE_AGENTS_LABEL}</span>
                    <span className="sf-activity-pop-counts">{countsLabel}</span>
                  </div>
                  {activity.items.length === 0 ? (
                    <div className="sf-activity-pop-empty">{EMPTY_ACTIVITY_MESSAGE}</div>
                  ) : (
                    <ul className="sf-activity-pop-list">
                      {activity.items.map((item) => (
                        <ActivityItemRow
                          key={item.id}
                          item={item}
                          current={selectedTaskId === item.id}
                          onSelect={handleSelectItem}
                        />
                      ))}
                    </ul>
                  )}
                </div>
              )
            }
          >
            <Button
              ref={triggerRef}
              type="text"
              size="small"
              className="sf-icon-btn sf-activity-toggle"
              data-active={hasActive || undefined}
              aria-haspopup="dialog"
              aria-expanded={open}
              aria-label={triggerLabel}
              title={triggerLabel}
              icon={<ActivityIcon pulsing={hasActive} />}
              // AntD Popover skips click binding while content is omitted in the closed state.
              onClick={() => {
                if (!open) handleOpenChange(true);
              }}
            >
              {hasActive && (
                <b aria-hidden="true" data-state="active">
                  {total}
                </b>
              )}
            </Button>
          </Popover>
        )}
      </div>
    </>
  );
}
