import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import {
  cancelWorktreeOperation,
  createWorktree,
  getWorktreeOperation,
  getWorktreeOperationOutput,
} from '../../api/client';
import type { CreateWorktreeRequest } from '../../api/types';
import { randomId } from '../../state/useWorkbench';

// Active checkout operations refresh independently of chat admission.
const pollIntervalMs = 400;
const operationKey = (id?: string) => ['launchWorktreeOperation', id] as const;

/** Keeps the checkout operation and its terminal result available for chat admission retries. */
export function useLaunchProvision() {
  const client = useQueryClient();
  const [id, setId] = useState<string>();
  const [showOutput, setShowOutput] = useState(false);
  const start = useMutation({
    mutationFn: createWorktreeRequest,
    onSuccess: (operation, request) => {
      client.setQueryData(operationKey(request.operation_id), operation);
      setId(request.operation_id);
    },
  });
  const status = useQuery({
    queryKey: operationKey(id),
    queryFn: ({ signal }) => getWorktreeOperation(id ?? '', signal),
    enabled: !!id,
    refetchInterval: (query) => (query.state.data?.status === 'running' ? pollIntervalMs : false),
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
    start.mutate({ ...body, operation_id: randomId() });
  }

  function reset() {
    setId(undefined);
    setShowOutput(false);
    start.reset();
    cancel.reset();
  }

  return {
    begin,
    reset,
    running: start.isPending || status.data?.status === 'running',
    status,
    operation: status.data,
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

/** Create with a unique, client-owned operation ID. */
function createWorktreeRequest(body: CreateWorktreeRequest) {
  return createWorktree(body);
}

/** Checkout provisioning state shared by the launch form and its fixed workspace slot. */
export type LaunchProvision = ReturnType<typeof useLaunchProvision>;
