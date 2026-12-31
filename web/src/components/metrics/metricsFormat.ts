import type { WebContextUsage, WebSessionCost, WebSessionUsage } from '../../api/types';

// Shared US-English integer formatter and currency/precision cache keep output locale-independent.
const tokenCountFormat = new Intl.NumberFormat('en-US');
const numberFormats = new Map<string, Intl.NumberFormat | null>();
const isoCurrencyPattern = /^[A-Za-z]{3}$/;

// Compact token scaling tiers ordered from largest unit down so boundary rounding promotes cleanly.
const compactScales: readonly [number, number, string, number][] = [
  [999_500_000, 1_000_000_000, 'B', 100],
  [999_500, 1_000_000, 'M', 100],
  [1_000, 1_000, 'K', 10],
];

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
const tokensUnit = 'tok';
const inputUnit = 'in';
const outputUnit = 'out';
const cachedUnit = 'cached';
const partSeparator = ', ';

/** Visual severity tone derived from rounded context window utilization. */
export type ContextUsageTone = 'normal' | 'warning' | 'danger';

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

/** One labeled metric line inside a cumulative session usage breakdown. */
export interface SessionUsageRow {
  /** Human-readable metric name displayed on the left. */
  label: string;
  /** Formatted exact metric value displayed on the right. */
  value: string;
}

/** Formatted inline and popover display model for cumulative session usage. */
export interface SessionUsageDisplay {
  /** Full compact inline summary shown when space allows. */
  label: string;
  /** Tighter inline summary omitting redundant token units when paired with cost. */
  compactLabel: string;
  /** Accessible summary exposing the inline reading to assistive technology. */
  ariaLabel: string;
  /** Ordered breakdown lines containing only backend-reported metrics. */
  rows: SessionUsageRow[];
}

// Validates a non-negative finite numeric metric value.
function validMetric(value?: number): number | undefined {
  return value !== undefined && Number.isFinite(value) && value >= 0 ? value : undefined;
}

// Returns a cached US-English currency or decimal formatter.
function getNumberFormat(maxDigits: number, currency?: string): Intl.NumberFormat | null {
  const key = `${currency ?? ''}:${maxDigits}`;
  let formatter = numberFormats.get(key);
  if (formatter === undefined) {
    try {
      formatter = new Intl.NumberFormat(
        'en-US',
        currency
          ? {
              style: 'currency',
              currency,
              minimumFractionDigits: 2,
              maximumFractionDigits: maxDigits,
            }
          : { maximumFractionDigits: maxDigits },
      );
    } catch {
      formatter = null;
    }
    numberFormats.set(key, formatter);
  }
  return formatter;
}

/** Formats a token count with US-English thousands grouping. */
export function formatExactTokens(count: number): string {
  return tokenCountFormat.format(count);
}

/** Formats a token count as a compact rounded integer or scaled K/M/B string. */
export function formatCompactTokens(count: number): string {
  const rounded = Math.round(count);
  for (const [min, divisor, suffix, oneDecimalLimit] of compactScales) {
    if (rounded >= min) {
      const scaled = rounded / divisor;
      return `${scaled < oneDecimalLimit ? Math.round(scaled * 10) / 10 : Math.round(scaled)}${suffix}`;
    }
  }
  return String(rounded);
}

/** Formats a cumulative session spend with adaptive currency or unit precision. */
export function formatSessionCost(cost: WebSessionCost): string | undefined {
  const amount = validMetric(cost.amount);
  const unit = cost.currency.trim();
  if (amount === undefined || !unit) return undefined;
  const maxDigits = amount === 0 || amount >= 0.01 ? 2 : amount >= 0.0001 ? 4 : 6;
  const formatted = isoCurrencyPattern.test(unit)
    ? getNumberFormat(maxDigits, unit.toUpperCase())?.format(amount)
    : undefined;
  return formatted ?? `${getNumberFormat(maxDigits)?.format(amount) ?? amount} ${unit}`;
}

/** Formats a subagent context window snapshot, or returns undefined when unavailable or invalid. */
export function formatContextUsage(usage?: WebContextUsage): ContextUsageDisplay | undefined {
  const used = validMetric(usage?.used_tokens);
  const limit = validMetric(usage?.limit_tokens);
  if (used === undefined || !limit) return undefined;

  const actualPct = Math.round((used / limit) * 100);
  const clampedPct = Math.min(100, Math.max(0, actualPct));
  const [tone, toneColor]: [ContextUsageTone, string] =
    actualPct >= dangerThresholdPct
      ? ['danger', dangerToneColor]
      : actualPct >= warningThresholdPct
        ? ['warning', warningToneColor]
        : ['normal', normalToneColor];

  return {
    usedTokens: used,
    limitTokens: limit,
    actualPct,
    clampedPct,
    tone,
    toneColor,
    detail: `${formatExactTokens(used)}/${formatExactTokens(limit)} (${actualPct}%)`,
  };
}

/** Formats cumulative token usage and cost, or returns undefined when no valid metric exists. */
export function formatSessionUsage(usage?: WebSessionUsage): SessionUsageDisplay | undefined {
  if (!usage) return undefined;
  const total = validMetric(usage.total_tokens);
  const input = validMetric(usage.input_tokens);
  const output = validMetric(usage.output_tokens);
  const cached = validMetric(usage.cached_input_tokens);
  const costText = usage.cost ? formatSessionCost(usage.cost) : undefined;

  const rows: SessionUsageRow[] = [];
  const add = (label: string, value: string) => rows.push({ label, value });
  if (total !== undefined) add(totalLabel, formatExactTokens(total));
  if (input !== undefined) add(inputLabel, formatExactTokens(input));
  if (cached !== undefined) {
    // Only compute a cached share percentage when positive input tokens exist as the denominator.
    const cachedText = formatExactTokens(cached);
    add(cachedLabel, input ? `${cachedText} (${Math.round((cached / input) * 100)}%)` : cachedText);
  }
  if (output !== undefined) add(outputLabel, formatExactTokens(output));
  if (costText !== undefined) add(costLabel, costText);

  if (!rows.length) return undefined;

  // Prefer total tokens inline; fall back to available partial token counts when total is absent.
  const tok = (count: number, unit: string) => `${formatCompactTokens(count)} ${unit}`;
  const inLabel = input !== undefined ? tok(input, inputUnit) : undefined;
  const outLabel = output !== undefined ? tok(output, outputUnit) : undefined;
  const tokenLabel =
    total !== undefined
      ? tok(total, tokensUnit)
      : inLabel && outLabel
        ? `${inLabel} / ${outLabel}`
        : (inLabel ?? outLabel ?? (cached !== undefined ? tok(cached, cachedUnit) : undefined));
  const label =
    tokenLabel && costText
      ? `${tokenLabel}${partSeparator}${costText}`
      : (tokenLabel ?? costText ?? '');

  return {
    label,
    compactLabel:
      total !== undefined && costText
        ? `${formatCompactTokens(total)}${partSeparator}${costText}`
        : label,
    ariaLabel: `${sessionUsageTitle}: ${label}`,
    rows,
  };
}
