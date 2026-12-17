import { describe, expect, it } from 'vitest';
import { buildProjectSessionsUrl, buildWebStreamUrl } from './client';

describe('API URL builders', () => {
  // Verifies unset or empty query parameters are strictly omitted on project sessions requests.
  it('omits unset and empty query parameters in buildProjectSessionsUrl', () => {
    expect(buildProjectSessionsUrl('p_123')).toBe('/api/v1/projects/p_123/sessions');
    expect(
      buildProjectSessionsUrl('p_123', {
        status: undefined,
        role: '',
        q: '',
        limit: 50,
        offset: undefined,
      }),
    ).toBe('/api/v1/projects/p_123/sessions?limit=50');
    expect(
      buildProjectSessionsUrl('p_123', {
        status: 'error',
        role: 'coder',
        q: 'sf-1',
        limit: 50,
        offset: 50,
      }),
    ).toBe('/api/v1/projects/p_123/sessions?status=error&role=coder&q=sf-1&limit=50&offset=50');
  });

  // Verifies stream URL omits session and after_seq when no session is attached.
  it('builds stream URLs omitting unset params', () => {
    expect(buildWebStreamUrl()).toBe('/api/v1/web/stream');
    expect(buildWebStreamUrl(null, 5)).toBe('/api/v1/web/stream');
    expect(buildWebStreamUrl('sf-1', 0)).toBe('/api/v1/web/stream?session=sf-1&after_seq=0');
    expect(buildWebStreamUrl('sf-1', 42)).toBe('/api/v1/web/stream?session=sf-1&after_seq=42');
  });
});
