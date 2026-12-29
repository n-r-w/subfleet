import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { AVAILABILITY_TTL_MS, FileAvailabilityStore } from './fileAvailabilityStore';

// Register one visible source, counting each supplied occurrence.
function observe(store: FileAvailabilityStore, key: string, ...tokens: string[]) {
  const counts = new Map<string, number>();
  for (const token of tokens) counts.set(token, (counts.get(token) ?? 0) + 1);
  return store.subscribe(key, counts, vi.fn());
}

// Advance past the frame that collects committed viewport rows.
const frame = () => vi.advanceTimersByTimeAsync(16);

// Read the requested grant tokens from a recorded fetch call.
function tokens(url: string) {
  return new URL(url, location.href).searchParams.getAll('token');
}

// Answer a probe with every requested grant available.
const available = async (url: string, _init?: RequestInit) =>
  Response.json({ available: tokens(url), expired: [] });

let store: FileAvailabilityStore;
let now: number;
const fetchProbe = vi.fn(available);

beforeEach(() => {
  vi.useFakeTimers();
  now = 0;
  store = new FileAvailabilityStore(() => now);
  fetchProbe.mockReset();
  vi.stubGlobal('fetch', fetchProbe);
});

afterEach(() => {
  store.dispose();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

// One viewport pass checks each token once in bounded requests across different sources.
it('coalesces visible rows into batches of at most 128 tokens', async () => {
  // Arrange two rows, with a shared token and enough unique tokens for two batches.
  const grants = Array.from({ length: 129 }, (_, index) => `grant-${index}`);
  observe(store, 'first', ...grants.slice(0, 60));
  observe(store, 'second', ...grants.slice(59));

  // Act by flushing the viewport frame.
  await frame();

  // Assert the shared grant is probed once and both chunks settle.
  expect(fetchProbe.mock.calls.map(([url]) => tokens(url))).toEqual([
    grants.slice(0, 128),
    grants.slice(128),
  ]);
  expect(store.state('grant-128')).toBe('available');
});

// A virtual remount reuses fresh grants, while stale or new occurrences trigger a probe.
it('checks stale revisits and additional occurrences without repeating fresh revisits', async () => {
  // Arrange a settled row, then scroll it out of view.
  observe(store, 'row', 'a');
  await frame();
  // Replacing a subscription simulates a virtual remount or row update.
  const release = observe(store, 'revisit', 'b');
  await frame();
  release();
  fetchProbe.mockClear();

  // Act and assert: a fresh remount displays its grant without another probe.
  now = AVAILABILITY_TTL_MS - 1;
  const unsubscribe = observe(store, 'revisit', 'b');
  await frame();
  expect(store.state('b')).toBe('available');
  expect(fetchProbe).not.toHaveBeenCalled();
  unsubscribe();

  // Act and assert: a stale remount and then a new reference both check the token.
  now++;
  const stale = observe(store, 'revisit', 'b');
  await frame();
  stale();
  observe(store, 'revisit', 'b', 'b');
  await frame();
  expect(fetchProbe.mock.calls.map(([url]) => tokens(url))).toEqual([['b'], ['b']]);
});

// Single-grant revocation rejects only that grant's old result even within a shared request.
it('rechecks only the revoked token and preserves its in-flight peers', async () => {
  // Arrange a shared probe that returns after revocation.
  let release!: (response: Response) => void;
  fetchProbe.mockImplementationOnce(() => new Promise((resolve) => (release = resolve)));
  observe(store, 'row', 'a', 'b');
  await frame();

  // Act by revoking one token and delivering its newer response and then the original batch.
  fetchProbe.mockResolvedValueOnce(Response.json({ available: [], expired: ['a'] }));
  store.invalidate('a');
  await frame();
  release(Response.json({ available: ['a', 'b'], expired: [] }));
  await vi.advanceTimersByTimeAsync(0);

  // Assert the original batch was not aborted but cannot overwrite the revoked token.
  expect(fetchProbe.mock.calls.map(([url]) => tokens(url))).toEqual([['a', 'b'], ['a']]);
  expect(fetchProbe.mock.calls[0]?.[1]?.signal?.aborted).toBe(false);
  expect(store.state('a')).toBe('expired');
  expect(store.state('b')).toBe('available');
});

// An epoch reset aborts old probes and rejects even a late successful response.
it('rechecks active grants and drops old cached results on epoch change', async () => {
  // Arrange a cached active grant and a separate in-flight check.
  observe(store, 'row', 'a');
  await frame();
  let release!: (response: Response) => void;
  fetchProbe.mockImplementationOnce(() => new Promise((resolve) => (release = resolve)));
  observe(store, 'other', 'b');
  await frame();

  // Act by advancing the epoch and settling both generations.
  fetchProbe.mockResolvedValueOnce(Response.json({ available: [], expired: ['b'] }));
  store.setEpoch(1);
  await frame();
  release(Response.json({ available: ['b'], expired: [] }));
  await vi.advanceTimersByTimeAsync(0);

  // Assert all active grants were rechecked, distinguishing missing and expired.
  expect(fetchProbe.mock.calls[1]?.[1]?.signal?.aborted).toBe(true);
  expect(tokens(fetchProbe.mock.calls[2]?.[0] ?? '').sort()).toEqual(['a', 'b']);
  expect(store.state('a')).toBe('missing');
  expect(store.state('b')).toBe('expired');
});

// A hidden workspace and a transient probe failure do not make a token permanently unavailable.
it('defers hidden requests until reveal and retries HTTP failures', async () => {
  // Arrange a hidden workspace and a failing first probe.
  let visibility = 'hidden';
  const spy = vi
    .spyOn(document, 'visibilityState', 'get')
    .mockImplementation(() => (visibility === 'hidden' ? 'hidden' : 'visible'));
  try {
    fetchProbe.mockResolvedValueOnce(Response.json({}, { status: 503 }));
    observe(store, 'row', 'a');
    await frame();
    expect(fetchProbe).not.toHaveBeenCalled();

    // Act by revealing the workspace and letting the retry timer run.
    visibility = 'visible';
    document.dispatchEvent(new Event('visibilitychange'));
    await frame();
    expect(store.state('a')).toBe('pending');
    await vi.advanceTimersByTimeAsync(2_000);

    // Assert a successful retry settles the grant.
    expect(fetchProbe).toHaveBeenCalledTimes(2);
    expect(store.state('a')).toBe('available');
  } finally {
    spy.mockRestore();
  }
});

// Cache pressure evicts the least recently seen, unsubscribed grant rather than a fresh peer.
it('evicts old unsubscribed entries above the 2048-entry cap', async () => {
  // Arrange the least recently used source, followed by 2,048 new grants.
  const releaseOld = observe(store, 'old', 'old');
  await frame();
  releaseOld();
  now++;
  const releaseNew = observe(
    store,
    'new',
    ...Array.from({ length: 2048 }, (_, index) => `new-${index}`),
  );
  await frame();
  releaseNew();
  fetchProbe.mockClear();

  // Act by revisiting the older source and the newer one.
  observe(store, 'old', 'old');
  observe(store, 'new', ...Array.from({ length: 2048 }, (_, index) => `new-${index}`));
  await frame();

  // Assert only the evicted token needs a request.
  expect(fetchProbe.mock.calls.map(([url]) => tokens(url))).toEqual([['old']]);
});
