import { render, screen } from '@testing-library/react';
import { expect, it } from 'vitest';
import { chatCallState, EntityIcon, sessionCallState } from './EntityIcon';

// Stop is a settled state; a new turn takes precedence over the previous stop.
it('maps stopped session and chat states without overriding active work', () => {
  // Act and assert both entity mappings, including resumed and normally completed sessions.
  expect(sessionCallState('idle', 'stopped')).toBe('stopped');
  expect(sessionCallState('running', 'stopped')).toBe('pending');
  expect(sessionCallState('idle', 'completed')).toBe('succeeded');
  expect(chatCallState('Stopped')).toBe('stopped');
  expect(chatCallState('Working', 'stopped')).toBe('pending');
  expect(chatCallState('Starting', 'stopped')).toBe('pending');
  expect(chatCallState('Active', 'stopped')).toBe('pending');
  expect(chatCallState('Failed', 'stopped')).toBe('failed');
});

// Stateful icons announce the lifecycle without requiring a caller-supplied title.
it('names stateful icons and hides decorative icons', () => {
  // Arrange and render icons without title overrides.
  render(
    <>
      <EntityIcon kind="subagent" callState="pending" />
      <EntityIcon kind="subagent" callState="failed" />
      <EntityIcon kind="subagent" callState="stopped" />
      <EntityIcon kind="chat" callState="pending" />
      <span data-testid="decorative">
        <EntityIcon kind="tool" />
      </span>
    </>,
  );

  // Assert named images expose matching SVG hover titles.
  for (const label of [
    'Subagent: running',
    'Subagent: failed',
    'Subagent: stopped',
    'Chat: working',
  ]) {
    const icon = screen.getByRole('img', { name: label });
    expect(icon).toHaveAttribute('aria-label', label);
    expect(icon.querySelector('title')?.textContent).toBe(label);
  }
  expect(screen.getByTestId('decorative').firstElementChild).toHaveAttribute('aria-hidden', 'true');
});
