import type { QueryClient } from '@tanstack/react-query';

/** Token-scoped inspection cache family. */
const fileFamily = 'webFile';
/** Token-scoped Git availability cache family. */
const statusFamily = 'webFileBlameStatus';
/** Token and source-hash attribution cache family. */
const blameFamily = 'webFileBlame';

/** Key for checking the Git eligibility of a granted file. */
export const fileBlameStatusKey = (token: string) => [statusFamily, token] as const;

/** Prefix for all source snapshots attributed under one grant. */
export const fileBlameKey = (token: string) => [blameFamily, token] as const;

/** Selects token-keyed file reads, including all attribution snapshots. */
export function isFileGrantQuery(key: readonly unknown[], token?: string) {
  return (
    (key[0] === fileFamily || key[0] === statusFamily || key[0] === blameFamily) &&
    (token === undefined || key[1] === token)
  );
}

/** Retires all token-keyed reads for an invalidated grant. */
export function purgeFileGrantQueries(client: QueryClient, token: string) {
  const filters = {
    predicate: ({ queryKey }: { queryKey: readonly unknown[] }) =>
      isFileGrantQuery(queryKey, token),
  };
  void client.cancelQueries(filters);
  client.removeQueries(filters);
}
