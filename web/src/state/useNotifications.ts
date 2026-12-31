import { createStore, type UseStore, update } from 'idb-keyval';
import { type RefObject, useEffect, useLayoutEffect, useMemo, useRef } from 'react';
import baseFaviconSvg from '../../public/favicon.svg?raw';
import type { AlertOutcome, AlertsSnapshot } from './useOutcomes';
import { useStoredValue } from './usePreference';
import type { StreamConnectionState } from './useWebStream';

/** Browser storage keys shared across same-origin Workbench tabs. */
const NOTIFICATIONS_ENABLED_KEY = 'subfleet:notifications-enabled';
const NOTIFICATIONS_INTERVAL_KEY = 'subfleet:notifications-interval';
const SOUND_LEDGER_STORAGE_KEY = 'subfleet:notifications-sound-ledger';

/** IndexedDB database, object store, and entry key for atomic cross-tab sound deduplication. */
const SOUND_LEDGER_DB = 'subfleet-notifications';
const SOUND_LEDGER_STORE = 'state';
const SOUND_LEDGER_KEY = 'sound-ledger';
const MAX_LEDGER_TASKS = 500;

/** Persisted string encodings for the boolean notification toggle. */
const ENABLED_ON = 'on';
const ENABLED_OFF = 'off';

/** Default cooldown and minimum configurable sound interval in seconds. */
export const DEFAULT_NOTIFICATION_INTERVAL_SECONDS = 30;
export const MIN_NOTIFICATION_INTERVAL_SECONDS = 1;

/** Milliseconds per second and safe JS integer upper bound for millisecond interval arithmetic. */
const MILLISECONDS_PER_SECOND = 1000;
const MAX_SAFE_INTERVAL_SECONDS = Math.floor(Number.MAX_SAFE_INTEGER / MILLISECONDS_PER_SECOND);

/** Tab title and favicon constants aligned with web/index.html and web/public/favicon.svg. */
const DEFAULT_DOCUMENT_TITLE = 'Subfleet Monitor';
const DEFAULT_FAVICON_HREF = '/favicon.svg';
const FAVICON_SELECTOR = 'link[rel="icon"]';
const FAVICON_MIME = 'image/svg+xml';
const FAVICON_DATA_PREFIX = 'data:image/svg+xml,';
const FAVICON_UPDATED_COLOR = '#4ade80';
const FAVICON_FAILED_COLOR = '#f85149';

/** Injects a circular status dot into the shared Subfleet favicon SVG and encodes it as a data URI. */
function buildBadgedFavicon(color: string): string {
  const dot = `<circle cx="47" cy="17" r="16" stroke="#0c1b33" stroke-width="4" fill="${color}"/>`;
  return FAVICON_DATA_PREFIX + encodeURIComponent(baseFaviconSvg.replace('</svg>', `${dot}</svg>`));
}

/** Pre-encoded badged favicon data URIs for Updated (green) and Failed (red) tab states. */
const UPDATED_FAVICON_URL = buildBadgedFavicon(FAVICON_UPDATED_COLOR);
const FAILED_FAVICON_URL = buildBadgedFavicon(FAVICON_FAILED_COLOR);

/** Short, quiet Web Audio chime parameters and autoplay guard thresholds. */
const SIGNAL_FREQUENCY_HZ = 660;
const SIGNAL_PEAK_GAIN = 0.065;
const SIGNAL_ATTACK_SECONDS = 0.012;
const SIGNAL_DECAY_SECONDS = 0.25;
const SIGNAL_STOP_SECONDS = 0.26;
const SIGNAL_MIN_GAIN = 0.0001;
const AUDIO_RESUME_WINDOW_MS = 150;

/** Browser-local notification toggle and shared sound cooldown settings. */
export interface NotificationPreferences {
  /** Whether tab title, favicon indicators, and notification chimes are active. */
  enabled: boolean;
  /** Minimum gap in seconds between notification chimes across all chats. */
  intervalSeconds: number;
  /** Persists the enabled state across reloads and peer tabs. */
  setEnabled: (enabled: boolean) => void;
  /** Persists a validated sound interval in seconds across reloads and peer tabs. */
  setIntervalSeconds: (seconds: number) => void;
}

