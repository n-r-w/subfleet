import { type ReactNode, useId } from 'react';
import { isActiveStatus } from '../../state/sessionTree';

// CallIconState tracks the execution lifecycle shown as a corner badge on call entity icons.
export type CallIconState = 'pending' | 'succeeded' | 'failed' | 'stopped';

// Maps settled calls to a corner mark or the clean completion icon.
export function settledCallState(outcome?: string): CallIconState {
  if (outcome === 'stopped' || outcome === 'failed') return outcome;
  return 'succeeded';
}

// A live session takes precedence over any retained outcome from its previous turn.
export function sessionCallState(status: string, outcome?: string): CallIconState {
  if (isActiveStatus(status)) return 'pending';
  return settledCallState(outcome === 'stopped' || status !== 'error' ? outcome : 'failed');
}

// Maps a chat status and retained outcome to a badge, giving current work and failure precedence.
export function chatCallState(status: string, outcome?: string): CallIconState | undefined {
  const normalized = status.toLowerCase();
  if (normalized === 'working' || normalized === 'starting' || normalized === 'active')
    return 'pending';
  if (normalized === 'failed' || normalized === 'error') return 'failed';
  if (normalized === 'stopped' || outcome === 'stopped') return 'stopped';
  return undefined;
}

// Accessible state suffixes appended to entity icon labels.
const callStateLabels: Record<CallIconState, string> = {
  pending: 'running',
  succeeded: 'succeeded',
  failed: 'failed',
  stopped: 'stopped',
};

// Pending chats describe work, rather than a running subagent.
const workingChatLabel = 'working';

// Base 24x24 vector paths for each entity icon kind.
const shapes = {
  worktree: (
    <>
      <circle cx="6" cy="5" r="3" />
      <circle cx="18" cy="5" r="3" />
      <circle cx="12" cy="19" r="3" />
      <path d="M6 8v1a3 3 0 0 0 3 3h6a3 3 0 0 0 3-3V8m-6 4v4" />
    </>
  ),
  steps: (
    <>
      <rect x="3" y="4" width="13" height="5" rx="1" />
      <path d="M6 12h13v4H6m3 3h12" />
    </>
  ),
  project: <path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />,
  chat: <path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" />,
  external: (
    <>
      <path d="M12 22v-5" />
      <path d="M9 8V2" />
      <path d="M15 8V2" />
      <path d="M18 8v5a4 4 0 0 1-4 4h-4a4 4 0 0 1-4-4V8z" />
    </>
  ),
  subagent: (
    <>
      <rect x="2.5" y="6.5" width="19" height="14.5" rx="3.5" />
      <path d="M12 6.5V3" />
      <circle cx="12" cy="2.6" r="0.8" fill="currentColor" />
      <circle cx="8.5" cy="13.5" r="1.25" fill="currentColor" stroke="none" />
      <circle cx="15.5" cy="13.5" r="1.25" fill="currentColor" stroke="none" />
    </>
  ),
  parent: <path d="m14 9-5-5-5 5M20 20h-7a4 4 0 0 1-4-4V4" />,
  workflow: (
    <>
      <rect x="3" y="13.5" width="6.5" height="6" rx="1.4" />
      <rect x="13.5" y="3" width="6.5" height="6" rx="1.4" />
      <path d="M6.25 13.5V8a2 2 0 0 1 2-2h5.25" />
    </>
  ),
  tool: (
    <path d="M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.77-3.77a6 6 0 0 1-7.94 7.94l-6.91 6.91a2.12 2.12 0 0 1-3-3l6.91-6.91a6 6 0 0 1 7.94-7.94z" />
  ),
  thinking: (
    <>
      <path d="M12 5a3 3 0 1 0-5.997.125 4 4 0 0 0-2.526 5.77 4 4 0 0 0 .556 6.588A4 4 0 1 0 12 18Z" />
      <path d="M12 5a3 3 0 1 1 5.997.125 4 4 0 0 1 2.526 5.77 4 4 0 0 1-.556 6.588A4 4 0 1 1 12 18Z" />
      <path d="M15 13a4.5 4.5 0 0 1-3-4 4.5 4.5 0 0 1-3 4" />
    </>
  ),
  setup: (
    <>
      <rect x="3" y="4" width="18" height="16" rx="2" />
      <path d="m7 9 3 3-3 3m6 0h4" />
    </>
  ),
  system: (
    <>
      <circle cx="12" cy="12" r="9" />
      <path d="M12 11v5m0-8h.01" />
    </>
  ),
  wait: (
    <>
      <circle cx="12" cy="12" r="9" />
      <path d="M12 7v5l3 2" />
    </>
  ),
};

