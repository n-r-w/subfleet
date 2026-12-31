import { describe, expect, it } from 'vitest';
import {
  formatCompactTokens,
  formatContextUsage,
  formatExactTokens,
  formatSessionCost,
  formatSessionUsage,
} from './metricsFormat';

describe('formatContextUsage', () => {
  // Missing, cleared, or non-positive context windows are omitted rather than rendered as placeholders.
  it.each([
    ['undefined usage', undefined],
    ['limit-only cleared usage', { limit_tokens: 200000 }],
    ['zero limit', { used_tokens: 100, limit_tokens: 0 }],
    ['negative limit', { used_tokens: 100, limit_tokens: -1 }],
    ['negative used tokens', { used_tokens: -1, limit_tokens: 200000 }],
  ] as const)('returns undefined for %s', (_label, usage) => {
    // Act and assert invalid or incomplete snapshots produce no display model.
    expect(formatContextUsage(usage)).toBeUndefined();
  });

  // Zero used tokens with a valid window is a real measurement, distinct from unknown telemetry.
  it('formats zero used tokens as 0% with normal tone', () => {
    // Act on a zero-token report.
    const result = formatContextUsage({ used_tokens: 0, limit_tokens: 200000 });

    // Assert zero renders as 0% with grouped counts.
    expect(result).toEqual({
      usedTokens: 0,
      limitTokens: 200000,
      actualPct: 0,
      clampedPct: 0,
      tone: 'normal',
      toneColor: 'var(--sf-accent)',
      detail: '0/200,000 (0%)',
    });
  });

  // Threshold boundaries apply after rounding to the nearest whole percent.
  it.each([
    [69000, 100000, 69, 'normal', 'var(--sf-accent)'],
    [69500, 100000, 70, 'warning', 'var(--sf-hl-warning)'],
    [70000, 100000, 70, 'warning', 'var(--sf-hl-warning)'],
    [89000, 100000, 89, 'warning', 'var(--sf-hl-warning)'],
    [89500, 100000, 90, 'danger', 'var(--sf-err-border)'],
    [90000, 100000, 90, 'danger', 'var(--sf-err-border)'],
  ] as const)(
    'classifies %i/%i as %i%% (%s)',
    (used, limit, expectedPct, expectedTone, expectedColor) => {
      // Act on boundary usage counts.
      const result = formatContextUsage({ used_tokens: used, limit_tokens: limit });

      // Assert threshold classification matches rounded utilization.
      expect(result).toMatchObject({
        actualPct: expectedPct,
        clampedPct: expectedPct,
        tone: expectedTone,
        toneColor: expectedColor,
      });
    },
  );

  // Overshoot clamps the visual ring and inline label to 100% while preserving exact popover counts.
  it('clamps visual percentage to 100% on overshoot while preserving exact popover detail', () => {
    // Act on usage exceeding the reported window capacity.
    const result = formatContextUsage({ used_tokens: 204120, limit_tokens: 200000 });

    // Assert clampedPct stops at 100 while detail preserves actual counts and percentage.
    expect(result).toEqual({
      usedTokens: 204120,
      limitTokens: 200000,
      actualPct: 102,
      clampedPct: 100,
      tone: 'danger',
      toneColor: 'var(--sf-err-border)',
      detail: '204,120/200,000 (102%)',
    });
  });
});

describe('formatExactTokens', () => {
  // Exact token counts use US-English thousands grouping across zero and large values.
  it.each([
    [0, '0'],
    [999, '999'],
    [184200, '184,200'],
    [12500000, '12,500,000'],
  ] as const)('formats %i as %s', (count, expected) => {
    expect(formatExactTokens(count)).toBe(expected);
  });
});

describe('formatCompactTokens', () => {
  // Compact token scaling trims .0 and promotes boundary rounding values without 1000K or 1000M.
  it.each([
    [0, '0'],
    [420, '420'],
    [999, '999'],
    [1000, '1K'],
    [1200, '1.2K'],
    [9949, '9.9K'],
    [9950, '10K'],
    [9995, '10K'],
    [10000, '10K'],
    [184200, '184K'],
    [999499, '999K'],
    [999500, '1M'],
    [1000000, '1M'],
    [1200000, '1.2M'],
    [12500000, '12.5M'],
    [99950000, '100M'],
    [120000000, '120M'],
    [999499999, '999M'],
    [999500000, '1B'],
    [1200000000, '1.2B'],
  ] as const)('formats %i as %s', (count, expected) => {
    expect(formatCompactTokens(count)).toBe(expected);
  });
});