/** Inputs synchronizing document title, favicon, and chimes with terminal alerts. */
export interface TabNotificationsOptions {
  /** Whether notifications are enabled in browser preferences. */
  enabled: boolean;
  /** Minimum gap in seconds between sounds across all chats and tabs. */
  intervalSeconds: number;
  /** Coherent daemon-wide terminal alerts, readiness, and fetch-sequence fences. */
  alertsSnapshot: AlertsSnapshot;
  /** Current live SSE stream connection state. */
  connectionState: StreamConnectionState;
  /** Incremented whenever the live stream observes a daemon restart. */
  daemonRestartCount?: number;
}

/** Visual favicon state derived from enabled notifications and unread terminal alerts. */
type FaviconMode = 'default' | 'Updated' | 'Failed';

/** Cross-tab ledger recording handled per-task alert cursors and the last played chime timestamp. */
interface SharedSoundLedger {
  /** Wall-clock ms when any same-origin tab last emitted a chime. */
  lastPlayedAt: number;
  /** Highest terminal alert cursor already handled (played or interval-suppressed) per task. */
  handled: Record<string, number>;
}

/** Audio nodes prepared ahead of claiming the shared ledger so device setup failures never spend cooldown. */
interface PreparedTone {
  /** Starts the quiet chime envelope using the AudioContext's current clock. */
  start: () => void;
  /** Releases prepared nodes without producing sound. */
  discard: () => void;
}

/** Cached IndexedDB store paired with the indexedDB factory that created it. */
let cachedLedgerStore: { factory: IDBFactory; store: UseStore } | undefined;

/** Returns the IndexedDB store for the active global indexedDB instance. */
function getSoundLedgerStore(): UseStore {
  if (!cachedLedgerStore || cachedLedgerStore.factory !== indexedDB) {
    cachedLedgerStore = {
      factory: indexedDB,
      store: createStore(SOUND_LEDGER_DB, SOUND_LEDGER_STORE),
    };
  }
  return cachedLedgerStore.store;
}

/** Parses persisted boolean toggle state with disabled as the safe default. */
function parseEnabled(raw: string): boolean {
  return raw === ENABLED_ON;
}

/** Serializes boolean toggle state into a stable storage token. */
function serializeEnabled(value: boolean): string {
  return value ? ENABLED_ON : ENABLED_OFF;
}

/** Reports whether a numeric interval is a positive whole second within safe millisecond bounds. */
function isValidNotificationInterval(seconds: number): boolean {
  return (
    Number.isSafeInteger(seconds) &&
    seconds >= MIN_NOTIFICATION_INTERVAL_SECONDS &&
    seconds <= MAX_SAFE_INTERVAL_SECONDS
  );
}

/** Parses a positive whole-second string within safe JS millisecond bounds, or returns undefined. */
export function parsePositiveWholeSeconds(raw: string): number | undefined {
  const trimmed = raw.trim();
  if (!/^\d+$/.test(trimmed)) return undefined;
  const parsed = Number(trimmed);
  return isValidNotificationInterval(parsed) ? parsed : undefined;
}

/** Parses a persisted positive whole-second sound interval, falling back to the default. */
export function parseNotificationInterval(raw: string): number {
  return parsePositiveWholeSeconds(raw) ?? DEFAULT_NOTIFICATION_INTERVAL_SECONDS;
}

/** Formats the browser tab title with the unread alerting chat count prefix. */
function formatNotificationTitle(alertCount: number): string {
  return alertCount > 0 ? `(${alertCount}) ${DEFAULT_DOCUMENT_TITLE}` : DEFAULT_DOCUMENT_TITLE;
}

