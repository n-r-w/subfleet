import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { theme as antdTheme, ConfigProvider } from 'antd';
import { useMemo } from 'react';
import { BrowserRouter, Navigate, Route, Routes } from 'react-router';
import { FeedbackProvider } from './components/FeedbackProvider';
import { FileViewerPage } from './components/fileviewer/FileViewerPage';
import { MonitorShell } from './components/MonitorShell';
import { useThemeMode } from './state/theme';

const SYSTEM_FONT_STACK =
  '-apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "Helvetica Neue", Arial, sans-serif';
const MONO_FONT_STACK =
  'ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", "Courier New", monospace';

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
              <Route path="/files/:token" element={<FileViewerPage />} />
              <Route path="*" element={<Navigate to="/" replace />} />
            </Routes>
          </BrowserRouter>
        </FeedbackProvider>
      </ConfigProvider>
    </QueryClientProvider>
  );
}
