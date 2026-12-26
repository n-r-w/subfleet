import { Alert, Button, Flex, Spin } from 'antd';
import { Component, type ReactNode } from 'react';

// Recovery copy for an unavailable viewer chunk.
const VIEWER_LOAD_ERROR = 'The file viewer could not be loaded.';
const RELOAD_PAGE = 'Reload page';

// Avoid flashing a spinner for already-cached chunks.
const SPINNER_DELAY_MS = 150;

// ChunkErrorBoundaryProps keeps caller-owned navigation available in the recovery state.
interface ChunkErrorBoundaryProps {
  /** Navigation out of the unavailable viewer, if owned by this boundary. */
  navigation?: ReactNode;
  /** Recovery title for viewers that do not use the File Viewer copy. */
  errorTitle?: string;
  /** Optional recovery surface such as a dialog with its own close navigation. */
  wrapFallback?: (content: ReactNode) => ReactNode;
  /** The lazy viewer subtree, including its Suspense boundary. */
  children: ReactNode;
}

// ChunkErrorBoundaryState tracks whether React could render the viewer subtree.
interface ChunkErrorBoundaryState {
  /** Failure is sticky until the viewer is unmounted or the page is reloaded. */
  failed: boolean;
}

// ChunkErrorBoundary contains viewer failures without reloading the workbench automatically.
export class ChunkErrorBoundary extends Component<
  ChunkErrorBoundaryProps,
  ChunkErrorBoundaryState
> {
  /** Optimistically starts with the normal viewer subtree. */
  state = { failed: false };

  /** Switches to the recovery surface after a failed import or render. */
  static getDerivedStateFromError(): ChunkErrorBoundaryState {
    return { failed: true };
  }

  /** Renders the viewer or an inline recovery prompt with independent navigation. */
  render() {
    if (!this.state.failed) return this.props.children;
    const fallback = (
      <Flex vertical>
        {this.props.navigation}
        <div className="sf-empty-pad">
          <Alert
            type="error"
            title={this.props.errorTitle ?? VIEWER_LOAD_ERROR}
            action={<ChunkReloadButton />}
          />
        </div>
      </Flex>
    );
    return this.props.wrapFallback ? this.props.wrapFallback(fallback) : fallback;
  }
}

// Offers the same explicit reload for chunk failures detected outside React's error boundary.
export function ChunkReloadButton() {
  return <Button onClick={() => location.reload()}>{RELOAD_PAGE}</Button>;
}

// ChunkLoading shows the same navigation while the viewer code is still downloading.
export function ChunkLoading({ navigation }: Pick<ChunkErrorBoundaryProps, 'navigation'>) {
  return (
    <Flex vertical>
      {navigation}
      <div className="sf-empty-pad">
        <Spin delay={SPINNER_DELAY_MS} />
      </div>
    </Flex>
  );
}
