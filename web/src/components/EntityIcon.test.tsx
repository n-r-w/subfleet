import { expect, it } from 'vitest';
import { chatCallState, sessionCallState } from './EntityIcon';

// Stop is a settled state; a new turn takes precedence over the previous stop.
it('maps stopped session and chat states without overriding active work', () => {
  // Act and assert both entity mappings, including resumed and normally completed sessions.
  expect(sessionCallState('idle', 'stopped')).toBe('stopped');
  expect(sessionCallState('running', 'stopped')).toBe('pending');
  expect(sessionCallState('idle', 'completed')).toBe('succeeded');
  expect(chatCallState('Stopped')).toBe('stopped');
  expect(chatCallState('Working')).toBe('pending');
  expect(chatCallState('Failed')).toBe('failed');
});