describe('formatSessionCost', () => {
  // Invalid, negative, or blank-currency spend values produce no display text.
  it.each([
    ['negative amount', { amount: -0.01, currency: 'USD' }],
    ['NaN amount', { amount: Number.NaN, currency: 'USD' }],
    ['infinite amount', { amount: Number.POSITIVE_INFINITY, currency: 'USD' }],
    ['blank currency', { amount: 0.42, currency: '   ' }],
  ] as const)('returns undefined for %s', (_label, cost) => {
    expect(formatSessionCost(cost)).toBeUndefined();
  });

  // ISO currencies use adaptive fraction digits and custom units fall back cleanly.
  it.each([
    [{ amount: 0, currency: 'USD' }, '$0.00'],
    [{ amount: 0.42, currency: 'USD' }, '$0.42'],
    [{ amount: 1.42, currency: 'EUR' }, '€1.42'],
    [{ amount: 12.5, currency: 'usd' }, '$12.50'],
    [{ amount: 0.0035, currency: 'USD' }, '$0.0035'],
    [{ amount: 0.003, currency: 'USD' }, '$0.003'],
    [{ amount: 0.000042, currency: 'USD' }, '$0.000042'],
    [{ amount: 12.5, currency: 'credits' }, '12.5 credits'],
    [{ amount: 0, currency: 'credits' }, '0 credits'],
    [{ amount: 0.0035, currency: 'credits' }, '0.0035 credits'],
  ] as const)('formats %j as %s', (cost, expected) => {
    expect(formatSessionCost(cost)).toBe(expected);
  });
});

describe('formatSessionUsage', () => {
  // Missing, empty, or wholly invalid usage objects produce no display model.
  it.each([
    ['undefined usage', undefined],
    ['empty object', {}],
    [
      'all invalid metrics',
      {
        total_tokens: -1,
        input_tokens: Number.NaN,
        output_tokens: Number.POSITIVE_INFINITY,
        cached_input_tokens: -5,
        cost: { amount: -1, currency: 'USD' },
      },
    ],
  ] as const)('returns undefined for %s', (_label, usage) => {
    expect(formatSessionUsage(usage)).toBeUndefined();
  });

  // Full token and cost telemetry builds ordered breakdown rows with cached share of input.
  it('formats complete token and cost usage with cached input percentage', () => {
    // Act on a complete cumulative usage snapshot.
    const result = formatSessionUsage({
      total_tokens: 184200,
      input_tokens: 150000,
      output_tokens: 34200,
      cached_input_tokens: 120000,
      cost: { amount: 0.42, currency: 'USD' },
    });

    // Assert labels, accessibility text, and ordered breakdown rows.
    expect(result).toEqual({
      label: '184K tok, $0.42',
      compactLabel: '184K, $0.42',
      ariaLabel: 'Session usage: 184K tok, $0.42',
      rows: [
        { label: 'Total', value: '184,200' },
        { label: 'Input', value: '150,000' },
        { label: 'Cached', value: '120,000 (80%)' },
        { label: 'Output', value: '34,200' },
        { label: 'Cost', value: '$0.42' },
      ],
    });
  });

  // Cached input omits the percentage share whenever input_tokens is absent or zero.
  it('omits cached share percentage when input_tokens is missing or zero', () => {
    // Act on cached counts with missing and zero input_tokens.
    const missingInput = formatSessionUsage({ cached_input_tokens: 4500 });
    const zeroInput = formatSessionUsage({ input_tokens: 0, cached_input_tokens: 4500 });

    // Assert raw exact cached count without a bogus percentage.
    expect(missingInput).toEqual({
      label: '4.5K cached',
      compactLabel: '4.5K cached',
      ariaLabel: 'Session usage: 4.5K cached',
      rows: [{ label: 'Cached', value: '4,500' }],
    });
    expect(zeroInput).toEqual({
      label: '0 in',
      compactLabel: '0 in',
      ariaLabel: 'Session usage: 0 in',
      rows: [
        { label: 'Input', value: '0' },
        { label: 'Cached', value: '4,500' },
      ],
    });
  });

  // Explicit zeros, tokens-only, cost-only, and partial input/output metrics format independently.
  it.each([
    ['zero total tokens', { total_tokens: 0 }, '0 tok', '0 tok', [{ label: 'Total', value: '0' }]],
    [
      'tokens only',
      { total_tokens: 184000, input_tokens: 140000, output_tokens: 44000 },
      '184K tok',
      '184K tok',
      [
        { label: 'Total', value: '184,000' },
        { label: 'Input', value: '140,000' },
        { label: 'Output', value: '44,000' },
      ],
    ],
    [
      'cost only USD',
      { cost: { amount: 0.14, currency: 'USD' } },
      '$0.14',
      '$0.14',
      [{ label: 'Cost', value: '$0.14' }],
    ],
    [
      'cost only custom unit',
      { cost: { amount: 12.5, currency: 'credits' } },
      '12.5 credits',
      '12.5 credits',
      [{ label: 'Cost', value: '12.5 credits' }],
    ],
    [
      'input and output without total',
      { input_tokens: 12000, output_tokens: 3400 },
      '12K in / 3.4K out',
      '12K in / 3.4K out',
      [
        { label: 'Input', value: '12,000' },
        { label: 'Output', value: '3,400' },
      ],
    ],
    [
      'output only with cost',
      { output_tokens: 850, cost: { amount: 0.0025, currency: 'USD' } },
      '850 out, $0.0025',
      '850 out, $0.0025',
      [
        { label: 'Output', value: '850' },
        { label: 'Cost', value: '$0.0025' },
      ],
    ],
  ] as const)('formats %s independently', (_name, usage, label, compactLabel, rows) => {
    // Act on partial metric shapes.
    const result = formatSessionUsage(usage);

    // Assert only provided metrics appear in both summary and breakdown.
    expect(result).toEqual({
      label,
      compactLabel,
      ariaLabel: `Session usage: ${label}`,
      rows,
    });
  });
});
