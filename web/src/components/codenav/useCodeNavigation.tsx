import type { EditorView } from '@codemirror/view';
import { useCallback, useLayoutEffect, useRef, useState } from 'react';
import { navigateCode } from '../../api/client';
import { ApiError } from '../../api/transport';
import type { CodeNavigationResponse } from '../../api/types';
import { workspaceCheckoutParams } from '../../api/workspace';
import { toCodePosition } from './host';
import { NavigationPopover } from './NavigationPopover';
import { navigationExtension, type SymbolHit, supportedPath } from './navigationExtension';
import type { CodeLocation, CodeNavigation, CodePosition } from './types';

/** A lookup stays attached to its originating editor until cancelled or chosen. */
interface Lookup {
  /** Editor to restore on Escape. */
  view: EditorView;
  /** Source range and popup anchor. */
  hit: SymbolHit;
  /** Operation determines whether a unique result can open immediately. */
  operation: Parameters<typeof navigateCode>[0];
  /** Response or recoverable failure; absent while pending. */
  result?: CodeNavigationResponse | keyof typeof errors;
}

/** Project and task sessions share the Inspector's checkout selector. */
function identity(source: CodeNavigation['source']) {
  if ('token' in source) return source;
  const { root, path, target } = source;
  const owner =
    target.kind === 'task' ? { task_id: target.taskId } : { project_key: target.projectKey };
  return { root, path, ...owner, ...workspaceCheckoutParams(target) };
}

/** Only transient lookup failures can be retried against the same revision. */
const retryable = 'failure';

/** Human-readable recovery guidance for explicit lookups. */
const errors = {
  checkout: 'Checkout changed. Reselect the checkout before searching.',
  changed: 'File changed on disk. Reload the file before searching.',
  failure: 'Could not look up this symbol.',
};

/** Keep one cancellable lookup per surface across editor and host rerenders. */
export function useCodeNavigation(
  navigation?: CodeNavigation,
  reveal?: CodePosition,
  visitId?: string,
) {
  const active = navigation && supportedPath.test(navigation.path) ? navigation : undefined;
  const current = useRef(active);
  current.current = active;
  const [lookup, setLookup] = useState<Lookup>();
  const pending = useRef<AbortController | null>(null);
  const dismiss = useCallback(() => {
    pending.current?.abort();
    pending.current = null;
    setLookup(undefined);
  }, []);
  // Host callbacks and selector objects can change identity without a revision change.
  const source = active && JSON.stringify(identity(active.source));
  const revision =
    active &&
    ('content' in active.revision ? active.revision.content : active.revision.expected_hash);
  useLayoutEffect(() => {
    void source;
    void revision;
    void reveal;
    void visitId;
    return dismiss;
  }, [source, revision, reveal, visitId, dismiss]);
  function jump({ hit }: Lookup, destination: CodeLocation) {
    dismiss();
    current.current?.onJump(destination, toCodePosition(hit.range));
  }
  function start(view: EditorView, hit: SymbolHit, operation: Lookup['operation']) {
    const nav = current.current;
    if (!nav) return;
    dismiss();
    const controller = new AbortController();
    pending.current = controller;
    const request = { view, hit, operation };
    setLookup(request);
    const { line, character } = hit.range;
    void navigateCode(
      operation,
      {
        ...identity(nav.source),
        ...('content' in nav.revision
          ? { content: nav.revision.content.toString() }
          : nav.revision),
        line,
        character,
      },
      controller.signal,
    ).then(
      (result) => {
        if (controller.signal.aborted) return;
        if (
          operation === 'definition' &&
          result.status === 'ok' &&
          !result.truncated &&
          result.locations.length === 1 &&
          result.locations[0]
        )
          jump(request, result.locations[0]);
        else setLookup({ ...request, result });
      },
      (error) => {
        if (controller.signal.aborted) return;
        console.error(error);
        setLookup({
          ...request,
          result:
            error instanceof ApiError && error.status === 409
              ? error.review?.code === 'stale'
                ? 'checkout'
                : 'changed'
              : retryable,
        });
      },
    );
  }
  const [extension] = useState(() =>
    navigationExtension(
      () => !!current.current,
      (view, hit) => start(view, hit, 'definition'),
      dismiss,
    ),
  );
  return {
    extension,
    findReferences: active
      ? (view: EditorView, hit: SymbolHit) => start(view, hit, 'references')
      : undefined,
    popover: lookup && (
      <NavigationPopover
        {...lookup}
        result={typeof lookup.result === 'string' ? errors[lookup.result] : lookup.result}
        dismiss={dismiss}
        choose={(destination) => jump(lookup, destination)}
        retry={
          lookup.result === retryable
            ? () => start(lookup.view, lookup.hit, lookup.operation)
            : undefined
        }
      />
    ),
  };
}
