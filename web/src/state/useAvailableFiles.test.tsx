import { act, fireEvent, render, screen } from '@testing-library/react';
import { type ReactNode, StrictMode } from 'react';
import { expect, it, vi } from 'vitest';
import { FileAvailabilityProvider, useFileAvailabilityStore } from './fileAvailabilityStore';
import { useAvailableFiles } from './useAvailableFiles';

// The same grant appears in two independently mounted sources.
const links = [{ token: 'grant', raw_target: 'file.txt' }];

// A source becomes clickable only while the shared store accepts its grant.
function Row({ id, renew }: { id: string; renew: Parameters<typeof useAvailableFiles>[1] }) {
  const available = useAvailableFiles(links, renew, id);
  return available.has('grant') ? <a href="/files/grant">{id}</a> : <span>{id}</span>;
}

// The shell accesses the same cache as the descendants without going through a row.
function Shell({ children }: { children: ReactNode }) {
  const store = useFileAvailabilityStore();
  return (
    <>
      <button type="button" onClick={() => store.invalidate('grant')}>
        Revoke
      </button>
      {children}
    </>
  );
}

// Model a shell-scoped revocation and two descendant rows referencing the same grant.
it('shares checks and revoked results across mounted sources in one provider', async () => {
  // Arrange two rows, each with a renewal callback and the same grant.
  vi.useFakeTimers();
  const renewFirst = vi.fn(async () => {});
  const renewSecond = vi.fn(async () => {});
  const probe = vi.fn(async () => Response.json({ available: ['grant'], expired: [] }));
  vi.stubGlobal('fetch', probe);
  const frame = () => act(() => vi.advanceTimersByTimeAsync(16));
  try {
    render(
      <StrictMode>
        <FileAvailabilityProvider>
          <Shell>
            <Row id="First" renew={renewFirst} />
            <Row id="Second" renew={renewSecond} />
          </Shell>
        </FileAvailabilityProvider>
      </StrictMode>,
    );
    await frame();
    expect(probe).toHaveBeenCalledTimes(1);
    expect(screen.getAllByRole('link')).toHaveLength(2);

    // Act by revoking the grant from the shell rather than from either row.
    probe.mockResolvedValueOnce(Response.json({ available: [], expired: ['grant'] }));
    fireEvent.click(screen.getByRole('button', { name: 'Revoke' }));
    await frame();

    // Assert one new probe and an expired notification for each source.
    expect(probe).toHaveBeenCalledTimes(2);
    expect(screen.queryAllByRole('link')).toHaveLength(0);
    expect(renewFirst).toHaveBeenCalledWith(expect.any(AbortSignal), new Set(['grant']));
    expect(renewSecond).toHaveBeenCalledWith(expect.any(AbortSignal), new Set(['grant']));
  } finally {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  }
});
