import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { QuotaDisplayMode, WebQuotaSubscription } from '../../api/types';
import type { QuotaController } from '../../state/useQuota';
import { TopBarQuota } from './TopBarQuota';

/** Builds a QuotaController stub for deterministic TopBarQuota UI tests. */
function makeQuotaController(overrides: Partial<QuotaController> = {}): QuotaController {
  const subscriptions: WebQuotaSubscription[] = overrides.subscriptions ?? [
    {
      id: 'antigravity:default',
      name: 'Antigravity',
      short_name: 'AGY',
      enabled: true,
      updated_at: '2026-12-30T09:58:12Z',
      has_error: false,
      summary_windows: [
        {
          key: '5h',
          label: '5h',
          duration_seconds: 18000,
          remaining_percent: 87,
          reset_at: '2026-12-30T13:28:12Z',
        },
        {
          key: 'wk',
          label: 'Weekly',
          duration_seconds: 604800,
          remaining_percent: 77,
          reset_at: '2027-01-03T11:58:12Z',
        },
      ],
      groups: [
        {
          name: 'Gemini Models',
          description: 'Models within this group: Gemini Neon, Gemini Carbon',
          windows: [
            {
              key: '5h',
              label: '5h',
              duration_seconds: 18000,
              remaining_percent: 87,
              reset_at: '2026-12-30T13:28:12Z',
            },
            {
              key: 'wk',
              label: 'Weekly',
              duration_seconds: 604800,
              remaining_percent: 77,
              reset_at: '2027-01-03T11:58:12Z',
            },
          ],
        },
        {
          name: 'Claude and GPT models',
          description: 'Models within this group: Claude Opus 5.5',
          windows: [
            {
              key: '5h',
              label: '5h',
              duration_seconds: 18000,
              remaining_percent: 100,
            },
            {
              key: 'wk',
              label: 'Weekly',
              duration_seconds: 604800,
              remaining_percent: 100,
            },
          ],
        },
      ],
    },
    {
      id: 'codex:default',
      name: 'Codex',
      short_name: 'Codex',
      enabled: true,
      plan: 'Prolite',
      updated_at: '2026-12-30T09:58:12Z',
      has_error: false,
      summary_windows: [
        {
          key: 'wk',
          label: 'Weekly',
          duration_seconds: 604800,
          remaining_percent: 73,
          reset_at: '2027-01-06T18:58:12Z',
        },
      ],
      credits: { unlimited: false, balance: '62238.3570750000' },
      groups: [
        {
          name: 'Default',
          windows: [
            {
              key: 'wk',
              label: 'Weekly',
              duration_seconds: 604800,
              remaining_percent: 73,
              reset_at: '2027-01-06T18:58:12Z',
            },
          ],
        },
      ],
    },
  ];
  return {
    live: true,
    displayMode: 'remaining',
    updatedAt: '2026-12-30T09:58:12Z',
    refreshing: false,
    subscriptions,
    visibleSubscriptions: subscriptions.filter((s) => s.enabled),
    popoverOpen: false,
    setPopoverOpen: vi.fn(),
    summaryError: null,
    retrySummary: vi.fn(),
    detailLoading: false,
    detailError: null,
    retryDetail: vi.fn(),
    saveError: null,
    refreshError: null,
    setDisplayMode: vi.fn(),
    setSubscriptionEnabled: vi.fn(),
    refresh: vi.fn(),
    ...overrides,
  };
}

