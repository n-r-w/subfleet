import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { useFrozenWhilePressed } from './useFrozenWhilePressed';

function Probe({ items, onSelect }: { items: string[]; onSelect?: (item: string) => void }) {
  const { value, onPointerDown } = useFrozenWhilePressed(items, true);
  return (
    <ul aria-label="Items" onPointerDown={onPointerDown}>
      {value.map((item) => (
        <li key={item}>
          <button type="button" onClick={() => onSelect?.(item)}>
            {item}
          </button>
        </li>
      ))}
    </ul>
  );
}

describe('useFrozenWhilePressed', () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  // Verifies live updates are deferred while the primary pointer is down and applied after click.
  it('keeps the rendered snapshot stable across pointerdown and click, then applies pending updates', () => {
    // Arrange a list with an initial order.
    const onSelect = vi.fn();
    const { rerender } = render(<Probe items={['A', 'B']} onSelect={onSelect} />);

    // Act by pressing the first item and delivering a live reorder before pointerup and click.
    const buttonA = screen.getByRole('button', { name: 'A' });
    fireEvent.pointerDown(buttonA, { button: 0 });
    rerender(<Probe items={['B', 'A']} onSelect={onSelect} />);

    // Assert order stays frozen while pressed and across pointerup until click completes.
    expect(screen.getAllByRole('listitem').map((el) => el.textContent)).toEqual(['A', 'B']);
    fireEvent.pointerUp(buttonA);
    expect(screen.getAllByRole('listitem').map((el) => el.textContent)).toEqual(['A', 'B']);

    // Act by completing the click on A.
    fireEvent.click(buttonA);

    // Assert A was activated and the deferred reorder is now visible.
    expect(onSelect).toHaveBeenCalledWith('A');
    expect(screen.getAllByRole('listitem').map((el) => el.textContent)).toEqual(['B', 'A']);
  });

  // Verifies updates flush via timer after pointerup even if the user drags away and no click fires.
  it('releases after pointerup when no click follows', () => {
    // Arrange fake timers and an active press with a pending reorder.
    vi.useFakeTimers();
    const { rerender } = render(<Probe items={['A', 'B']} />);
    const buttonA = screen.getByRole('button', { name: 'A' });
    fireEvent.pointerDown(buttonA, { button: 0 });
    rerender(<Probe items={['B', 'A']} />);

    // Act by releasing the pointer without dispatching click and flushing the deferred timer.
    fireEvent.pointerUp(window);
    expect(screen.getAllByRole('listitem').map((el) => el.textContent)).toEqual(['A', 'B']);
    act(() => vi.runAllTimers());

    // Assert the pending reorder is applied.
    expect(screen.getAllByRole('listitem').map((el) => el.textContent)).toEqual(['B', 'A']);
  });

  // A secondary press keeps the target stable until the context menu has opened.
  it('holds a secondary press through contextmenu and resumes after release', () => {
    // Arrange a pending reorder.
    vi.useFakeTimers();
    const { rerender } = render(<Probe items={['A', 'B']} />);
    const target = screen.getByRole('button', { name: 'A' });
    // Act before the browser dispatches contextmenu.
    fireEvent.pointerDown(target, { button: 2 });
    rerender(<Probe items={['B', 'A']} />);
    fireEvent.pointerUp(target, { button: 2 });
    // Assert the original row is still first.
    expect(screen.getAllByRole('listitem')[0]).toHaveTextContent('A');
    // Act without a primary click.
    fireEvent.contextMenu(target, { button: 2 });
    act(() => vi.runAllTimers());
    // Assert the latest order is visible.
    expect(screen.getAllByRole('listitem')[0]).toHaveTextContent('B');
  });

  // Middle clicks have no row action.
  it('ignores middle clicks', () => {
    // Arrange an initial list.
    const { rerender } = render(<Probe items={['A', 'B']} />);

    // Act with a middle-button pointerdown followed by a live reorder.
    fireEvent.pointerDown(screen.getByRole('button', { name: 'A' }), { button: 1 });
    rerender(<Probe items={['B', 'A']} />);

    // Assert the update applied immediately.
    expect(screen.getAllByRole('listitem').map((el) => el.textContent)).toEqual(['B', 'A']);
  });

  // Verifies pointercancel and window blur release the frozen snapshot immediately.
  it('releases on pointercancel and window blur', () => {
    // Arrange an active press with a pending reorder.
    const { rerender } = render(<Probe items={['A', 'B']} />);
    fireEvent.pointerDown(screen.getByRole('button', { name: 'A' }), { button: 0 });
    rerender(<Probe items={['B', 'A']} />);
    expect(screen.getAllByRole('listitem').map((el) => el.textContent)).toEqual(['A', 'B']);

    // Act with pointercancel.
    fireEvent.pointerCancel(window);

    // Assert updates resume immediately.
    expect(screen.getAllByRole('listitem').map((el) => el.textContent)).toEqual(['B', 'A']);

    // Act with a second press followed by window blur.
    fireEvent.pointerDown(screen.getByRole('button', { name: 'B' }), { button: 0 });
    rerender(<Probe items={['C', 'B', 'A']} />);
    expect(screen.getAllByRole('listitem').map((el) => el.textContent)).toEqual(['B', 'A']);
    fireEvent.blur(window);

    // Assert blur releases the snapshot.
    expect(screen.getAllByRole('listitem').map((el) => el.textContent)).toEqual(['C', 'B', 'A']);
  });
});
