import { FitAddon } from '@xterm/addon-fit';
import { WebLinksAddon } from '@xterm/addon-web-links';
import { Terminal } from '@xterm/xterm';
import { Button } from 'antd';
import { useEffect, useEffectEvent, useRef, useState } from 'react';
import { webTerminalSocketUrl } from '../../api/client';
import type { WebTerminalSession } from '../../api/types';
import type { ThemeMode } from '../../state/theme';
import { terminalTheme } from './theme';

/** Grid dimensions used by the PTY and its browser renderer. */
export interface TerminalGrid {
  /** Character columns. */
  cols: number;
  /** Character rows. */
  rows: number;
}

/** Initial size when no rendered terminal has been measured yet. */
export const defaultGrid: TerminalGrid = { cols: 80, rows: 24 };

/** Delay that coalesces rapid splitter and viewport updates. */
const FIT_DELAY_MS = 75;

/** Recovery and lifecycle controls below the scrollback. */
const viewportLabels = {
  disconnected: 'Terminal disconnected.',
  reconnect: 'Reconnect',
  newTab: 'New tab',
  close: 'Close',
  exit: 'Process exited',
};

/** Control tags shared by the terminal WebSocket reader and writer. */
const frameType = {
  /** Delimits replay even when no historical bytes were sent. */
  replayEnd: 'replay_end',
  /** Reports the shell's final status. */
  exit: 'exit',
  /** Reports an attachment failure. */
  error: 'error',
  /** Advertises the browser's current grid. */
  resize: 'resize',
} as const;

/** Daemon controls that delimit replay and carry exit status or attachment diagnostics. */
type TerminalControl =
  | { type: typeof frameType.replayEnd }
  | { type: typeof frameType.exit /** Shell's final exit code. */; exit_code: number }
  | { type: typeof frameType.error /** Original daemon diagnostic. */; error: string };

/** Identifies the selected Inspector opener without matching other Workbench buttons. */
const INSPECTOR_TERMINAL_TAB = 'Terminal';

/** DECTCEM escape sequence that hides the terminal cursor. */
const HIDE_CURSOR = '\x1b[?25l';

/** Makes a read-only buffer look inactive, including while it has focus for selection. */
function hideTerminalCursor(term: Terminal) {
  term.options.cursorInactiveStyle = 'none';
  term.write(HIDE_CURSOR);
}

/** The active session and actions owned by its pane. */
interface TerminalViewportProps {
  /** Daemon session being viewed; the caller keys this component by its ID. */
  session: WebTerminalSession;
  /** Workbench theme, independent of the attachment lifecycle. */
  themeMode: ThemeMode;
  /** Whether the current scope accepts new terminals. */
  canLaunch: boolean;
  /** Whether a tab mutation is already running. */
  busy: boolean;
  /** Shares the measured grid with subsequent shell launches. */
  onGrid: (grid: TerminalGrid) => void;
  /** Updates the session tab with its final exit code. */
  onExit: (code: number) => void;
  /** Starts and selects a new tab in this scope. */
  onNew: () => void;
  /** Closes this tab on the daemon. */
  onClose: () => void;
}

/** Filters only clipboard chords; returning false leaves native clipboard events available. */
function installClipboardKeys(term: Terminal, isDisposed: () => boolean) {
  term.attachCustomKeyEventHandler((event) => {
    const key = event.key.toLowerCase();
    const clipboardChord =
      (event.ctrlKey && event.shiftKey && !event.metaKey) || (event.metaKey && !event.ctrlKey);
    if (!clipboardChord || event.altKey || (key !== 'c' && key !== 'v')) return true;
    if (event.type !== 'keydown') return false;

    const clipboard = navigator.clipboard;
    if (key === 'c' && term.hasSelection()) {
      event.preventDefault();
      if (!event.repeat) {
        if (clipboard?.writeText) {
          void clipboard.writeText(term.getSelection()).catch(() => {
            if (!isDisposed()) document.execCommand?.('copy');
          });
        } else {
          // xterm handles the resulting native copy event with its own selection.
          document.execCommand?.('copy');
        }
      }
    } else if (key === 'v' && clipboard?.readText) {
      event.preventDefault();
      if (!event.repeat) {
        void clipboard.readText().then(
          (text) => {
            if (!isDisposed()) term.paste(text);
          },
          () => {
            // Do not generate any terminal input if clipboard access is denied.
          },
        );
      }
    }
    return false;
  });
}