/** Normalizes arbitrary persisted ledger data into a valid SharedSoundLedger object. */
function normalizeLedger(raw: unknown): SharedSoundLedger {
  if (!raw || typeof raw !== 'object') return { lastPlayedAt: 0, handled: {} };
  const record = raw as { lastPlayedAt?: unknown; handled?: unknown };
  const lastPlayedAt =
    typeof record.lastPlayedAt === 'number' &&
    Number.isFinite(record.lastPlayedAt) &&
    record.lastPlayedAt > 0
      ? record.lastPlayedAt
      : 0;
  const handled: Record<string, number> = {};
  if (record.handled && typeof record.handled === 'object') {
    for (const [taskId, cursor] of Object.entries(record.handled as Record<string, unknown>)) {
      if (typeof cursor === 'number' && Number.isFinite(cursor) && cursor > 0) {
        handled[taskId] = cursor;
      }
    }
  }
  return { lastPlayedAt, handled };
}

/** Applies one atomic outcome-deduplication and cooldown decision against a shared ledger snapshot. */
function applyLedgerClaim(
  ledger: SharedSoundLedger,
  candidates: ReadonlyArray<readonly [string, number]>,
  now: number,
  intervalMs: number,
): { next: SharedSoundLedger; shouldPlay: boolean } {
  let nextHandled: Record<string, number> | undefined;
  for (const [taskId, cursor] of candidates) {
    const existing = (nextHandled ?? ledger.handled)[taskId] ?? 0;
    if (cursor > existing) {
      nextHandled ??= { ...ledger.handled };
      nextHandled[taskId] = cursor;
    }
  }
  if (!nextHandled) {
    return { next: ledger, shouldPlay: false };
  }

  // Bound ledger growth over long daemon lifetimes by keeping the highest-cursor tasks.
  const entries = Object.entries(nextHandled);
  const boundedHandled =
    entries.length > MAX_LEDGER_TASKS
      ? Object.fromEntries(entries.sort((a, b) => b[1] - a[1]).slice(0, MAX_LEDGER_TASKS))
      : nextHandled;

  const withinCooldown =
    ledger.lastPlayedAt > 0 && ledger.lastPlayedAt <= now && now - ledger.lastPlayedAt < intervalMs;
  return {
    next: {
      lastPlayedAt: withinCooldown ? ledger.lastPlayedAt : now,
      handled: boundedHandled,
    },
    shouldPlay: !withinCooldown,
  };
}

/** Reads the fallback localStorage ledger merged with tab-local state. */
function readStorageLedger(local: SharedSoundLedger): SharedSoundLedger {
  try {
    const raw = localStorage.getItem(SOUND_LEDGER_STORAGE_KEY);
    if (!raw) return local;
    const stored = normalizeLedger(JSON.parse(raw));
    const mergedHandled: Record<string, number> = { ...local.handled };
    for (const [taskId, cursor] of Object.entries(stored.handled)) {
      if (cursor > (mergedHandled[taskId] ?? 0)) mergedHandled[taskId] = cursor;
    }
    return {
      lastPlayedAt: Math.max(local.lastPlayedAt, stored.lastPlayedAt),
      handled: mergedHandled,
    };
  } catch {
    return local;
  }
}

/** Persists the fallback localStorage ledger when IndexedDB is unavailable. */
function writeStorageLedger(ledger: SharedSoundLedger): void {
  try {
    localStorage.setItem(SOUND_LEDGER_STORAGE_KEY, JSON.stringify(ledger));
  } catch {
    // Keep the tab-local ledger authoritative when storage writes are blocked.
  }
}

/** Checks whether at least one candidate outcome is still actively alerting in the current snapshot. */
function hasActiveCandidate(
  candidates: ReadonlyArray<readonly [string, number]>,
  currentAlerts: ReadonlyMap<string, AlertOutcome>,
): boolean {
  for (const [taskId, cursor] of candidates) {
    const current = currentAlerts.get(taskId);
    if (current && current.cursor >= cursor) return true;
  }
  return false;
}

/** Finds or creates the document favicon link element. */
function ensureFaviconLink(): HTMLLinkElement {
  const existing = document.querySelector<HTMLLinkElement>(FAVICON_SELECTOR);
  if (existing) return existing;
  const link = document.createElement('link');
  link.rel = 'icon';
  link.type = FAVICON_MIME;
  link.href = DEFAULT_FAVICON_HREF;
  document.head.appendChild(link);
  return link;
}

