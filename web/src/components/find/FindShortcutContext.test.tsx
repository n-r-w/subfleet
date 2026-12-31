import { fireEvent, render, screen } from '@testing-library/react';
import { useRef, useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { FindShortcutProvider, useFindSurface } from './FindShortcutContext';

/** Minimal test surface registering with FindShortcutProvider and exposing ownership state. */
function SurfaceProbe({
  name,
  active,
  searchable,
  initialOpen = false,
  onOpenOrFocus,
  onClose,
  withEditor = false,
}: {
  /** Probe identifier used in test assertions. */
  name: string;
  /** Whether the surface is uncovered and in the foreground. */
  active: boolean;
  /** Whether the surface currently supports in-view find. */
  searchable: boolean;
  /** Controlled or initial open state of the probe's find bar. */
  initialOpen?: boolean;
  /** Optional spy called when shortcut opens or refocuses find. */
  onOpenOrFocus?: (invoker: HTMLElement | null) => void;
  /** Optional spy called when Escape closes find. */
  onClose?: () => void;
  /** Renders a nested contentEditable CM6-like element when true. */
  withEditor?: boolean;
}) {
  const [open, setOpen] = useState(initialOpen);
  const containerRef = useRef<HTMLDivElement>(null);
  const { isForegroundOwner } = useFindSurface({
    active,
    searchable,
    open,
    containerRef,
    onOpenOrFocus: (invoker) => {
      setOpen(true);
      onOpenOrFocus?.(invoker);
    },
    onClose: () => {
      setOpen(false);
      onClose?.();
    },
  });
  return (
    <div ref={containerRef} data-testid={`surface-${name}`}>
      <output data-testid={`owner-${name}`}>{String(isForegroundOwner)}</output>
      <output data-testid={`open-${name}`}>{String(open)}</output>
      {withEditor && (
        <div className="cm-editor">
          <div
            className="cm-content"
            contentEditable
            suppressContentEditableWarning
            data-testid={`editor-${name}`}
          >
            code line
          </div>
        </div>
      )}
    </div>
  );
}

describe('FindShortcutContext', () => {
  // Routes Cmd/Ctrl+F exclusively to the active foreground surface and refocuses on repeat presses.
  it('routes Cmd/Ctrl+F to the active surface, handles repeat refocus, and prevents fallthrough from non-searchable center stage', () => {
    // Arrange a covered conversation underneath a searchable FileViewer with an embedded editor.
    const chatOpen = vi.fn();
    const fileOpen = vi.fn();
    const { rerender } = render(
      <FindShortcutProvider>
        <SurfaceProbe name="chat" active={false} searchable onOpenOrFocus={chatOpen} />
        <SurfaceProbe name="file" active searchable onOpenOrFocus={fileOpen} withEditor />
      </FindShortcutProvider>,
    );

    // Assert foreground highlight ownership belongs only to the uncovered surface.
    expect(screen.getByTestId('owner-chat')).toHaveTextContent('false');
    expect(screen.getByTestId('owner-file')).toHaveTextContent('true');

    // Act by pressing Ctrl+F while focus is inside the CM6 editor, then pressing Ctrl+F a second time.
    const editor = screen.getByTestId('editor-file');
    editor.focus();
    const first = new KeyboardEvent('keydown', {
      key: 'f',
      ctrlKey: true,
      bubbles: true,
      cancelable: true,
    });
    fireEvent(editor, first);
    const second = new KeyboardEvent('keydown', {
      key: 'f',
      ctrlKey: true,
      bubbles: true,
      cancelable: true,
    });
    fireEvent(window, second);

    // Assert both presses targeted the file surface, prevented browser find, and never hit the covered chat.
    expect(first.defaultPrevented).toBe(true);
    expect(second.defaultPrevented).toBe(true);
    expect(fileOpen).toHaveBeenCalledTimes(2);
    expect(chatOpen).not.toHaveBeenCalled();

    // Act by switching the active center stage to non-searchable content (for example, image or HTML Preview).
    rerender(
      <FindShortcutProvider>
        <SurfaceProbe name="chat" active={false} searchable onOpenOrFocus={chatOpen} />
        <SurfaceProbe name="file" active searchable={false} onOpenOrFocus={fileOpen} />
      </FindShortcutProvider>,
    );
    const blocked = new KeyboardEvent('keydown', {
      key: 'f',
      metaKey: true,
      bubbles: true,
      cancelable: true,
    });
    fireEvent(window, blocked);

    // Assert Cmd+F did not activate the covered conversation underneath.
    expect(chatOpen).not.toHaveBeenCalled();
    expect(fileOpen).toHaveBeenCalledTimes(2);
  });

  // Yields Cmd/Ctrl+F whenever a visible modal dialog covers the workspace.
  it('yields Cmd/Ctrl+F while a visible aria-modal dialog is open', () => {
    // Arrange a searchable surface with a visible modal above it.
    const onOpen = vi.fn();
    render(
      <FindShortcutProvider>
        <SurfaceProbe name="chat" active searchable onOpenOrFocus={onOpen} />
        <div role="dialog" aria-modal="true">
          Modal content
        </div>
      </FindShortcutProvider>,
    );

    // Act by pressing Ctrl+F.
    const event = new KeyboardEvent('keydown', {
      key: 'f',
      ctrlKey: true,
      bubbles: true,
      cancelable: true,
    });
    fireEvent(window, event);

    // Assert the shortcut was not intercepted for the obscured surface.
    expect(event.defaultPrevented).toBe(false);
    expect(onOpen).not.toHaveBeenCalled();
  });

  // tryCloseForegroundFind yields to visible popups, IME composition, and inactive covered surfaces, closing active foreground find from CM6.
  it('closes active foreground find from CM6 while yielding to visible popups, IME composition, and inactive surfaces', () => {
    // Arrange a foreground surface with open find bar, CM6 editor, and a visible BlamePopover-style popup.
    const onClose = vi.fn();
    const { rerender } = render(
      <FindShortcutProvider>
        <SurfaceProbe name="file" active searchable initialOpen onClose={onClose} withEditor />
        <div role="dialog" aria-label="Blame details">
          Commit popup
        </div>
      </FindShortcutProvider>,
    );

    // Act 1: Escape while a visible overlay popup is mounted yields to the popup.
    const editor = screen.getByTestId('editor-file');
    fireEvent.keyDown(editor, { key: 'Escape' });
    expect(onClose).not.toHaveBeenCalled();

    // Act 2: Escape during IME composition is ignored even after the popup closes.
    rerender(
      <FindShortcutProvider>
        <SurfaceProbe name="file" active searchable initialOpen onClose={onClose} withEditor />
      </FindShortcutProvider>,
    );
    const composingEsc = new KeyboardEvent('keydown', {
      key: 'Escape',
      isComposing: true,
      bubbles: true,
      cancelable: true,
    });
    fireEvent(editor, composingEsc);
    expect(onClose).not.toHaveBeenCalled();
    expect(composingEsc.defaultPrevented).toBe(false);

    // Act 3: Escape while the surface is covered (active=false) does not close the covered find bar.
    rerender(
      <FindShortcutProvider>
        <SurfaceProbe
          name="file"
          active={false}
          searchable
          initialOpen
          onClose={onClose}
          withEditor
        />
      </FindShortcutProvider>,
    );
    fireEvent.keyDown(window, { key: 'Escape' });
    expect(onClose).not.toHaveBeenCalled();

    // Act 4: once uncovered (active=true), Escape from inside CM6 closes the active foreground find bar.
    rerender(
      <FindShortcutProvider>
        <SurfaceProbe name="file" active searchable initialOpen onClose={onClose} withEditor />
      </FindShortcutProvider>,
    );
    const closeEsc = new KeyboardEvent('keydown', {
      key: 'Escape',
      bubbles: true,
      cancelable: true,
    });
    fireEvent(editor, closeEsc);
    expect(closeEsc.defaultPrevented).toBe(true);
    expect(onClose).toHaveBeenCalledOnce();
    expect(screen.getByTestId('open-file')).toHaveTextContent('false');
  });
});
