import { useLayoutEffect, useRef, useState } from 'react';

/** A latest-only request with cancellation before manual editing or leaving a target. */
export function useDraftRequest(identity: string) {
  const active = useRef<{ identity: string; controller: AbortController } | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  useLayoutEffect(() => {
    setBusy(false);
    setError(undefined);
    return () => {
      if (active.current?.identity === identity) {
        active.current.controller.abort();
        active.current = null;
      }
    };
  }, [identity]);
  const cancel = () => {
    active.current?.controller.abort();
    active.current = null;
    setBusy(false);
    setError(undefined);
  };
  async function run<Result>(
    request: (signal: AbortSignal) => Promise<Result>,
    accept: (result: Result) => void,
  ) {
    cancel();
    const controller = new AbortController();
    active.current = { identity, controller };
    setBusy(true);
    try {
      const result = await request(controller.signal);
      if (active.current?.controller === controller) accept(result);
    } catch (reason) {
      if (active.current?.controller === controller)
        setError(reason instanceof Error ? reason.message : String(reason));
    } finally {
      if (active.current?.controller === controller) {
        active.current = null;
        setBusy(false);
      }
    }
  }
  return { busy, error, cancel, run };
}
