import { fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { EmbedView } from './EmbedView';

vi.mock('nomnoml', () => {
  throw new Error('Diagram chunk unavailable');
});
vi.mock('katex/dist/katex.min.css', () => {
  throw new Error('Math stylesheet chunk unavailable');
});

afterEach(() => vi.unstubAllGlobals());

// A renderer or stylesheet import failure keeps local source available and offers an explicit reload.
it('offers inline reload for diagram and math chunk failures', async () => {
  // Arrange failed module imports and observe page reloads without navigating.
  const reload = vi.fn();
  vi.stubGlobal('location', { reload });
  const diagram = '[Source]';
  const math = 'x^2 + y';

  // Act by rendering embeds that need the unavailable chunks.
  render(
    <>
      <section aria-label="Diagram">
        <EmbedView embed={{ language: 'nomnoml', source: diagram }} />
      </section>
      <section aria-label="Equation">
        <EmbedView embed={{ display: false, source: math }} />
      </section>
    </>,
  );
  const diagramView = within(screen.getByRole('region', { name: 'Diagram' }));
  const mathView = within(screen.getByRole('region', { name: 'Equation' }));

  // Assert recovery actions appear without removing the sources or reloading automatically.
  const diagramReload = await diagramView.findByRole('button', { name: /reload page/i });
  expect(await mathView.findByRole('button', { name: /reload page/i })).toBeVisible();
  expect(diagramView.getByText(diagram)).toBeVisible();
  expect(diagramView.getByRole('button', { name: /copy.*source/i })).toBeVisible();
  expect(mathView.getByText(math)).toBeVisible();
  expect(reload).not.toHaveBeenCalled();

  // Act by choosing the inline action; assert it reloads the document once.
  fireEvent.click(diagramReload);
  expect(reload).toHaveBeenCalledTimes(1);
});
