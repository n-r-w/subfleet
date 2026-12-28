import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { theme as antdTheme, ConfigProvider } from 'antd';
import { lazy, Suspense, useMemo } from 'react';
import { BrowserRouter, Navigate, Route, Routes } from 'react-router';
import { MonitorShell } from './components/shell/MonitorShell';
import { ChunkErrorBoundary, ChunkLoading } from './components/ui/ChunkErrorBoundary';
import { FeedbackProvider } from './components/ui/FeedbackProvider';
import { ThemeModeContext, useThemeMode } from './state/theme';

const SYSTEM_FONT_STACK =
  '-apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "Helvetica Neue", Arial, sans-serif';
const MONO_FONT_STACK =
  'ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", "Courier New", monospace';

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

/** Keeps both standalone diff destinations on the same recovery boundary. */
function LazyDiffViewerRoute() {
  return (
    <ChunkErrorBoundary>
      <Suspense fallback={<ChunkLoading />}>
        <DiffViewerPage />
      </Suspense>
    </ChunkErrorBoundary>
  );
}

// Isolates standalone viewer chunk loading and failures from the rest of the router.
function LazyFileViewerRoute() {
  return (
    <ChunkErrorBoundary>
      <Suspense fallback={<ChunkLoading />}>
        <FileViewerPage />
      </Suspense>
    </ChunkErrorBoundary>
  );
}

// Composes the workbench and standalone viewer under the same providers.
export function App() {
  const { mode, toggleTheme } = useThemeMode();
  const queryClient = useMemo(
    () =>
      new QueryClient({
        defaultOptions: {
          queries: {
            refetchOnWindowFocus: false,
            retry: 1,
          },
        },
      }),
    [],
  );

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
          <FeedbackProvider>
            <BrowserRouter>
              <Routes>
                <Route
                  path="/"
                  element={<MonitorShell themeMode={mode} onToggleTheme={toggleTheme} />}
                />
                <Route
                  path="/tasks/:taskId/sessions?/:sessionId?"
                  element={<MonitorShell themeMode={mode} onToggleTheme={toggleTheme} />}
                />
                <Route
                  path="/projects/:projectKey"
                  element={<MonitorShell themeMode={mode} onToggleTheme={toggleTheme} />}
                />
                <Route
                  path="/sessions/:sessionId"
                  element={<MonitorShell themeMode={mode} onToggleTheme={toggleTheme} />}
                />
                <Route path="/files/:token" element={<LazyFileViewerRoute />} />
                <Route path="/tasks/:taskId/diff" element={<LazyDiffViewerRoute />} />
                <Route path="/projects/:projectKey/diff" element={<LazyDiffViewerRoute />} />
                <Route path="*" element={<Navigate to="/" replace />} />
              </Routes>
            </BrowserRouter>
          </FeedbackProvider>
        </ThemeModeContext>
      </ConfigProvider>
    </QueryClientProvider>
  );
}
