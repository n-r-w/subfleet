import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { theme as antdTheme, ConfigProvider } from 'antd';
import { lazy, Suspense, useMemo } from 'react';
import { BrowserRouter, Navigate, Route, Routes } from 'react-router';
import { FileViewerReturn } from './components/fileviewer/FileViewerReturn';
import { MonitorShell } from './components/shell/MonitorShell';
import { ChunkErrorBoundary, ChunkLoading } from './components/ui/ChunkErrorBoundary';
import { FeedbackProvider } from './components/ui/FeedbackProvider';
import { useThemeMode } from './state/theme';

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

// Keeps an exit to the workbench available even before the viewer chunk arrives.
function LazyFileViewerRoute() {
  const navigation = (
    <div className="sf-viewer-recovery">
      <header className="sf-viewer-header">
        <div className="sf-viewer-row">
          <div className="sf-viewer-actions">
            <FileViewerReturn />
          </div>
        </div>
      </header>
    </div>
  );
  return (
    <ChunkErrorBoundary navigation={navigation}>
      <Suspense fallback={<ChunkLoading navigation={navigation} />}>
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
                path="/sessions/:sessionId"
                element={<MonitorShell themeMode={mode} onToggleTheme={toggleTheme} />}
              />
              <Route path="/files/:token" element={<LazyFileViewerRoute />} />
              <Route path="*" element={<Navigate to="/" replace />} />
            </Routes>
          </BrowserRouter>
        </FeedbackProvider>
      </ConfigProvider>
    </QueryClientProvider>
  );
}
