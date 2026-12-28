import { Spin } from 'antd';
import { lazy, Suspense } from 'react';
import type { WorkspaceTarget } from '../../api/types';
import {
  buildDiffRoute,
  type DiffSelection,
  diffViewKey as selectionKey,
} from '../../state/diffRoute';
import type { ThemeMode } from '../../state/theme';
import type { Review } from '../../state/useReview';
import { ChunkErrorBoundary } from '../ui/ChunkErrorBoundary';
import type { CheckoutProps } from './useCheckout';

/** Keeps the legacy host adapter independent from the renderer bundle. */
const LazyDiff = lazy(() => import('./DiffView').then(({ DiffView }) => ({ default: DiffView })));

/** Adapts the old drawer route until its host migrates to the center slot. */
function selectionFromReview(review: Review): DiffSelection | undefined {
  const { root, path, diffLayer, diffBase, diffCommit } = review;
  return root && path
    ? { root, path, layer: diffLayer ?? 'local', base: diffBase, commit: diffCommit }
    : undefined;
}

/** Preserves stable selection identity for transitional hosts. */
export function diffViewKey(target: WorkspaceTarget, review: Review) {
  const selection = selectionFromReview(review);
  return selection ? selectionKey(target, selection) : '';
}

/** Mounts the deferred diff in the existing Workbench preview slots. */
export function DiffView({
  review,
  uncommitted,
  registeredBase,
  ...props
}: CheckoutProps & {
  /** Restricts paging to uncommitted layers. */ uncommitted?: boolean;
  /** Restricts navigation to matching paths. */ search?: string;
  /** Workbench theme. */ theme: ThemeMode;
  /** Dismisses the existing preview slot. */ onClose?: () => void;
}) {
  const current = selectionFromReview(review);
  const selection = current && { ...current, uncommitted, baseDir: registeredBase };
  return (
    <ChunkErrorBoundary errorTitle="The diff preview could not be loaded.">
      <Suspense fallback={<Spin />}>
        <LazyDiff
          {...props}
          selection={selection}
          selectDiff={review.diff}
          onOpenStandalone={
            selection &&
            (() =>
              window.open(buildDiffRoute(props.target, selection), '_blank', 'noopener,noreferrer'))
          }
        />
      </Suspense>
    </ChunkErrorBoundary>
  );
}
