import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useRef, useState } from 'react';
import {
  ApiError,
  cancelWorktreeOperation,
  createWorktree,
  getWorktreeOperation,
  getWorktreeOperationOutput,
  WorkspaceApiError,
} from '../../api/client';
import type { CreateWorktreeRequest } from '../../api/types';
import { randomId } from '../../state/useWorkbench';

// Active checkout operations refresh independently of chat admission.
const pollIntervalMs = 400;
const operationKey = (id?: string) => ['launchWorktreeOperation', id] as const;

/** A typed not-found response cannot recover by polling the same ID. */
function operationMissing(error: Error | null) {
  return (
    error instanceof WorkspaceApiError &&
    error.status === 404 &&
    error.code === 'operation_not_found'
  );
}

/** Keep the operation ID if admission may have happened despite a lost or unreadable reply. */
function definitelyRejected(error: Error) {
  return (
    error instanceof ApiError &&
    ((error.status >= 400 && error.status < 500 && error.status !== 408) ||
      (error instanceof WorkspaceApiError && error.code === 'daemon_shutting_down'))
  );
}

/** Keeps the checkout operation and its terminal result available for chat admission retries. */
export function useLaunchProvision() {
  const client = useQueryClient();
  const [id, setId] = useState<string>();
  const [showOutput, setShowOutput] = useState(false);
  const submitted = useRef<{ operationId: string; payloadHash: string }>(undefined);
  const start = useMutation({
    mutationFn: (body: CreateWorktreeRequest) => createWorktree(body),
    onError: (error) => {
      if (definitelyRejected(error)) submitted.current = undefined;
    },
    onSuccess: (operation, request) => {
      submitted.current = undefined;
      client.setQueryData(operationKey(request.operation_id), operation);
      setId(request.operation_id);
    },
  });
  const status = useQuery({
    queryKey: operationKey(id),
    queryFn: ({ signal }) => getWorktreeOperation(id ?? '', signal),
    enabled: !!id,
    refetchInterval: (query) =>
      query.state.data?.status === 'running' && !operationMissing(query.state.error)
        ? pollIntervalMs
        : false,
    refetchOnReconnect: false,
    retry: false,
    refetchOnWindowFocus: false,
    staleTime: Infinity,
  });
  const cancel = useMutation({
    mutationFn: cancelWorktreeOperation,
    onSuccess: () => void status.refetch(),
  });
  const output = useQuery({
    queryKey: ['launchWorktreeOutput', id],
    queryFn: ({ signal }) => getWorktreeOperationOutput(id ?? '', signal),
    enabled: showOutput && !!id && !!status.data?.has_output,
    retry: false,
    staleTime: Infinity,
  });

  function begin(body: Omit<CreateWorktreeRequest, 'operation_id'>) {
    setShowOutput(false);
    setId(undefined);
    cancel.reset();
    // The form constructs the JSON payload in a fixed order, excluding the operation ID.
    const payloadHash = JSON.stringify(body);
    const operationId =
      submitted.current?.payloadHash === payloadHash ? submitted.current.operationId : randomId();
    submitted.current = { operationId, payloadHash };
    start.mutate({ ...body, operation_id: operationId });
  }

  function reset() {
    setId(undefined);
    setShowOutput(false);
    start.reset();
    cancel.reset();
  }

  const lost = operationMissing(status.error);
  const operation = lost ? undefined : status.data;
  return {
    begin,
    reset,
    running: start.isPending || operation?.status === 'running',
    status,
    lost,
    operation,
    rejection: start.error,
    cancel: () => {
      if (id) cancel.mutate(id);
    },
    canceling: cancel.isPending,
    cancelRequested: cancel.isPending || cancel.isSuccess,
    cancelError: cancel.error,
    output,
    showOutput,
    revealOutput: () => setShowOutput(true),
  };
}

/** Checkout provisioning state shared by the launch form and its fixed workspace slot. */
export type LaunchProvision = ReturnType<typeof useLaunchProvision>;
