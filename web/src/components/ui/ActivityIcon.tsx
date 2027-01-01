/** Renders the pulse waveform glyph for project and global activity. */
export function ActivityIcon({
  pulsing,
  size = 16,
}: {
  /** Applies gentle pulse animation while agents are active. */
  pulsing: boolean;
  /** Square glyph size in pixels. */
  size?: number;
}) {
  return (
    <svg
      className={pulsing ? 'sf-activity-pulse-svg' : undefined}
      width={size}
      height={size}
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
