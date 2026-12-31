import { describe, expect, it } from 'vitest';
import { formatContextUsage } from './metricsFormat';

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
