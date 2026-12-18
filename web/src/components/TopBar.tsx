import { MoonOutlined, ReloadOutlined, SunOutlined } from '@ant-design/icons';
import { useMutation } from '@tanstack/react-query';
import { Alert, Button, Space, Tag, Tooltip } from 'antd';
import { useRef, useState } from 'react';
import { ApiError } from '../api/client';
import type { ReloadResult } from '../api/types';
import type { ThemeMode } from '../state/theme';
import type { StreamConnectionState } from '../state/useWebStream';

interface ReloadBannerState {
  type: 'success' | 'warning' | 'error';
  title: string;
  description?: string;
}

export interface TopBarProps {
  connectionState: StreamConnectionState;
  navigation: React.ReactNode;
  themeMode: ThemeMode;
  onToggleTheme: () => void;
  onReloadConfig: () => Promise<ReloadResult>;
  onReconnect: () => void;
}

export function TopBar({
  connectionState,
  navigation,
  themeMode,
  onToggleTheme,
  onReloadConfig,
  onReconnect,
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

  return (
    <div className="sf-topbar-wrap">
      <header className="sf-topbar">
        <div className="sf-topbar-left">
          <span className="sf-brand">
            <img src="/favicon.svg" alt="Subfleet" width="21" height="21" />
            <span aria-hidden="true">Subfleet</span>
          </span>
          <div className="sf-connection">
            {connectionState === 'disconnected' ? (
              <Button
                size="small"
                danger
                onClick={onReconnect}
                title="Connection lost. Showing cached data."
              >
                Reconnect
              </Button>
            ) : (
              <Tag
                color={connectionState === 'live' ? 'success' : 'processing'}
                className="sf-status-pill"
              >
                {connectionState === 'live' ? 'Live' : 'Connecting'}
              </Tag>
            )}
          </div>
          {navigation}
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
            disabled={reloadMutation.isPending || connectionState !== 'live'}
            onClick={handleReloadClick}
          >
            Reload config
          </Button>
        </Space>
      </header>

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
