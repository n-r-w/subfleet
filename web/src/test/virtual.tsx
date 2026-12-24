import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { type RenderOptions, render as renderDOM } from '@testing-library/react';
import type { PropsWithChildren, ReactNode } from 'react';
import { VirtuosoMockContext } from 'react-virtuoso';

// Give the real virtualizer a measured viewport when jsdom cannot lay out its rows.
export function MeasuredStream({ children }: PropsWithChildren) {
  return (
    <VirtuosoMockContext.Provider value={{ viewportHeight: 600, itemHeight: 50 }}>
      {children}
    </VirtuosoMockContext.Provider>
  );
}

// Standalone stream tests use real virtualized rendering in the synthetic viewport.
export function renderStream(element: ReactNode, options?: RenderOptions) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const Wrapper = options?.wrapper ?? MeasuredStream;
  return renderDOM(element, {
    ...options,
    wrapper: ({ children }) => (
      <QueryClientProvider client={client}>
        <Wrapper>{children}</Wrapper>
      </QueryClientProvider>
    ),
  });
}
