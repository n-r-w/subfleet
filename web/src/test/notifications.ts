import { vi } from 'vitest';

/** Controllable Web Audio API stub recording emitted tones, resumes, and lifecycle closes. */
export interface StubAudioController {
  /** Number of chimes started via OscillatorNode.start. */
  plays: number;
  /** Number of AudioContext.resume attempts. */
  resumes: number;
  /** Number of AudioContext.close calls. */
  closes: number;
  /** Resolves the latest pending suspended resume when manualResume is enabled. */
  resolveResume: () => void;
}

/** Installs a fake window.AudioContext for deterministic notification audio tests. */
export function stubAudioContext({
  initialState = 'running',
  manualResume = false,
  throwOnCreateOscillator = false,
}: {
  /** Starting AudioContext.state reported by newly constructed contexts. */
  initialState?: AudioContextState;
  /** Holds resume() pending until resolveResume() is invoked. */
  manualResume?: boolean;
  /** Throws inside createOscillator() to simulate a host audio device setup failure. */
  throwOnCreateOscillator?: boolean;
} = {}): StubAudioController {
  const controller: StubAudioController = {
    plays: 0,
    resumes: 0,
    closes: 0,
    resolveResume: () => {},
  };

  class FakeAudioContext {
    state: AudioContextState = initialState;
    currentTime = 0;
    destination = {} as AudioDestinationNode;

    createOscillator() {
      if (throwOnCreateOscillator) throw new Error('Audio device unavailable');
      return {
        frequency: { value: 0 },
        onended: null as (() => void) | null,
        connect: vi.fn(),
        disconnect: vi.fn(),
        start: vi.fn(() => {
          controller.plays++;
        }),
        stop: vi.fn(),
      };
    }

    createGain() {
      return {
        gain: {
          setValueAtTime: vi.fn(),
          linearRampToValueAtTime: vi.fn(),
          exponentialRampToValueAtTime: vi.fn(),
        },
        connect: vi.fn(),
        disconnect: vi.fn(),
      };
    }

    resume() {
      controller.resumes++;
      if (manualResume) {
        return new Promise<void>((resolve) => {
          controller.resolveResume = () => {
            this.state = 'running';
            resolve();
          };
        });
      }
      this.state = 'running';
      return Promise.resolve();
    }

    close() {
      controller.closes++;
      this.state = 'closed';
      return Promise.resolve();
    }
  }

  vi.stubGlobal('AudioContext', FakeAudioContext);
  return controller;
}

/** Reads the current document favicon href attribute. */
export function faviconHref(): string {
  return document.querySelector<HTMLLinkElement>('link[rel="icon"]')?.getAttribute('href') ?? '';
}

/** Extracts the fill color of the status badge circle from the encoded SVG favicon, or null if absent. */
export function faviconBadgeColor(): string | null {
  const href = faviconHref();
  if (!href.startsWith('data:image/svg+xml,')) return null;
  const svg = decodeURIComponent(href.slice('data:image/svg+xml,'.length));
  const match = svg.match(/<circle\b[^>]*fill="([^"]+)"[^>]*\/>/);
  return match?.[1] ?? null;
}
