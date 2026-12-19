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
      <rect x="4" y="8" width="16" height="12" rx="3" />
      <path d="M12 4v4" />
      <circle cx="12" cy="3" r="1" />
      <circle cx="9" cy="14" r="1" fill="currentColor" />
      <circle cx="15" cy="14" r="1" fill="currentColor" />
    </>
  ),
  workflow: (
    <>
      <rect x="2" y="2" width="5" height="4.5" rx="1" />
      <rect x="9" y="9.5" width="5" height="4.5" rx="1" />
      <path d="M4.5 6.5V10a1.75 1.75 0 0 0 1.75 1.75H9" />
    </>
  ),
  tool: (
    <path d="M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.77-3.77a6 6 0 0 1-7.94 7.94l-6.91 6.91a2.12 2.12 0 0 1-3-3l6.91-6.91a6 6 0 0 1 7.94-7.94z" />
  ),
  thinking: (
    <>
      <path d="M9 18h6" />
      <path d="M10 22h4" />
      <path d="M12 2a7 7 0 0 0-4 12.7V17h8v-2.3A7 7 0 0 0 12 2z" />
    </>
  ),
  wait: (
    <>
      <circle cx="12" cy="12" r="9" />
      <path d="M12 7v5l3 2" />
    </>
  ),
};

interface EntityIconProps {
  kind: keyof typeof shapes;
  className?: string;
  title?: string;
  size?: number;
  'data-state'?: string;
}

export function EntityIcon({
  kind,
  className,
  title,
  size = 14,
  'data-state': state,
}: EntityIconProps) {
  return (
    <svg
      className={className}
      data-entity={kind}
      data-state={state}
      width={size}
      height={size}
      viewBox={kind === 'workflow' ? '0 0 16 16' : '0 0 24 24'}
      stroke="currentColor"
      fill="none"
      strokeWidth={kind === 'workflow' ? 1.6 : 2}
      strokeLinecap="round"
      strokeLinejoin="round"
      role={title ? 'img' : undefined}
      aria-label={title}
      aria-hidden={!title}
    >
      {title && <title>{title}</title>}
      {shapes[kind]}
    </svg>
  );
}
