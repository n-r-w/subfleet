import { useSyncExternalStore } from 'react';
import { liveClock } from './liveClock';

// An inactive leaf neither starts nor observes the shared clock.
const ignore = () => () => {};
const inactive = () => undefined;

// Observes clock updates only while this timing leaf needs them.
export function useLiveTick(active: boolean) {
  return useSyncExternalStore(
    active ? liveClock.subscribe : ignore,
    active ? liveClock.getSnapshot : inactive,
  );
}
