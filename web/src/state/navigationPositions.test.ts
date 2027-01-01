import { expect, it, vi } from 'vitest';
import { NavigationPositionStore } from './navigationPositions';

const snapshot = {
  kind: 'file',
  documentKey: 'file',
  mode: 'raw',
  scrollLeft: 10,
  scrollTop: 42,
} as const;
// Only retained visits for the correct document may restore a snapshot.
it('persists retained visits with document identity', () => {
  // Arrange
  const positions = new NavigationPositionStore();
  positions.set('a', snapshot);
  positions.set('b', snapshot);
  // Act
  positions.pruneToVisitIds(new Set(['b']));
  positions.flush(sessionStorage);
  const restored = new NavigationPositionStore();
  restored.hydrate(sessionStorage);
  // Assert
  expect(restored.get('b', 'file')).toEqual(snapshot);
  expect(restored.get('b', 'other')).toBeUndefined();
  expect(restored.get('a', 'file')).toBeUndefined();
});
// Restricted storage does not disable in-memory restoration.
it('keeps working when storage throws', () => {
  // Arrange
  const store = new NavigationPositionStore();
  const fail = () => {
    throw Error('disabled');
  };
  const storage = { getItem: vi.fn(fail), setItem: vi.fn(fail) };
  // Act
  store.hydrate(storage);
  store.set('a', snapshot);
  store.flush(storage);
  // Assert
  expect(store.get('a', 'file')).toEqual(snapshot);
});
