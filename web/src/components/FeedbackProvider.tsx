import { App as AntApp } from 'antd';
import type { PropsWithChildren } from 'react';

// Leaves a gap between the top bar and the first visible message pill.
const MESSAGE_TOP_OFFSET = 44;

// Keeps bottom-right notifications clear of viewport edges with workbench spacing.
const NOTIFICATION_BOTTOM_OFFSET = 16;

// Shares feedback APIs without adding a layout wrapper to the routed screens.
export function FeedbackProvider({ children }: PropsWithChildren) {
  return (
    <AntApp
      component={false}
      notification={{ placement: 'bottomRight', bottom: NOTIFICATION_BOTTOM_OFFSET }}
      message={{ top: MESSAGE_TOP_OFFSET }}
    >
      {children}
    </AntApp>
  );
}