/** Attaches one xterm renderer to one daemon-owned shell without owning its process. */
export function TerminalViewport({
  session,
  themeMode,
  canLaunch,
  busy,
  onGrid,
  onExit,
  onNew,
  onClose,
}: TerminalViewportProps) {
  const { id } = session;
  const host = useRef<HTMLDivElement>(null);
  const terminal = useRef<Terminal>(null);
  const reconnect = useRef<() => void>(null);
  const [notice, setNotice] = useState<string>();
  const [observedExit, setObservedExit] = useState<number>();
  const exitCode = observedExit ?? session.exit_code;
  const exited = session.status === 'exited' || exitCode !== undefined;
  const reportGrid = useEffectEvent(onGrid);
  const reportExit = useEffectEvent(onExit);
  const hasExited = useEffectEvent(() => exited);
  const readTheme = useEffectEvent((style: CSSStyleDeclaration) => terminalTheme(themeMode, style));

  useEffect(() => {
    const element = host.current;
    if (!element) return;
    const style = getComputedStyle(element);
    const term = new Terminal({
      ...defaultGrid,
      theme: readTheme(style),
      fontFamily: style.getPropertyValue('--sf-font-mono').trim() || 'monospace',
      fontSize: 12,
      cursorBlink: true,
    });
    terminal.current = term;
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.loadAddon(new WebLinksAddon());
    term.open(element);

    let disposed = false;
    let receivedExit = false;
    let replaying = true;
    let link: WebSocket | undefined;
    let detach: (() => void) | undefined;
    let advertisedGrid: TerminalGrid;
    const encoder = new TextEncoder();
    installClipboardKeys(term, () => disposed);

    let grid = defaultGrid;
    const measure = () => {
      // A hidden viewport keeps its last grid, including when a socket reconnects.
      if (element.clientWidth === 0 || element.clientHeight === 0) return grid;
      fit.fit();
      grid = { cols: term.cols, rows: term.rows };
      reportGrid(grid);
      return grid;
    };
    const send = (payload: Uint8Array<ArrayBuffer>) => {
      if (!replaying && link?.readyState === WebSocket.OPEN && !receivedExit && !hasExited()) {
        link.send(payload);
      }
    };
    const resize = (grid: TerminalGrid) => {
      if (link?.readyState !== WebSocket.OPEN || receivedExit || hasExited()) return;
      if (advertisedGrid.cols === grid.cols && advertisedGrid.rows === grid.rows) return;
      link.send(JSON.stringify({ type: frameType.resize, ...grid }));
      advertisedGrid = grid;
    };

    function connect() {
      receivedExit = false;
      replaying = true;
      let hasReplay = false;
      setNotice(undefined);
      advertisedGrid = measure();
      const socket = new WebSocket(
        webTerminalSocketUrl(id, advertisedGrid.cols, advertisedGrid.rows),
      );
      link = socket;
      socket.binaryType = 'arraybuffer';
      const opened = () => resize(grid);
      const markInputReady = () => {
        if (
          link !== socket ||
          socket.readyState !== WebSocket.OPEN ||
          receivedExit ||
          hasExited() ||
          !replaying
        )
          return;
        replaying = false;
        // Leave focus alone if the user moved to a different control while attaching.
        const active = document.activeElement;
        if (
          !active ||
          active === document.body ||
          active.closest('.sf-terminal-pane') ||
          (active.matches('button.sf-workbench-tab[aria-pressed="true"]') &&
            active.textContent === INSPECTOR_TERMINAL_TAB)
        ) {
          term.focus();
        }
      };
      const message = (event: MessageEvent) => {
        if (event.data instanceof ArrayBuffer) {
          if (replaying) hasReplay = true;
          term.write(new Uint8Array(event.data));
          return;
        }
        if (typeof event.data !== 'string') return;
        let frame: TerminalControl | null;
        try {
          frame = JSON.parse(event.data);
        } catch {
          return;
        }
        if (frame?.type === frameType.replayEnd) {
          if (hasReplay) {
            // xterm may still be parsing history and generating enquiry replies.
            term.write('', markInputReady);
          } else {
            markInputReady();
          }
        } else if (frame?.type === frameType.exit && typeof frame.exit_code === 'number') {
          receivedExit = true;
          hideTerminalCursor(term);
          setObservedExit(frame.exit_code);
          setNotice(undefined);
          reportExit(frame.exit_code);
          socket.close();
        } else if (frame?.type === frameType.error && typeof frame.error === 'string') {
          setNotice(frame.error);
        }
      };
      const disconnected = () => {
        if (!receivedExit) setNotice((current) => current ?? viewportLabels.disconnected);
      };
      socket.addEventListener('open', opened);
      socket.addEventListener('message', message);
      socket.addEventListener('error', disconnected);
      socket.addEventListener('close', disconnected);
      detach = () => {
        socket.removeEventListener('open', opened);
        socket.removeEventListener('message', message);
        socket.removeEventListener('error', disconnected);
        socket.removeEventListener('close', disconnected);
        socket.close();
        link = undefined;
      };
    }

    // Drain queued writes before resetting; the new attachment replays from the start of its ring.
    function retry() {
      detach?.();
      reconnect.current = null;
      term.write('', () => {
        if (disposed) return;
        term.reset();
        connect();
        reconnect.current = retry;
      });
    }
    reconnect.current = retry;
    const data = term.onData((value) => send(encoder.encode(value)));
    const binary = term.onBinary((value) =>
      send(Uint8Array.from(value, (byte) => byte.charCodeAt(0))),
    );
    let timer: ReturnType<typeof setTimeout>;
    const observer = new ResizeObserver(() => {
      clearTimeout(timer);
      timer = setTimeout(() => resize(measure()), FIT_DELAY_MS);
    });
    observer.observe(element);
    // Give the layout a paint opportunity and skip connection on a discarded mount.
    const initial = requestAnimationFrame(connect);
    return () => {
      disposed = true;
      terminal.current = null;
      reconnect.current = null;
      cancelAnimationFrame(initial);
      clearTimeout(timer);
      observer.disconnect();
      detach?.();
      data.dispose();
      binary.dispose();
      term.dispose();
    };
  }, [id]);

  // REST can already mark the tab as read-only before its first socket frame arrives.
  useEffect(() => {
    if (terminal.current && exited && observedExit === undefined) {
      hideTerminalCursor(terminal.current);
    }
  }, [exited, observedExit]);

  // Resolve CSS after the Workbench has applied its theme to the document root.
  useEffect(() => {
    const frame = requestAnimationFrame(() => {
      if (host.current && terminal.current) {
        terminal.current.options.theme = terminalTheme(themeMode, getComputedStyle(host.current));
      }
    });
    return () => cancelAnimationFrame(frame);
  }, [themeMode]);

  return (
    <>
      <div className="sf-terminal-viewport" ref={host} />
      {notice && (
        <div className="sf-terminal-status" role="alert">
          <span>{notice}</span>
          <Button size="small" onClick={() => reconnect.current?.()}>
            {viewportLabels.reconnect}
          </Button>
        </div>
      )}
      {exited && (
        <div className="sf-terminal-status">
          <span role="status">
            {exitCode === undefined
              ? viewportLabels.exit
              : `${viewportLabels.exit} with code ${exitCode}`}
          </span>
          <div className="sf-terminal-status-actions">
            <Button size="small" disabled={!canLaunch || busy} onClick={onNew}>
              {viewportLabels.newTab}
            </Button>
            <Button size="small" disabled={busy} onClick={onClose}>
              {viewportLabels.close}
            </Button>
          </div>
        </div>
      )}
    </>
  );
}
