import { createContext, type PropsWithChildren, type ReactNode, useState } from 'react';
import { createMemoryRouter, type MemoryRouterProps, RouterProvider } from 'react-router';
import { NavigationHistoryProvider } from '../state/NavigationHistoryContext';

/** Let rerenders update the tested subtree without resetting its router. */
const Content = createContext<ReactNode>(null);

/** Isolated data router with a tab-local visit trail independent of window.history. */
export function NavigationRouter({
  children,
  initialEntries,
}: PropsWithChildren<Pick<MemoryRouterProps, 'initialEntries'>>) {
  const [router] = useState(() =>
    createMemoryRouter(
      [
        {
          path: '*',
          element: (
            <NavigationHistoryProvider storage={null} getBrowserBounds={() => ({})}>
              <Content.Consumer>{(content) => content}</Content.Consumer>
            </NavigationHistoryProvider>
          ),
        },
      ],
      { initialEntries },
    ),
  );
  return (
    <Content.Provider value={children}>
      <RouterProvider router={router} />
    </Content.Provider>
  );
}
