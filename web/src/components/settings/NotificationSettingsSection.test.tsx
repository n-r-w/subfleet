import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { NotificationPreferences } from '../../state/useNotifications';
import NotificationSettingsSection from './NotificationSettingsSection';

/** Builds a NotificationPreferences stub for Settings > General tests. */
function makeNotifications(
  overrides: Partial<NotificationPreferences> = {},
): NotificationPreferences {
  return {
    enabled: false,
    intervalSeconds: 30,
    setEnabled: vi.fn(),
    setIntervalSeconds: vi.fn(),
    ...overrides,
  };
}

describe('NotificationSettingsSection', () => {
  // Renders the toggle and disabled interval while preserving the saved value when turned off.
  it('disables the sound interval input while off and preserves its value when toggled', () => {
    // Arrange disabled notifications with a custom persisted interval.
    const setEnabled = vi.fn();
    const notifications = makeNotifications({
      enabled: false,
      intervalSeconds: 45,
      setEnabled,
    });

    // Act by rendering the section.
    render(<NotificationSettingsSection notifications={notifications} />);

    // Assert heading, unchecked switch linked via label, and disabled interval keeping 45.
    expect(screen.getByText('Notifications')).toBeVisible();
    const toggle = screen.getByRole('switch', { name: 'Enable notifications' });
    const interval = screen.getByRole('spinbutton', { name: 'Sound interval' });
    expect(toggle).not.toBeChecked();
    expect(interval).toBeDisabled();
    expect(interval).toHaveValue(45);

    // Act by clicking the toggle switch.
    fireEvent.click(toggle);

    // Assert enabling delegates cleanly to the preferences controller with a single boolean arg.
    expect(setEnabled).toHaveBeenCalledWith(true);
  });

  // Validates positive integer edits (including durations over one day) without redundant blur commits.
  it('commits valid positive integer intervals and restores the saved value on invalid blur', () => {
    // Arrange enabled notifications with default 30-second interval.
    const setIntervalSeconds = vi.fn();
    const { rerender } = render(
      <NotificationSettingsSection
        notifications={makeNotifications({
          enabled: true,
          intervalSeconds: 30,
          setIntervalSeconds,
        })}
      />,
    );

    const interval = screen.getByRole('spinbutton', { name: 'Sound interval' });
    expect(interval).toBeEnabled();

    // Act by clearing the input and blurring without entering a valid positive number.
    fireEvent.change(interval, { target: { value: '' } });
    expect(setIntervalSeconds).not.toHaveBeenCalled();
    fireEvent.blur(interval);

    // Assert the input restores the last committed value.
    expect(interval).toHaveValue(30);

    // Act by entering 0 (invalid) and blurring.
    fireEvent.change(interval, { target: { value: '0' } });
    expect(setIntervalSeconds).not.toHaveBeenCalled();
    fireEvent.blur(interval);
    expect(interval).toHaveValue(30);

    // Act by entering a valid positive integer over one day with leading zero, focusing, and pressing Enter.
    interval.focus();
    fireEvent.change(interval, { target: { value: '090000' } });
    expect(setIntervalSeconds).toHaveBeenCalledTimes(1);
    expect(setIntervalSeconds).toHaveBeenCalledWith(90000);

    rerender(
      <NotificationSettingsSection
        notifications={makeNotifications({
          enabled: true,
          intervalSeconds: 90000,
          setIntervalSeconds,
        })}
      />,
    );
    fireEvent.keyDown(interval, { key: 'Enter' });
    expect(interval).not.toHaveFocus();
    expect(interval).toHaveDisplayValue('90000');
    expect(setIntervalSeconds).toHaveBeenCalledTimes(1);

    // Act by receiving a synced external interval change from another tab.
    rerender(
      <NotificationSettingsSection
        notifications={makeNotifications({
          enabled: true,
          intervalSeconds: 90,
          setIntervalSeconds,
        })}
      />,
    );
    expect(interval).toHaveValue(90);
  });
});
