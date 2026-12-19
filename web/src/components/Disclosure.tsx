import type { ReactNode } from 'react';

export function Chevron() {
  return (
    <svg
      className="sf-chevron"
      aria-hidden="true"
      width="12"
      height="12"
      viewBox="0 0 12 12"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.6"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <path d="M4.5 3l3 3-3 3" />
    </svg>
  );
}

export function DisclosureSummary({
  children,
  className,
}: {
  children: ReactNode;
  className?: string;
}) {
  return (
    <summary className={className}>
      <Chevron />
      {children}
    </summary>
  );
}
