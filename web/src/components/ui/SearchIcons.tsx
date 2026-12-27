/** Sizing props shared by Workbench search trigger icons. */
export interface SearchIconProps {
  /** Rendered width and height in CSS pixels. */
  size?: number;
}

/** Balanced 16x16 magnifying glass for global history search, matching TopBar icon weight. */
export function SearchIcon({ size = 16 }: SearchIconProps) {
  return (
    <svg
      aria-hidden="true"
      width={size}
      height={size}
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.5"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <circle cx="7" cy="7" r="4.6" />
      <path d="M10.4 10.4 14 14" />
    </svg>
  );
}

/** Balanced 16x16 text-search icon distinguishing in-conversation Find from global Search. */
export function FindInConversationIcon({ size = 16 }: SearchIconProps) {
  return (
    <svg
      aria-hidden="true"
      width={size}
      height={size}
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.45"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <path d="M2 3.5h11.5" />
      <path d="M2 7h4.8" />
      <path d="M2 10.5h4.5" />
      <circle cx="10.8" cy="10" r="2.6" />
      <path d="M12.7 11.9 14.3 13.6" />
    </svg>
  );
}