// Corner status marks rendered for running, failed, and stopped calls.
const callStateBadges: Partial<Record<CallIconState, ReactNode>> = {
  stopped: (
    <rect
      className="sf-ic-badge sf-ic-badge-stop"
      x="14.5"
      y="14.5"
      width="7.5"
      height="7.5"
      rx="0.5"
      fill="currentColor"
      stroke="none"
    />
  ),
  failed: (
    <path
      className="sf-ic-badge sf-ic-badge-err"
      strokeWidth={2.5}
      d="M15.8 15.8 21.2 21.2M21.2 15.8 15.8 21.2"
    />
  ),
  // Keep the badge geometry fixed; motion is an opacity treatment only.
  pending: (
    <>
      <circle className="sf-ic-pulse-halo" cx="18.5" cy="18.5" r="5.1" />
      <circle className="sf-ic-badge sf-ic-pulse-dot" cx="18.5" cy="18.5" r="4.5" />
    </>
  ),
};

// Props for rendering a shared entity icon with an optional call-state corner badge.
interface EntityIconProps {
  kind: keyof typeof shapes; // Entity category selecting the base SVG shape.
  className?: string; // Optional extra CSS classes applied to the root SVG element.
  title?: string; // Base accessible label and hover tooltip text.
  size?: number; // Explicit square size in pixels; defaults to 16 across all surfaces.
  subtle?: boolean; // Calmer tone for a read-only query.
  callState?: CallIconState; // Call lifecycle state; only normal completion leaves the base icon clean.
  'data-state'?: string; // Optional non-call state attribute used for chat status coloring.
}

// EntityIcon renders a single unified entity pictogram with an optional corner status badge.
export function EntityIcon({
  kind,
  className,
  title,
  size = 16,
  subtle,
  callState,
  'data-state': state,
}: EntityIconProps) {
  const maskId = useId();
  // Explicit chat titles already name the status; other titles name the entity.
  const label =
    callState && !(title && kind === 'chat')
      ? `${title || kind[0]?.toUpperCase() + kind.slice(1)}: ${
          kind === 'chat' && callState === 'pending' ? workingChatLabel : callStateLabels[callState]
        }`
      : title;
  const badge = callState ? callStateBadges[callState] : undefined;
  return (
    <svg
      className={className}
      data-entity={kind}
      data-subtle={subtle || undefined}
      data-state={state}
      data-call-state={callState}
      width={size}
      height={size}
      viewBox="0 0 24 24"
      stroke="currentColor"
      fill="none"
      strokeWidth={2}
      strokeLinecap="round"
      strokeLinejoin="round"
      role={label ? 'img' : undefined}
      aria-label={label}
      aria-hidden={!label}
    >
      {label && <title>{label}</title>}
      {badge ? (
        <>
          <defs>
            <mask id={maskId} maskUnits="userSpaceOnUse" x="0" y="0" width="24" height="24">
              <rect x="0" y="0" width="24" height="24" fill="white" />
              {callState === 'stopped' ? (
                <rect x="12.5" y="12.5" width="11.5" height="11.5" rx="1.2" fill="black" />
              ) : (
                <circle cx="18.5" cy="18.5" r={callState === 'pending' ? 5.8 : 5.5} fill="black" />
              )}
            </mask>
          </defs>
          <g mask={`url(#${maskId})`}>{shapes[kind]}</g>
          {badge}
        </>
      ) : (
        shapes[kind]
      )}
    </svg>
  );
}

/** Marks a compact worktree name without changing the enclosing text's truncation. */
export function WorktreeLabel({ children }: { children: ReactNode }) {
  return (
    <>
      <EntityIcon kind="worktree" size={12} className="sf-inline-worktree" />
      {children}
    </>
  );
}

// ActiveSubagentCount renders the running subagent counter pill with the subagent icon.
export function ActiveSubagentCount({ count }: { count: number }) {
  const label = `${count} active`;
  return (
    <span className="sf-pill sf-running-agents" role="img" title={label} aria-label={label}>
      <EntityIcon kind="subagent" size={12} />
      {count}
    </span>
  );
}
