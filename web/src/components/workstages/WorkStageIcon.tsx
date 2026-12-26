import type { WorkStageCategory } from '../../api/types';
import './workstages-shared.css';

/** A work-stage category glyph, separate from runtime and workflow pictograms. */
export function WorkStageIcon({
  category,
  size = 16,
}: {
  /** Omit for the unstaged glyph. */
  category?: WorkStageCategory;
  /** Width and height in CSS pixels. */
  size?: number;
}) {
  return (
    <svg
      className={`sf-stage-icon sf-stage-icon-${category ?? 'unstaged'}`}
      aria-hidden="true"
      width={size}
      height={size}
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth={category === 'research' ? 1.7 : category ? 1.6 : 1.4}
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <circle
        cx="8"
        cy="8"
        r="5.5"
        strokeDasharray={category === 'research' ? '2.6 2.2' : undefined}
      />
      {category === 'active' && (
        <path d="M8 2.5A5.5 5.5 0 0 1 8 13.5Z" fill="currentColor" stroke="none" />
      )}
      {category === 'waiting' && <path d="M8 5v3.2l2.2 1.3" />}
      {category === 'on_hold' && <path d="M6.4 5.7v4.6M9.6 5.7v4.6" />}
    </svg>
  );
}