/** Returns the live AudioContext stored in audioRef, creating one lazily when Web Audio is available. */
function ensureAudioContext(audioRef: RefObject<AudioContext | null>): AudioContext | null {
  const AudioCtor = window.AudioContext;
  if (typeof AudioCtor !== 'function') return null;
  try {
    let ctx = audioRef.current;
    if (!ctx || ctx.state === 'closed') {
      ctx = new AudioCtor();
      audioRef.current = ctx;
    }
    return ctx;
  } catch {
    // Keep visual tab indicators working when Web Audio initialization is unavailable.
    return null;
  }
}

/** Constructs and wires Web Audio nodes before committing a shared claim so setup faults do not spend cooldown. */
function prepareTone(ctx: AudioContext): PreparedTone {
  const tone = ctx.createOscillator();
  const gain = ctx.createGain();
  tone.frequency.value = SIGNAL_FREQUENCY_HZ;
  tone.connect(gain);
  gain.connect(ctx.destination);
  const cleanup = () => {
    tone.disconnect();
    gain.disconnect();
  };
  tone.onended = cleanup;
  return {
    start: () => {
      const start = ctx.currentTime;
      gain.gain.setValueAtTime(0, start);
      gain.gain.linearRampToValueAtTime(SIGNAL_PEAK_GAIN, start + SIGNAL_ATTACK_SECONDS);
      gain.gain.exponentialRampToValueAtTime(SIGNAL_MIN_GAIN, start + SIGNAL_DECAY_SECONDS);
      tone.start(start);
      tone.stop(start + SIGNAL_STOP_SECONDS);
    },
    discard: cleanup,
  };
}

/** Persists browser-local tab and sound notification preferences synced across tabs. */
export function useNotificationPreferences(): NotificationPreferences {
  const [enabled, updateEnabled] = useStoredValue(
    NOTIFICATIONS_ENABLED_KEY,
    false,
    parseEnabled,
    serializeEnabled,
    true,
  );
  const [intervalSeconds, updateInterval] = useStoredValue(
    NOTIFICATIONS_INTERVAL_KEY,
    DEFAULT_NOTIFICATION_INTERVAL_SECONDS,
    parseNotificationInterval,
    String,
    true,
  );

  const enabledSetter = useRef(updateEnabled);
  const intervalSetter = useRef(updateInterval);
  useLayoutEffect(() => {
    enabledSetter.current = updateEnabled;
    intervalSetter.current = updateInterval;
  }, [updateEnabled, updateInterval]);

  return useMemo(
    () => ({
      enabled,
      intervalSeconds,
      setEnabled: (next: boolean) => enabledSetter.current(next),
      setIntervalSeconds: (seconds: number) => {
        if (isValidNotificationInterval(seconds)) {
          intervalSetter.current(seconds);
        }
      },
    }),
    [enabled, intervalSeconds],
  );
}

