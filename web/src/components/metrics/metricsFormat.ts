import type { WebContextUsage, WebSessionCost, WebSessionUsage } from '../../api/types';

// Shared US-English token formatters keep output locale-independent without dynamic caches.
const tokenCountFormat = new Intl.NumberFormat('en-US');
const compactDecimalFormat = new Intl.NumberFormat('en-US', {
  notation: 'compact',
  maximumFractionDigits: 1,
});
const compactWholeFormat = new Intl.NumberFormat('en-US', {
  notation: 'compact',
  maximumFractionDigits: 0,
});
const isoCurrencyPattern = /^[A-Za-z]{3}$/;

// Rounded context utilization thresholds and CSS color tokens matching managed chats.
const warningThresholdPct = 70;
const dangerThresholdPct = 90;
const normalToneColor = 'var(--sf-accent)';
const warningToneColor = 'var(--sf-hl-warning)';
const dangerToneColor = 'var(--sf-err-border)';

/** Shared heading for context window meters and read-only popovers. */
export const contextWindowTitle = 'Context window';
/** Shared heading for cumulative session usage popovers and sections. */
export const sessionUsageTitle = 'Session usage';

// Stable metric row labels and inline suffixes shared across usage surfaces.
const totalLabel = 'Total';
const inputLabel = 'Input';
const cachedLabel = 'Cached';
const outputLabel = 'Output';
const costLabel = 'Cost';
const tokensUnit = ' tok';
const inputUnit = 'in';
const outputUnit = 'out';
const cachedUnit = 'cached';
const partSeparator = ', ';

/** Visual severity tone derived from rounded context window utilization. */
export type ContextUsageTone = 'normal' | 'warning' | 'danger';

/** Formatted display values for a valid subagent context window reading. */
export interface ContextUsageDisplay {
  /** Visual percentage clamped to the 0..100 meter and ring range. */
  clampedPct: number;
  /** Threshold tone derived from the rounded percentage. */
  tone: ContextUsageTone;
  /** CSS color token corresponding to the active tone. */
  toneColor: string;
  /** Exact grouped token ratio and unclamped percentage for the popover. */
  detail: string;
}

/** One labeled metric line inside a cumulative session usage breakdown. */
export interface SessionUsageRow {
  /** Human-readable metric name displayed on the left. */
  label: string;
  /** Formatted exact metric value displayed on the right. */
  value: string;
}

/** Formatted inline and popover display model for cumulative session usage. */
export interface SessionUsageDisplay {
  /** Compact token text without the collapsible " tok" suffix when total tokens are shown. */
  tokenText?: string;
  /** Collapsible " tok" suffix when tokenText represents total tokens. */
  tokenUnit?: string;
  /** Formatted cost text prefixed with a separator when paired with token text. */
  costSuffix?: string;
  /** Accessible summary exposing the inline reading to assistive technology. */
  ariaLabel: string;
  /** Ordered breakdown lines containing only backend-reported metrics. */
  rows: SessionUsageRow[];
}

/** Formats a token count with US-English thousands grouping. */
export function formatExactTokens(count: number): string {
  return tokenCountFormat.format(count);
}

/** Formats a token count as a compact rounded integer or scaled K/M/B string. */
export function formatCompactTokens(count: number): string {
  const rounded = Math.round(count);
  const useDecimal =
    rounded < 10_000 ||
    (rounded >= 1_000_000 && rounded < 100_000_000) ||
    (rounded >= 1_000_000_000 && rounded < 100_000_000_000);
  return (useDecimal ? compactDecimalFormat : compactWholeFormat).format(rounded);
}

/** Formats a cumulative session spend with adaptive currency or unit precision. */
export function formatSessionCost(cost: WebSessionCost): string | undefined {
  const unit = cost.currency.trim();
  if (!unit) return undefined;
  const { amount } = cost;
  const maximumFractionDigits = amount === 0 || amount >= 0.01 ? 2 : amount >= 0.0001 ? 4 : 6;
  if (isoCurrencyPattern.test(unit)) {
    try {
      return new Intl.NumberFormat('en-US', {
        style: 'currency',
        currency: unit.toUpperCase(),
        minimumFractionDigits: 2,
        maximumFractionDigits,
      }).format(amount);
    } catch {
      // Fall through to custom unit formatting when Intl rejects the currency code.
    }
  }
  return `${new Intl.NumberFormat('en-US', { maximumFractionDigits }).format(amount)} ${unit}`;
}

/** Formats a subagent context window snapshot, or returns undefined when unavailable or cleared. */
export function formatContextUsage(usage?: WebContextUsage): ContextUsageDisplay | undefined {
  if (usage?.used_tokens === undefined || !usage.limit_tokens) return undefined;
  const { used_tokens: used, limit_tokens: limit } = usage;

  const actualPct = Math.round((used / limit) * 100);
  const [tone, toneColor]: [ContextUsageTone, string] =
    actualPct >= dangerThresholdPct
      ? ['danger', dangerToneColor]
      : actualPct >= warningThresholdPct
        ? ['warning', warningToneColor]
        : ['normal', normalToneColor];

  return {
    clampedPct: Math.min(100, actualPct),
    tone,
    toneColor,
    detail: `${formatExactTokens(used)}/${formatExactTokens(limit)} (${actualPct}%)`,
  };
}

/** Formats cumulative token usage and cost, or returns undefined when no metric is present. */
export function formatSessionUsage(usage?: WebSessionUsage): SessionUsageDisplay | undefined {
  if (!usage) return undefined;
  const {
    total_tokens: total,
    input_tokens: input,
    output_tokens: output,
    cached_input_tokens: cached,
    cost,
  } = usage;
  const costText = cost && formatSessionCost(cost);

  const rows: SessionUsageRow[] = [];
  const add = (label: string, value?: number | string) => {
    if (value !== undefined) {
      rows.push({ label, value: typeof value === 'number' ? formatExactTokens(value) : value });
    }
  };
  add(totalLabel, total);
  add(inputLabel, input);
  if (cached !== undefined) {
    // Only compute a cached share percentage when positive input tokens exist as the denominator.
    const cachedText = formatExactTokens(cached);
    add(cachedLabel, input ? `${cachedText} (${Math.round((cached / input) * 100)}%)` : cachedText);
  }
  add(outputLabel, output);
  add(costLabel, costText);

  if (!rows.length) return undefined;

  // Prefer total tokens inline; fall back to available partial token counts when total is absent.
  const tokenUnit = total !== undefined ? tokensUnit : undefined;
  const tok = (count: number, unit: string) => `${formatCompactTokens(count)} ${unit}`;
  const tokenText =
    total !== undefined
      ? formatCompactTokens(total)
      : input !== undefined
        ? `${tok(input, inputUnit)}${output !== undefined ? ` / ${tok(output, outputUnit)}` : ''}`
        : output !== undefined
          ? tok(output, outputUnit)
          : cached !== undefined
            ? tok(cached, cachedUnit)
            : undefined;
  const costSuffix = costText && (tokenText ? `${partSeparator}${costText}` : costText);

  return {
    tokenText,
    tokenUnit,
    costSuffix,
    ariaLabel: `${sessionUsageTitle}: ${tokenText ?? ''}${tokenUnit ?? ''}${costSuffix ?? ''}`,
    rows,
  };
}