describe('TopBarQuota', () => {
  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  // Hides both the quota trigger and its divider when disconnected or when no enabled subscription has data or error.
  it('omits indicator and divider when disconnected or when no enabled subscriptions are visible', () => {
    // Arrange disconnected quota state.
    const disconnectedQuota = makeQuotaController({ live: false });

    // Act by rendering in the disconnected state.
    const { container, rerender } = render(<TopBarQuota quota={disconnectedQuota} />);

    // Assert nothing renders while disconnected.
    expect(container).toBeEmptyDOMElement();

    // Act by switching to live with zero visible subscriptions.
    rerender(<TopBarQuota quota={makeQuotaController({ visibleSubscriptions: [] })} />);

    // Assert nothing renders when zero subscriptions are visible.
    expect(container).toBeEmptyDOMElement();
  });

  // Desktop TopBar omits percentages at rest, centers single-window bars, shows pace ticks, and collapses to worst-case compact gauge.
  it('renders desktop bars without rest percentages, single-window alignment, compact bottleneck gauge, and tooltip summary', () => {
    // Arrange fixed clock aligned with fixture timestamps.
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-12-30T09:58:12Z'));
    const setPopoverOpen = vi.fn();
    const quota = makeQuotaController({ setPopoverOpen });

    // Act by rendering the closed TopBar trigger.
    const { container } = render(<TopBarQuota quota={quota} />);

    // Assert divider + trigger exist, desktop strip shows short labels and countdowns without percentages.
    expect(container.querySelector('.sf-view-header-divider')).not.toBeNull();
    const trigger = screen.getByRole('button', { name: 'Subscription quota' });
    const desktopStrip = trigger.querySelector('.sf-q-full');
    expect(desktopStrip).not.toBeNull();
    expect(desktopStrip).toHaveTextContent('AGY');
    expect(desktopStrip).toHaveTextContent('3h');
    expect(desktopStrip).toHaveTextContent('4d');
    expect(desktopStrip).toHaveTextContent('Codex');
    expect(desktopStrip).toHaveTextContent('7d');
    expect(desktopStrip).not.toHaveTextContent('%');
    expect(desktopStrip?.querySelectorAll('.sf-q-bt-row.is-single')).toHaveLength(1);
    expect(desktopStrip?.querySelectorAll('.sf-q-pace-tick')).toHaveLength(3);

    // Assert compact narrow gauge reflects the worst-case remaining window (Codex 73%).
    const compact = trigger.querySelector('.sf-q-compact-pill');
    expect(compact).toHaveTextContent('73%');

    // Assert closed tooltip summarizes summary windows.
    expect(trigger.getAttribute('title')).toContain('Antigravity:');
    expect(trigger.getAttribute('title')).toContain('87% remaining');
    expect(trigger.getAttribute('title')).toContain('Codex:');
    expect(trigger.getAttribute('title')).toContain('73% remaining');

    // Act by clicking trigger to open popover.
    fireEvent.click(trigger);
    expect(setPopoverOpen).toHaveBeenCalledWith(true);
  });

  // Popover renders groups (omitting redundant single-group heading), credits, mode toggle, refresh button, and closes on Escape.
  it('renders unified breakdown popover with groups, credits, mode switching, manual refresh, and Escape dismissal', async () => {
    // Arrange fixed clock and open popover state.
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-12-30T09:58:12Z'));
    const setPopoverOpen = vi.fn();
    const setDisplayMode = vi.fn();
    const refresh = vi.fn();
    const quota = makeQuotaController({
      popoverOpen: true,
      setPopoverOpen,
      setDisplayMode,
      refresh,
    });

    // Act by rendering with the popover open.
    const { rerender } = render(<TopBarQuota quota={quota} />);

    // Assert header, multi-group headings with tooltip, omitted single-group heading, credits, and unused dash.
    const dialog = screen.getByRole('dialog', { name: 'Subscription quota' });
    expect(dialog).toHaveTextContent('Subscription quota');
    expect(dialog).toHaveTextContent('Gemini Models');
    expect(dialog).toHaveTextContent('Claude and GPT models');
    expect(dialog).not.toHaveTextContent('Default');
    expect(dialog).toHaveTextContent('Codex');
    expect(dialog).toHaveTextContent('Prolite');
    expect(dialog).toHaveTextContent('Credits: 62,238');
    expect(dialog).toHaveTextContent('87%');
    expect(dialog).toHaveTextContent('73%');
    expect(dialog).toHaveTextContent('—');
    expect(screen.getByText('Gemini Models')).toHaveAttribute(
      'title',
      'Models within this group: Gemini Neon, Gemini Carbon',
    );

    // Act by clicking Used mode and Refresh button.
    fireEvent.click(screen.getByRole('button', { name: 'Used' }));
    expect(setDisplayMode).toHaveBeenCalledWith('used');
    fireEvent.click(screen.getByRole('button', { name: 'Refresh quotas' }));
    expect(refresh).toHaveBeenCalledOnce();

    // Act by re-rendering in Used mode.
    rerender(
      <TopBarQuota
        quota={makeQuotaController({ popoverOpen: true, displayMode: 'used' as QuotaDisplayMode })}
      />,
    );

    // Assert popover rows and compact gauge display Used percentages.
    const usedDialog = screen.getByRole('dialog', { name: 'Subscription quota' });
    expect(usedDialog).toHaveTextContent('13%');
    expect(usedDialog).toHaveTextContent('27%');
    expect(usedDialog).toHaveTextContent('0%');
    const trigger = screen.getByRole('button', { name: 'Subscription quota' });
    expect(trigger.querySelector('.sf-q-compact-pill')).toHaveTextContent('27%');

    // Act by pressing Escape; assert popover closes and focus returns to trigger.
    rerender(<TopBarQuota quota={quota} />);
    fireEvent.keyDown(document, { key: 'Escape' });
    expect(setPopoverOpen).toHaveBeenCalledWith(false);
    expect(trigger).toHaveFocus();
  });

  // Stale cached data, uncached initial errors, exhausted windows, and detail fetch failures render distinct diagnostics without fabricating bars.
  it('renders exhausted countdowns, stale badges, uncached error cards without bars, and detail retry', () => {
    // Arrange stale Antigravity with exhausted 0% window and uncached failing Codex.
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-12-30T09:58:12Z'));
    const retryDetail = vi.fn();
    const subscriptions: WebQuotaSubscription[] = [
      {
        id: 'antigravity:default',
        name: 'Antigravity',
        short_name: 'AGY',
        enabled: true,
        updated_at: '2026-12-30T08:40:00Z',
        has_error: true,
        error: 'agy usage timed out after 15s',
        summary_windows: [
          {
            key: '5h',
            label: '5h',
            duration_seconds: 18000,
            remaining_percent: 0,
            reset_at: '2026-12-30T11:10:12Z',
          },
        ],
        groups: [
          {
            name: 'Gemini Models',
            windows: [
              {
                key: '5h',
                label: '5h',
                duration_seconds: 18000,
                remaining_percent: 0,
                reset_at: '2026-12-30T11:10:12Z',
              },
            ],
          },
        ],
      },
      {
        id: 'codex:default',
        name: 'Codex',
        short_name: 'Codex',
        enabled: true,
        has_error: true,
        error: 'codex account authentication required to read rate limits',
        summary_windows: [],
        groups: [],
      },
    ];
    const quota = makeQuotaController({
      popoverOpen: true,
      subscriptions,
      visibleSubscriptions: subscriptions,
      detailError: 'failed to load detail',
      retryDetail,
    });

    // Act by rendering with stale, error-only, exhausted, and detail-error states.
    render(<TopBarQuota quota={quota} />);

    // Assert TopBar exhausted countdown text, stale/error classes, compact pill text/alert, and tooltip cues.
    const trigger = screen.getByRole('button', { name: 'Subscription quota' });
    expect(trigger.querySelector('.sf-q-full')).toHaveTextContent('1h:12m');
    expect(trigger.querySelector('.sf-q-item.is-stale')).not.toBeNull();
    expect(trigger.querySelector('.sf-q-item.is-error-only')).not.toBeNull();
    expect(trigger.querySelector('.sf-q-compact-pill')).toHaveTextContent('0% · 1h:12m');
    expect(trigger.querySelector('.sf-q-compact-alert.is-error')).not.toBeNull();
    expect(trigger.getAttribute('title')).toContain('Stale (click for details)');
    expect(trigger.getAttribute('title')).toContain('Refresh failed (click for details)');

    // Assert Popover stale tag, full errors, zero bars for Codex, and inline detail Retry.
    const dialog = screen.getByRole('dialog', { name: 'Subscription quota' });
    expect(dialog).toHaveTextContent('Stale ·');
    expect(dialog).toHaveTextContent('agy usage timed out after 15s');
    expect(dialog).toHaveTextContent('codex account authentication required to read rate limits');
    const sections = dialog.querySelectorAll('.sf-qp-provider');
    expect(sections).toHaveLength(2);
    expect(sections[0]?.querySelectorAll('.sf-qp-row')).toHaveLength(1);
    expect(sections[1]?.querySelectorAll('.sf-qp-row')).toHaveLength(0);

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(retryDetail).toHaveBeenCalledOnce();
  });

  // Error-only subscriptions without any cached windows render a red error marker in the compact gauge.
  it('renders error-only compact gauge when all enabled subscriptions lack cached windows', () => {
    // Arrange only an uncached failing subscription.
    const subscriptions: WebQuotaSubscription[] = [
      {
        id: 'codex:default',
        name: 'Codex',
        short_name: 'Codex',
        enabled: true,
        has_error: true,
        summary_windows: [],
      },
    ];
    const quota = makeQuotaController({ subscriptions, visibleSubscriptions: subscriptions });

    // Act by rendering the TopBar quota indicator.
    render(<TopBarQuota quota={quota} />);

    // Assert compact gauge shows red error marker and fallback label rather than a percentage.
    const trigger = screen.getByRole('button', { name: 'Subscription quota' });
    const compact = trigger.querySelector('.sf-q-compact-pill');
    expect(compact?.querySelector('.sf-q-stale-mark.is-error')).not.toBeNull();
    expect(compact).toHaveTextContent('Quota');
  });

  // Disables the refresh button while a refresh is already active.
  it('disables the manual refresh button while refreshing', async () => {
    // Arrange open popover with refreshing=true.
    const refresh = vi.fn();
    const quota = makeQuotaController({ popoverOpen: true, refreshing: true, refresh });

    // Act by rendering the open popover and clicking the disabled refresh button.
    render(<TopBarQuota quota={quota} />);
    const refreshBtn = screen.getByRole('button', { name: 'Refresh quotas' });
    fireEvent.click(refreshBtn);

    // Assert refresh button is disabled and does not invoke refresh.
    expect(refreshBtn).toBeDisabled();
    await waitFor(() => expect(refresh).not.toHaveBeenCalled());
  });

  // Renders desktop error marker and measured bars without fabricating a stale timestamp when a cold sparse push accompanies a probe error.
  it('renders desktop error marker alongside measured bars without a stale timestamp when updated_at is absent', () => {
    // Arrange a subscription with a live pushed summary window, has_error=true, and no updated_at baseline.
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-12-30T09:58:12Z'));
    const subscriptions: WebQuotaSubscription[] = [
      {
        id: 'codex:default',
        name: 'Codex',
        short_name: 'Codex',
        enabled: true,
        has_error: true,
        error: 'codex app-server pull timed out',
        summary_windows: [
          {
            key: '5h',
            label: '5h',
            duration_seconds: 18000,
            remaining_percent: 64,
            reset_at: '2026-12-30T13:28:12Z',
          },
        ],
        groups: [
          {
            name: 'Default',
            windows: [
              {
                key: '5h',
                label: '5h',
                duration_seconds: 18000,
                remaining_percent: 64,
                reset_at: '2026-12-30T13:28:12Z',
              },
            ],
          },
        ],
      },
    ];

    // Act by rendering the desktop strip with the popover open.
    render(
      <TopBarQuota
        quota={makeQuotaController({
          popoverOpen: true,
          updatedAt: undefined,
          subscriptions,
          visibleSubscriptions: subscriptions,
        })}
      />,
    );

    // Assert desktop strip renders measured bar and red error marker, while popover shows full error without a fabricated Stale timestamp.
    const trigger = screen.getByRole('button', { name: 'Subscription quota' });
    const desktopStrip = trigger.querySelector('.sf-q-full');
    expect(desktopStrip?.querySelector('.sf-q-bt-track')).not.toBeNull();
    expect(desktopStrip?.querySelector('.sf-q-stale-mark.is-error')).toHaveTextContent('!');

    const dialog = screen.getByRole('dialog', { name: 'Subscription quota' });
    expect(dialog).toHaveTextContent('codex app-server pull timed out');
    expect(dialog).not.toHaveTextContent('Stale ·');
  });

  // Disables the Remaining / Used orientation toggle when zero quota windows exist across visible subscriptions.
  it('disables display mode buttons when all visible subscriptions have zero windows', () => {
    // Arrange open popover with only an uncached failing subscription and zero windows.
    const setDisplayMode = vi.fn();
    const subscriptions: WebQuotaSubscription[] = [
      {
        id: 'codex:default',
        name: 'Codex',
        short_name: 'Codex',
        enabled: true,
        has_error: true,
        error: 'codex account authentication required',
        summary_windows: [],
        groups: [],
      },
    ];

    // Act by rendering the popover and attempting to click the mode buttons.
    render(
      <TopBarQuota
        quota={makeQuotaController({
          popoverOpen: true,
          subscriptions,
          visibleSubscriptions: subscriptions,
          setDisplayMode,
        })}
      />,
    );

    // Assert both orientation buttons are disabled and clicks do not trigger preference changes.
    const remainingBtn = screen.getByRole('button', { name: 'Remaining' });
    const usedBtn = screen.getByRole('button', { name: 'Used' });
    expect(remainingBtn).toBeDisabled();
    expect(usedBtn).toBeDisabled();
    fireEvent.click(usedBtn);
    expect(setDisplayMode).not.toHaveBeenCalled();
  });
});
