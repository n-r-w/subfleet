import type { WebContextUsage } from '../../api/types';

// Shared US-English integer formatter keeps token grouping stable across browser locales.
const tokenCountFormat = new Intl.NumberFormat('en-US');

// Rounded context utilization thresholds matching managed chats.
const warningThresholdPct = 70;
const dangerThresholdPct = 90;

/** Visual severity tone derived from rounded context window utilization. */
export type ContextUsageTone = 'normal' | 'warning' | 'danger';

// CSS color tokens paired with each utilization severity tier.
const toneColors: Record<ContextUsageTone, string> = {
  normal: 'var(--sf-accent)',
  warning: 'var(--sf-hl-warning)',
  danger: 'var(--sf-err-border)',
};

/** Formatted display values for a valid subagent context window reading. */
export interface ContextUsageDisplay {
  /** Reported active context tokens. */
  usedTokens: number;
  /** Reported model context window capacity in tokens. */
  limitTokens: number;
  /** Unclamped integer percentage rounded to the nearest whole percent. */
  actualPct: number;
  /** Visual percentage clamped to the 0..100 meter and ring range. */
  clampedPct: number;
  /** Threshold tone derived from the rounded percentage. */
  tone: ContextUsageTone;
  /** CSS color token corresponding to the active tone. */
  toneColor: string;
  /** Exact grouped token ratio and unclamped percentage for the popover. */
  detail: string;
}

/** Formats a subagent context window snapshot, or returns undefined when unavailable or invalid. */
export function formatContextUsage(usage?: WebContextUsage): ContextUsageDisplay | undefined {
  if (
    !usage ||
    usage.used_tokens === undefined ||
    !Number.isFinite(usage.used_tokens) ||
    !Number.isFinite(usage.limit_tokens) ||
    usage.limit_tokens <= 0 ||
    usage.used_tokens < 0
  ) {
    return undefined;
  }

  const actualPct = Math.round((usage.used_tokens / usage.limit_tokens) * 100);
  const clampedPct = Math.min(100, Math.max(0, actualPct));
  const tone: ContextUsageTone =
    actualPct >= dangerThresholdPct
      ? 'danger'
      : actualPct >= warningThresholdPct
        ? 'warning'
        : 'normal';

  return {
    usedTokens: usage.used_tokens,
    limitTokens: usage.limit_tokens,
    actualPct,
    clampedPct,
    tone,
    toneColor: toneColors[tone],
    detail: `${tokenCountFormat.format(usage.used_tokens)}/${tokenCountFormat.format(usage.limit_tokens)} (${actualPct}%)`,
  };
}
