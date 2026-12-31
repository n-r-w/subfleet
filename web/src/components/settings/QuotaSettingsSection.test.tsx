import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { WebQuotaSubscription } from '../../api/types';
import type { QuotaController } from '../../state/useQuota';
import QuotaSettingsSection from './QuotaSettingsSection';

/** Builds a QuotaController stub for Settings section tests. */
function makeQuotaController(overrides: Partial<QuotaController> = {}): QuotaController {
  const subscriptions: WebQuotaSubscription[] = overrides.subscriptions ?? [
    {
      id: 'antigravity:default',
      name: 'Antigravity',
      short_name: 'AGY',
      enabled: true,
      has_error: false,
      summary_windows: [],
    },
    {
      id: 'codex:default',
      name: 'Codex',
      short_name: 'Codex',
      enabled: false,
      plan: 'Prolite',
      has_error: false,
      summary_windows: [],
    },
  ];
  return {
    live: true,
    displayMode: 'remaining',
    refreshing: false,
    subscriptions,
    visibleSubscriptions: subscriptions.filter((s) => s.enabled),
    popoverOpen: false,
    setPopoverOpen: vi.fn(),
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

describe('QuotaSettingsSection', () => {
  // Omits the section completely when no quota-capable subscriptions are discovered.
  it('omits the section when no subscriptions are discovered', () => {
    // Arrange empty discovered subscription list.
    const { container } = render(
      <QuotaSettingsSection quota={makeQuotaController({ subscriptions: [] })} />,
    );

    // Assert nothing renders.
    expect(container).toBeEmptyDOMElement();
  });

  // Lists all discovered subscriptions including disabled ones, toggles them, disables switches offline, and displays save errors.
  it('renders switches for enabled and disabled subscriptions, handles toggles, offline state, and save errors', () => {
    // Arrange one enabled and one disabled subscription with a plan label.
    const setSubscriptionEnabled = vi.fn();
    const { rerender } = render(
      <QuotaSettingsSection
        quota={makeQuotaController({ setSubscriptionEnabled, saveError: 'validation failed' })}
      />,
    );

    // Assert heading, names, optional plan, switch checked states, note, and inline save error.
    expect(screen.getByText('Subscription quota')).toBeVisible();
    expect(screen.getByText('Antigravity')).toBeVisible();
    expect(screen.getByText('Codex')).toBeVisible();
    expect(screen.getByText('· Prolite')).toBeVisible();
    expect(screen.getByRole('alert')).toHaveTextContent('validation failed');

    const agySwitch = screen.getByRole('switch', { name: 'Enable Antigravity quota' });
    const codexSwitch = screen.getByRole('switch', { name: 'Enable Codex quota' });
    expect(agySwitch).toBeChecked();
    expect(codexSwitch).not.toBeChecked();

    // Act by toggling both switches.
    fireEvent.click(agySwitch);
    fireEvent.click(codexSwitch);
    expect(setSubscriptionEnabled).toHaveBeenNthCalledWith(1, 'antigravity:default', false);
    expect(setSubscriptionEnabled).toHaveBeenNthCalledWith(2, 'codex:default', true);

    // Act by rendering with all subscriptions disabled while disconnected; assert section stays visible and switches are disabled.
    const allDisabled = makeQuotaController().subscriptions.map((s) => ({ ...s, enabled: false }));
    rerender(
      <QuotaSettingsSection
        quota={makeQuotaController({
          live: false,
          subscriptions: allDisabled,
          visibleSubscriptions: [],
        })}
      />,
    );
    expect(screen.getByText('Subscription quota')).toBeVisible();
    expect(screen.getByRole('switch', { name: 'Enable Antigravity quota' })).toBeDisabled();
    expect(screen.getByRole('switch', { name: 'Enable Codex quota' })).toBeDisabled();
  });
});