/** Mirrors unread terminal alerts in document title and favicon and plays deduplicated chimes. */
export function useTabNotifications({
  enabled,
  intervalSeconds,
  alertsSnapshot,
  connectionState,
  daemonRestartCount = 0,
}: TabNotificationsOptions): void {
  const { alerts, ready, fresh, settledSeq, latestStartSeq } = alertsSnapshot;
  const originalFaviconRef = useRef<string | null>(null);
  const lastFaviconModeRef = useRef<FaviconMode>('default');
  const armedRef = useRef(false);
  const seenAlertsRef = useRef(new Map<string, number>());
  const reconnectFloorRef = useRef<number | null>(null);
  const lastRestartCountRef = useRef(daemonRestartCount);
  const fallbackLedgerRef = useRef<SharedSoundLedger>({ lastPlayedAt: 0, handled: {} });
  const audioRef = useRef<AudioContext | null>(null);
  const audioGenerationRef = useRef(0);
  const latestAlertsRef = useRef(alerts);
  const latestConnectionRef = useRef(connectionState);
  latestAlertsRef.current = alerts;
  latestConnectionRef.current = connectionState;

  // Determine tab count and red-over-green priority from daemon-wide unread terminal alerts.
  let hasFailure = false;
  if (enabled) {
    for (const alert of alerts.values()) {
      if (alert.badge === 'Failed') {
        hasFailure = true;
        break;
      }
    }
  }
  const activeCount = enabled ? alerts.size : 0;
  const faviconMode: FaviconMode =
    activeCount === 0 ? 'default' : hasFailure ? 'Failed' : 'Updated';

  // Mirror current alerting chats in document title and favicon immediately.
  useLayoutEffect(() => {
    document.title = formatNotificationTitle(activeCount);
    if (faviconMode === 'default' && lastFaviconModeRef.current === 'default') return;
    const link = ensureFaviconLink();
    if (originalFaviconRef.current === null) {
      originalFaviconRef.current = link.getAttribute('href') || DEFAULT_FAVICON_HREF;
    }
    const targetHref =
      faviconMode === 'Failed'
        ? FAILED_FAVICON_URL
        : faviconMode === 'Updated'
          ? UPDATED_FAVICON_URL
          : originalFaviconRef.current;
    if (link.getAttribute('href') !== targetHref) {
      link.setAttribute('href', targetHref);
    }
    lastFaviconModeRef.current = faviconMode;
  }, [activeCount, faviconMode]);

  // Restore original browser tab title and favicon when the Workbench shell unmounts.
  useLayoutEffect(
    () => () => {
      document.title = DEFAULT_DOCUMENT_TITLE;
      if (originalFaviconRef.current !== null) {
        const link = document.querySelector<HTMLLinkElement>(FAVICON_SELECTOR);
        if (link) link.setAttribute('href', originalFaviconRef.current);
      }
    },
    [],
  );

  // Unlock Web Audio on the first user gesture while enabled, and close any live context on disable or unmount.
  useEffect(() => {
    if (!enabled) return;
    function unlockAudio() {
      const ctx = ensureAudioContext(audioRef);
      if (ctx?.state === 'suspended') {
        void ctx.resume().catch(() => {});
      }
    }
    window.addEventListener('pointerdown', unlockAudio, { passive: true, once: true });
    window.addEventListener('keydown', unlockAudio, { passive: true, once: true });
    return () => {
      window.removeEventListener('pointerdown', unlockAudio);
      window.removeEventListener('keydown', unlockAudio);
      audioGenerationRef.current++;
      const existing = audioRef.current;
      audioRef.current = null;
      if (existing && existing.state !== 'closed') {
        void existing.close().catch(() => {});
      }
    };
  }, [enabled]);

  // Detect genuinely new alerting outcomes without replaying history on load, enable, or reconnect.
  useEffect(() => {
    /** Absorbs current alerting cursors into the tab-local baseline without playing a sound. */
    function absorbAlerts() {
      for (const [taskId, alert] of alerts) {
        const previous = seenAlertsRef.current.get(taskId) ?? 0;
        if (alert.cursor > previous) {
          seenAlertsRef.current.set(taskId, alert.cursor);
        }
      }
    }

    /** Serializes outcome deduplication and cooldown across tabs via IndexedDB (or localStorage fallback). */
    function claimAndStart(
      ctx: AudioContext,
      candidates: ReadonlyArray<readonly [string, number]>,
      intervalMs: number,
      generation: number,
    ): void {
      const isStillEligible = () =>
        audioGenerationRef.current === generation &&
        latestConnectionRef.current !== 'disconnected' &&
        hasActiveCandidate(candidates, latestAlertsRef.current);

      if (!isStillEligible()) return;

      // Prepare nodes before claiming so a broken audio setup never suppresses a healthy peer tab.
      let prepared: PreparedTone;
      try {
        prepared = prepareTone(ctx);
      } catch {
        return;
      }

      const startOrDiscard = (shouldPlay: boolean) => {
        if (!shouldPlay || !isStillEligible()) {
          prepared.discard();
          return;
        }
        try {
          prepared.start();
        } catch {
          prepared.discard();
        }
      };

      const runFallbackClaim = () => {
        const current = readStorageLedger(fallbackLedgerRef.current);
        const decision = applyLedgerClaim(current, candidates, Date.now(), intervalMs);
        fallbackLedgerRef.current = decision.next;
        writeStorageLedger(decision.next);
        startOrDiscard(decision.shouldPlay);
      };

      if (typeof indexedDB === 'undefined') {
        runFallbackClaim();
        return;
      }

      let shouldPlay = false;
      void update<SharedSoundLedger>(
        SOUND_LEDGER_KEY,
        (stored) => {
          const current = normalizeLedger(stored);
          const decision = applyLedgerClaim(current, candidates, Date.now(), intervalMs);
          shouldPlay = decision.shouldPlay;
          return decision.next;
        },
        getSoundLedgerStore(),
      ).then(
        () => startOrDiscard(shouldPlay),
        () => runFallbackClaim(),
      );
    }

    /** Attempts one quiet chime without queuing reminders or letting blocked tabs claim the shared ledger. */
    function triggerSignal(
      candidates: ReadonlyArray<readonly [string, number]>,
      intervalMs: number,
    ): void {
      const ctx = ensureAudioContext(audioRef);
      if (!ctx) return;
      const generation = audioGenerationRef.current;
      if (ctx.state === 'running') {
        claimAndStart(ctx, candidates, intervalMs, generation);
        return;
      }
      if (ctx.state === 'suspended') {
        const requestedAt = Date.now();
        void ctx.resume().then(
          () => {
            // Ignore late resumes triggered by unrelated clicks after an autoplay block.
            if (audioGenerationRef.current !== generation) return;
            if (ctx.state !== 'running') return;
            if (Date.now() - requestedAt > AUDIO_RESUME_WINDOW_MS) return;
            claimAndStart(ctx, candidates, intervalMs, generation);
          },
          () => {},
        );
      }
    }

    if (!enabled) {
      armedRef.current = false;
      reconnectFloorRef.current = null;
      seenAlertsRef.current.clear();
      lastRestartCountRef.current = daemonRestartCount;
      return;
    }

    if (daemonRestartCount !== lastRestartCountRef.current) {
      lastRestartCountRef.current = daemonRestartCount;
      reconnectFloorRef.current = latestStartSeq;
    }

    if (connectionState === 'disconnected') {
      reconnectFloorRef.current = latestStartSeq;
      absorbAlerts();
      return;
    }

    if (!ready) return;

    // Initial load or newly enabled notifications establish a silent baseline once a fresh snapshot is present.
    if (!armedRef.current) {
      absorbAlerts();
      if (!fresh) return;
      armedRef.current = true;
      if (
        connectionState === 'live' &&
        reconnectFloorRef.current !== null &&
        settledSeq > reconnectFloorRef.current
      ) {
        reconnectFloorRef.current = null;
      }
      return;
    }

    // After a disconnect or daemon restart, wait for a read started strictly after the interruption.
    if (reconnectFloorRef.current !== null) {
      absorbAlerts();
      if (connectionState !== 'live') {
        reconnectFloorRef.current = Math.max(reconnectFloorRef.current, latestStartSeq);
      } else if (fresh && settledSeq > reconnectFloorRef.current) {
        reconnectFloorRef.current = null;
      }
      return;
    }

    // Collect newly surfaced alert cursors and play at most one chime even when a burst settles together.
    const newCandidates: Array<readonly [string, number]> = [];
    for (const [taskId, alert] of alerts) {
      const seen = seenAlertsRef.current.get(taskId) ?? 0;
      if (alert.cursor > seen) {
        seenAlertsRef.current.set(taskId, alert.cursor);
        newCandidates.push([taskId, alert.cursor]);
      }
    }
    if (newCandidates.length > 0) {
      triggerSignal(newCandidates, intervalSeconds * MILLISECONDS_PER_SECOND);
    }
  }, [
    alerts,
    connectionState,
    daemonRestartCount,
    enabled,
    fresh,
    intervalSeconds,
    latestStartSeq,
    ready,
    settledSeq,
  ]);
}
