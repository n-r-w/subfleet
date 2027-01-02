import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { theme as antdTheme, ConfigProvider } from 'antd';
import { createContext, lazy, Suspense, useContext, useMemo } from 'react';
import { createBrowserRouter, Navigate, Outlet, RouterProvider } from 'react-router';
import { FindShortcutProvider } from './components/find/FindShortcutContext';
import { MonitorShell } from './components/shell/MonitorShell';
import { ChunkErrorBoundary, ChunkLoading } from './components/ui/ChunkErrorBoundary';
import { FeedbackProvider } from './components/ui/FeedbackProvider';
import { StandaloneHeader } from './components/ui/StandaloneNavigation';
import { DirtyGuardProvider } from './state/DirtyGuardContext';
import { NavigationHistoryProvider } from './state/NavigationHistoryContext';
import { retryRead } from './state/readFeedback';
import { type ThemeMode, ThemeModeContext, useThemeMode } from './state/theme';

/** System sans-serif stack for Workbench chrome and prose. */
const SYSTEM_FONT_STACK =
  '-apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "Helvetica Neue", Arial, sans-serif';
/** Monospace stack for code, diffs, and terminal output. */
const MONO_FONT_STACK =
  'ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", "Courier New", monospace';

/** Context supplying theme mode and toggle callback into the stable router tree. */
interface ShellThemeContextValue {
  /** Active color theme mode. */
  mode: ThemeMode;
  /** Switches between dark and light themes without recreating the router. */
  toggleTheme: () => void;
}

/** Internal context bridging App theme controls into MonitorShellRoute. */
const ShellThemeContext = createContext<ShellThemeContextValue>({
  mode: 'dark',
  toggleTheme: () => {},
});

// Standalone viewer code is only requested when its route matches.
const FileViewerPage = lazy(() =>
  import('./components/fileviewer/FileViewerPage').then(({ FileViewerPage }) => ({
    default: FileViewerPage,
  })),
);

/** Standalone diff navigation loads the inspection surface only on demand. */
const DiffViewerPage = lazy(() =>
  import('./components/changes/DiffViewerPage').then(({ DiffViewerPage }) => ({
    default: DiffViewerPage,
  })),
);

/** Keep the standalone header available independently of either viewer chunk. */
function StandaloneRoute({ viewer }: { /** Lazy standalone surface. */ viewer: React.ReactNode }) {
  const navigation = <StandaloneHeader />;
  return (
    <ChunkErrorBoundary navigation={navigation}>
      <Suspense fallback={<ChunkLoading navigation={navigation} />}>{viewer}</Suspense>
    </ChunkErrorBoundary>
  );
}

/** Connects MonitorShell to App's live theme state without recreating routes on theme toggle. */
function MonitorShellRoute() {
  const { mode, toggleTheme } = useContext(ShellThemeContext);
  return <MonitorShell themeMode={mode} onToggleTheme={toggleTheme} />;
}

/** Root data-router layout hosting DirtyGuardProvider so useBlocker guards all SPA transitions. */
function RootLayout() {
  return (
    <NavigationHistoryProvider>
      <DirtyGuardProvider>
        <Outlet />
      </DirtyGuardProvider>
    </NavigationHistoryProvider>
  );
}

// Composes the workbench and standalone viewer under the same providers and data router.
export function App() {
  const { mode, toggleTheme } = useThemeMode();
  const queryClient = useMemo(
    () =>
      new QueryClient({
        defaultOptions: {
          queries: {
            refetchOnWindowFocus: false,
            retry: retryRead,
          },
        },
      }),
    [],
  );
  const router = useMemo(
    () =>
      createBrowserRouter([
        {
          element: <RootLayout />,
          children: [
            { path: '/', element: <MonitorShellRoute /> },
            { path: '/tasks/:taskId/sessions?/:sessionId?', element: <MonitorShellRoute /> },
            { path: '/projects/:projectKey', element: <MonitorShellRoute /> },
            { path: '/sessions/:sessionId', element: <MonitorShellRoute /> },
            { path: '/files/:token', element: <StandaloneRoute viewer={<FileViewerPage />} /> },
            {
              path: '/tasks/:taskId/diff',
              element: <StandaloneRoute viewer={<DiffViewerPage />} />,
            },
            {
              path: '/projects/:projectKey/diff',
              element: <StandaloneRoute viewer={<DiffViewerPage />} />,
            },
            { path: '*', element: <Navigate to="/" replace /> },
          ],
        },
      ]),
    [],
  );
  const shellTheme = useMemo(() => ({ mode, toggleTheme }), [mode, toggleTheme]);

  return (
    <QueryClientProvider client={queryClient}>
      <ConfigProvider
        theme={{
          algorithm: mode === 'dark' ? antdTheme.darkAlgorithm : antdTheme.defaultAlgorithm,
          token: {
            fontFamily: SYSTEM_FONT_STACK,
            fontFamilyCode: MONO_FONT_STACK,
            borderRadius: 6,
            fontSize: 13,
          },
        }}
      >
        <ThemeModeContext value={mode}>
          <ShellThemeContext.Provider value={shellTheme}>
            <FeedbackProvider>
              <FindShortcutProvider>
                {/* Commit each visit before a rapid browser POP can supersede its render. */}
                <RouterProvider router={router} useTransitions={false} />
              </FindShortcutProvider>
            </FeedbackProvider>
          </ShellThemeContext.Provider>
        </ThemeModeContext>
      </ConfigProvider>
    </QueryClientProvider>
  );
}
