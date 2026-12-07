import type { components, paths } from '@encore/protocol';
import { queryOptions } from '@tanstack/react-query';
import createClient from 'openapi-fetch';

export type SystemInfo = components['schemas']['SystemInfo'];

/** Typed `/api/v1` client; the Vite dev server proxies it to the Go core on :8080. */
export const api = createClient<paths>({ baseUrl: '/api/v1' });

/**
 * Server capabilities, or `null` when no Encore server answers: offline, the Go core not running,
 * or a static host whose SPA fallback returns HTML instead of JSON.
 */
export async function fetchSystemInfo(client = api): Promise<SystemInfo | null> {
  try {
    const { data } = await client.GET('/system/info');
    return data ?? null;
  } catch {
    return null;
  }
}

export const systemInfoQuery = queryOptions({
  queryKey: ['system', 'info'],
  queryFn: () => fetchSystemInfo(),
});
