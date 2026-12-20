import { App as AntApp } from 'antd';
import type { PropsWithChildren } from 'react';

// Leaves a gap between the top bar and the first visible toast.
const TOAST_TOP_OFFSET = 44;

// Shares feedback APIs without adding a layout wrapper to the routed screens.
export function FeedbackProvider({ children }: PropsWithChildren) {
  return (
    <AntApp
      component={false}
      notification={{ placement: 'top', top: TOAST_TOP_OFFSET }}
      message={{ top: TOAST_TOP_OFFSET }}
    >
      {children}
    </AntApp>
  );
}
