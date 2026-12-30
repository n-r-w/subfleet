import type { WebFilePreviewKind } from '../../api/types';

/** Presentation modes for files with both rendered and raw views. */
export type PreviewMode = 'preview' | 'raw';

/** Reports whether the given file and mode use the source table. */
export function showsSource(kind: WebFilePreviewKind, mode: PreviewMode) {
  return kind === 'text' || (mode === 'raw' && (kind === 'markdown' || kind === 'html'));
}
