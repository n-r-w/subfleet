import type { MenuProps } from 'antd';
import { IconButton } from '../ui/ViewHeader';

/** Shared labels and state tooltips for inline and overflow-menu word wrap toggles. */
export const wordWrapLabels = {
  label: 'Word wrap',
  onTitle: 'Word wrap: on (switch to scroll)',
  offTitle: 'Word wrap: off (switch to wrap)',
  disable: 'Disable word wrap',
  enable: 'Enable word wrap',
} as const;

/** Distinguishes soft line wrapping from text alignment in code and diff toolbars. */
export const wordWrapIcon = (
  <svg
    aria-hidden="true"
    width="14"
    height="14"
    viewBox="0 0 16 16"
    fill="none"
    stroke="currentColor"
    strokeWidth="1.45"
    strokeLinecap="round"
    strokeLinejoin="round"
  >
    <path d="M2.5 4h11m-11 4h8.2a2.2 2.2 0 0 1 0 4.4H8.5m-6 0H6m4.1-1.6-1.9 1.6 1.9 1.6" />
  </svg>
);

/** Props for the inline quiet-chrome word wrap toggle button. */
export interface WordWrapButtonProps {
  /** Whether soft line wrapping is currently enabled. */
  wrapped: boolean;
  /** Optional feature-local class name for surface-specific pressed styling. */
  className?: string;
  /** Toggles between soft line wrapping and horizontal scrolling. */
  onToggle: () => void;
}

/** Options for constructing the overflow-menu word wrap action item. */
export interface WordWrapOverflowItemOptions {
  /** Whether soft line wrapping is currently enabled. */
  wrapped: boolean;
  /** Toggles between soft line wrapping and horizontal scrolling. */
  onToggle: () => void;
}

/** Renders the shared quiet-chrome toolbar button for toggling soft line wrapping. */
export function WordWrapButton({ wrapped, className, onToggle }: WordWrapButtonProps) {
  return (
    <IconButton
      icon={wordWrapIcon}
      label={wordWrapLabels.label}
      title={wrapped ? wordWrapLabels.onTitle : wordWrapLabels.offTitle}
      aria-pressed={wrapped}
      className={className}
      onClick={onToggle}
    />
  );
}

/** Builds the overflow-menu entry matching the inline word wrap toggle. */
export function createWordWrapOverflowItem({
  wrapped,
  onToggle,
}: WordWrapOverflowItemOptions): NonNullable<MenuProps['items']>[number] {
  return {
    key: 'wrap',
    icon: wordWrapIcon,
    label: wrapped ? wordWrapLabels.disable : wordWrapLabels.enable,
    onClick: onToggle,
  };
}
