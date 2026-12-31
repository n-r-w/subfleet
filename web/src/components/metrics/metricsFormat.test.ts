import { describe, expect, it } from 'vitest';
import {
  formatCompactTokens,
  formatContextUsage,
  formatExactTokens,
  formatSessionCost,
  formatSessionUsage,
} from './metricsFormat';

describe('formatContextUsage', () => {
  // Missing, cleared, or zero-capacity context windows are omitted rather than rendered as placeholders.
  it.each([
    ['undefined usage', undefined],
    ['limit-only cleared usage', { limit_tokens: 200000 }],
    ['zero limit', { used_tokens: 100, limit_tokens: 0 }],
  ] as const)('returns undefined for %s', (_label, usage) => {
    // Act and assert absent or cleared snapshots produce no display model.
    expect(formatContextUsage(usage)).toBeUndefined();
  });

  // Zero used tokens with a valid window is a real measurement, distinct from unknown telemetry.
  it('formats zero used tokens as 0% with normal tone', () => {
    // Act on a zero-token report.
    const result = formatContextUsage({ used_tokens: 0, limit_tokens: 200000 });

    // Assert zero renders as 0% with grouped counts and normal tone.
    expect(result).toMatchObject({
      clampedPct: 0,
      tone: 'normal',
      detail: '0/200,000 (0%)',
    });
  });

  // Threshold boundaries apply after rounding to the nearest whole percent.
  it.each([
    [69000, 100000, 69, 'normal'],
    [69500, 100000, 70, 'warning'],
    [70000, 100000, 70, 'warning'],
    [89000, 100000, 89, 'warning'],
    [89500, 100000, 90, 'danger'],
    [90000, 100000, 90, 'danger'],
  ] as const)('classifies %i/%i as %i%% (%s)', (used, limit, expectedPct, expectedTone) => {
    // Act on boundary usage counts.
    const result = formatContextUsage({ used_tokens: used, limit_tokens: limit });

    // Assert threshold classification matches rounded utilization.
    expect(result).toMatchObject({
      clampedPct: expectedPct,
      tone: expectedTone,
    });
  });

  // Overshoot clamps the visual ring and inline label to 100% while preserving exact popover counts.
  it('clamps visual percentage to 100% on overshoot while preserving exact popover detail', () => {
    // Act on usage exceeding the reported window capacity.
    const result = formatContextUsage({ used_tokens: 204120, limit_tokens: 200000 });

    // Assert clampedPct stops at 100 while detail preserves actual counts and percentage.
    expect(result).toMatchObject({
      clampedPct: 100,
      tone: 'danger',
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
  // Blank currency labels produce no display text.
  it('returns undefined for blank currency', () => {
    expect(formatSessionCost({ amount: 0.42, currency: '   ' })).toBeUndefined();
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
  // Missing or empty usage objects produce no display model.
  it.each([
    ['undefined usage', undefined],
    ['empty object', {}],
  ] as const)('returns undefined for %s', (_label, usage) => {
    expect(formatSessionUsage(usage)).toBeUndefined();
  });

  // Full token and cost telemetry builds structured inline parts and breakdown rows with cached share of input.
  it('formats complete token and cost usage with cached input percentage', () => {
    // Act on a complete cumulative usage snapshot.
    const result = formatSessionUsage({
      total_tokens: 184200,
      input_tokens: 150000,
      output_tokens: 34200,
      cached_input_tokens: 120000,
      cost: { amount: 0.42, currency: 'USD' },
    });

    // Assert structured inline parts, accessible summary, and exact breakdown values with cached share.
    expect(result).toEqual({
      tokenText: '184K',
      tokenUnit: ' tok',
      costSuffix: ', $0.42',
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
    expect(missingInput).toMatchObject({
      tokenText: '4.5K cached',
      tokenUnit: undefined,
      ariaLabel: 'Session usage: 4.5K cached',
      rows: [{ label: 'Cached', value: '4,500' }],
    });
    expect(zeroInput).toMatchObject({
      tokenText: '0 in',
      tokenUnit: undefined,
      ariaLabel: 'Session usage: 0 in',
      rows: [
        { label: 'Input', value: '0' },
        { label: 'Cached', value: '4,500' },
      ],
    });
  });

  // Explicit zeros, tokens-only, cost-only, and partial input/output metrics format independently.
  it.each([
    [
      'zero total tokens',
      { total_tokens: 0 },
      {
        tokenText: '0',
        tokenUnit: ' tok',
        costSuffix: undefined,
        ariaLabel: 'Session usage: 0 tok',
        rows: [{ label: 'Total', value: '0' }],
      },
    ],
    [
      'tokens only',
      { total_tokens: 184000, input_tokens: 140000, output_tokens: 44000 },
      {
        tokenText: '184K',
        tokenUnit: ' tok',
        costSuffix: undefined,
        ariaLabel: 'Session usage: 184K tok',
        rows: [
          { label: 'Total', value: '184,000' },
          { label: 'Input', value: '140,000' },
          { label: 'Output', value: '44,000' },
        ],
      },
    ],
    [
      'cost only USD',
      { cost: { amount: 0.14, currency: 'USD' } },
      {
        tokenText: undefined,
        tokenUnit: undefined,
        costSuffix: '$0.14',
        ariaLabel: 'Session usage: $0.14',
        rows: [{ label: 'Cost', value: '$0.14' }],
      },
    ],
    [
      'cost only custom unit',
      { cost: { amount: 12.5, currency: 'credits' } },
      {
        tokenText: undefined,
        tokenUnit: undefined,
        costSuffix: '12.5 credits',
        ariaLabel: 'Session usage: 12.5 credits',
        rows: [{ label: 'Cost', value: '12.5 credits' }],
      },
    ],
    [
      'input and output without total',
      { input_tokens: 12000, output_tokens: 3400 },
      {
        tokenText: '12K in / 3.4K out',
        tokenUnit: undefined,
        costSuffix: undefined,
        ariaLabel: 'Session usage: 12K in / 3.4K out',
        rows: [
          { label: 'Input', value: '12,000' },
          { label: 'Output', value: '3,400' },
        ],
      },
    ],
    [
      'output only with cost',
      { output_tokens: 850, cost: { amount: 0.0025, currency: 'USD' } },
      {
        tokenText: '850 out',
        tokenUnit: undefined,
        costSuffix: ', $0.0025',
        ariaLabel: 'Session usage: 850 out, $0.0025',
        rows: [
          { label: 'Output', value: '850' },
          { label: 'Cost', value: '$0.0025' },
        ],
      },
    ],
  ] as const)('formats %s independently', (_name, usage, expected) => {
    // Act on partial metric shapes.
    const result = formatSessionUsage(usage);

    // Assert only provided metrics appear in both summary parts and breakdown rows.
    expect(result).toEqual(expected);
  });
});
