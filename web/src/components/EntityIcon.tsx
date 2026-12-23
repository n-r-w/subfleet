import { type ReactNode, useId } from 'react';

// CallIconState tracks the execution lifecycle shown as a corner badge on call entity icons.
export type CallIconState = 'pending' | 'succeeded' | 'failed';

// Maps a subagent session's live status and optional terminal outcome to an icon badge state.
export function sessionCallState(status: string, outcome?: string): CallIconState {
  if (status === 'running' || status === 'starting') return 'pending';
  if (status === 'error' || outcome === 'failed') return 'failed';
  return 'succeeded';
}

// Maps a chat or task status label to an icon badge state (non-baseline states stay clean).
export function chatCallState(status: string): CallIconState | undefined {
  const normalized = status.toLowerCase();
  if (normalized === 'working' || normalized === 'starting') return 'pending';
  if (normalized === 'failed' || normalized === 'error') return 'failed';
  return undefined;
}

// Accessible state suffixes appended to entity icon labels.
const callStateLabels: Record<CallIconState, string> = {
  pending: 'running',
  succeeded: 'succeeded',
  failed: 'failed',
};

// Base 24x24 vector paths for each entity icon kind.
const shapes = {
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

// Corner status marks rendered only for non-baseline call states (running or failed).
const callStateBadges: Partial<Record<CallIconState, ReactNode>> = {
  failed: (
    <path
      className="sf-ic-badge sf-ic-badge-err"
      strokeWidth={2.5}
      d="M15.8 15.8 21.2 21.2M21.2 15.8 15.8 21.2"
    />
  ),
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
  callState?: CallIconState; // Lifecycle state for call rows; pending and failed add a corner badge.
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
  // Chat icons already receive the exact status as title; entity nouns append the call state.
  const label =
    title && callState && kind !== 'chat' ? `${title}: ${callStateLabels[callState]}` : title;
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
              <circle cx="18.5" cy="18.5" r={callState === 'pending' ? 5.8 : 5.5} fill="black" />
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
