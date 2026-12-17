import {
  FolderOutlined,
  MoonOutlined,
  ReloadOutlined,
  SunOutlined,
  UnorderedListOutlined,
} from '@ant-design/icons';
import { useMutation } from '@tanstack/react-query';
import { Alert, Button, Space, Tag, Tooltip } from 'antd';
import { useRef, useState } from 'react';
import { ApiError } from '../api/client';
import type { ReloadResult, WebMode } from '../api/types';
import type { ThemeMode } from '../state/theme';
import type { StreamConnectionState } from '../state/useWebStream';

interface ReloadBannerState {
  type: 'success' | 'warning' | 'error';
  title: string;
  description?: string;
}

export interface TopBarProps {
  connectionState: StreamConnectionState;
  webMode?: WebMode;
  webAddr?: string;
  themeMode: ThemeMode;
  onToggleTheme: () => void;
  onReloadConfig: () => Promise<ReloadResult>;
  isNarrow: boolean;
  onOpenProjects: () => void;
  onOpenSessions?: () => void;
  onReconnect: () => void;
  selectedProjectName?: string;
}

export function TopBar({
  connectionState,
  webMode,
  webAddr,
  themeMode,
  onToggleTheme,
  onReloadConfig,
  isNarrow,
  onOpenProjects,
  onOpenSessions,
  onReconnect,
  selectedProjectName,
}: TopBarProps) {
  const [reloadBanner, setReloadBanner] = useState<ReloadBannerState | null>(null);
  const reloadInFlightRef = useRef(false);

  const reloadMutation = useMutation({
    mutationFn: onReloadConfig,
    onSuccess: (result) => {
      if (result.warning) {
        setReloadBanner({
          type: 'warning',
          title: 'Configuration reloaded with warning',
          description: result.warning,
        });
      } else {
        setReloadBanner({
          type: 'success',
          title: 'Configuration reloaded.',
        });
      }
    },
    onError: (err) => {
      const detail =
        err instanceof ApiError
          ? err.detail
          : err instanceof Error
            ? err.message
            : 'Unknown reload error';
      setReloadBanner({
        type: 'error',
        title: 'Configuration reload failed',
        description: detail,
      });
    },
    onSettled: () => {
      reloadInFlightRef.current = false;
    },
  });

  const handleReloadClick = () => {
    if (reloadInFlightRef.current || reloadMutation.isPending) {
      return;
    }
    reloadInFlightRef.current = true;
    reloadMutation.mutate();
  };

  const liveTagColor =
    connectionState === 'live'
      ? 'success'
      : connectionState === 'disconnected'
        ? 'error'
        : 'processing';
  const liveLabel =
    connectionState === 'live'
      ? 'Live'
      : connectionState === 'disconnected'
        ? 'Disconnected'
        : 'Connecting';

  const modeLabel =
    webMode && webAddr ? (webMode === 'lan' ? `LAN · ${webAddr}` : `Local · ${webAddr}`) : null;

  return (
    <div className="sf-topbar-wrap">
      <header className="sf-topbar">
        <div className="sf-topbar-left">
          <span className="sf-brand">
            <span className="sf-brand-dot" aria-hidden="true" />
            subfleet
          </span>

          <Tag color={liveTagColor} className="sf-status-pill">
            {liveLabel}
          </Tag>

          {modeLabel ? (
            <Tag color={webMode === 'lan' ? 'orange' : 'default'} className="sf-mode-tag">
              {modeLabel}
            </Tag>
          ) : null}

          {isNarrow ? (
            <Space size={6} wrap>
              <Button size="small" icon={<FolderOutlined />} onClick={onOpenProjects}>
                {selectedProjectName ? `Projects (${selectedProjectName})` : 'Projects'}
              </Button>
              {onOpenSessions ? (
                <Button size="small" icon={<UnorderedListOutlined />} onClick={onOpenSessions}>
                  Sessions
                </Button>
              ) : null}
            </Space>
          ) : null}
        </div>

        <Space size={8} wrap className="sf-topbar-right">
          <Tooltip title={themeMode === 'dark' ? 'Switch to light theme' : 'Switch to dark theme'}>
            <Button
              size="small"
              icon={themeMode === 'dark' ? <SunOutlined /> : <MoonOutlined />}
              onClick={onToggleTheme}
              aria-label="Toggle theme"
            />
          </Tooltip>

          <Button
            size="small"
            type="default"
            icon={<ReloadOutlined />}
            loading={reloadMutation.isPending}
            disabled={reloadMutation.isPending}
            onClick={handleReloadClick}
          >
            Reload config
          </Button>
        </Space>
      </header>

      {connectionState === 'disconnected' ? (
        <Alert
          type="warning"
          banner
          showIcon
          title="Connection lost — attempting to reconnect to the Subfleet daemon. Cached data remains visible."
          action={
            <Button size="small" onClick={onReconnect}>
              Reconnect
            </Button>
          }
        />
      ) : null}

      {reloadBanner ? (
        <Alert
          type={reloadBanner.type}
          banner
          showIcon
          closable
          onClose={() => setReloadBanner(null)}
          title={reloadBanner.title}
          description={reloadBanner.description}
        />
      ) : null}
    </div>
  );
}
