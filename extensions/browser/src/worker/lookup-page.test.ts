import { createMemoryStorageAdapter } from '@exo/testing';
import type { LookupResponse } from '../api/client';
import { createLookupStore } from '../models/lookups';
import { LookupWorker, type LookupContext } from './lookup';

const LOCAL = 'http://localhost:8080';
const PAGE = 'https://example.com/a';

/**
 * The sidebar's page reads (FR-10, FR-11): the same gate as the badge,
 * with the reason when nothing was sent.
 */
function world(over: Partial<LookupContext> = {}, answer: (q: string) => Partial<LookupResponse> = () => ({})) {
  const store = createLookupStore({ adapter: createMemoryStorageAdapter(), now: () => 1000 });
  const grant = { tabs: true };
  const api = {
    lookup: jest.fn(
      async (q: string, _o?: { limit?: number; profile?: string }): Promise<LookupResponse> => ({
        data: q.startsWith('source=="ctxt-history-probe:') ? [] : ([{ id: 'o1' }, { id: 'o2' }] as LookupResponse['data']),
        total: 2,
        historyOff: true,
        ...answer(q),
      }),
    ),
  };
  const ctx: LookupContext = {
    serverUrl: LOCAL,
    profile: '',
    lookupsEnabled: true,
    domainAllow: [],
    domainDeny: [],
    api,
    ...over,
  };
  const worker = new LookupWorker({ store, context: async () => ctx, tabsGranted: async () => grant.tabs, nonce: () => 'n' });
  const pageCalls = () => api.lookup.mock.calls.filter(([q]) => !q.startsWith('source=="ctxt-history-probe:'));
  return { worker, api, grant, pageCalls };
}

describe('page lookups for the sidebar', () => {
  it('answers the object ids found for the page', async () => {
    const w = world();
    await expect(w.worker.page(PAGE)).resolves.toEqual({ url: PAGE, total: 2, objectIds: ['o1', 'o2'] });
  });

  it.each<[string, Partial<LookupContext>, string]>([
    ['lookups off', { lookupsEnabled: false }, 'lookups-off'],
    ['a server not on this computer', { serverUrl: 'https://ctxt.example.test' }, 'remote-server'],
    ['the domain denied', { domainDeny: ['example.com'] }, 'domain'],
    ['the domain not on the allow list', { domainAllow: ['other.test'] }, 'domain'],
  ])('%s: sends nothing at all, not even the probe, and says why', async (_, over, reason) => {
    const w = world(over);
    await expect(w.worker.page(PAGE)).resolves.toEqual({ blocked: reason });
    expect(w.api.lookup).not.toHaveBeenCalled();
  });

  it('no tabs grant: nothing sent, the reason given', async () => {
    const w = world();
    w.grant.tabs = false;
    await expect(w.worker.page(PAGE)).resolves.toEqual({ blocked: 'no-grant' });
    expect(w.api.lookup).not.toHaveBeenCalled();
  });

  it('a credential-shaped or non-web URL is not looked up', async () => {
    const w = world();
    await expect(w.worker.page('https://example.com/a?token=s3cret')).resolves.toEqual({ blocked: 'not-lookable' });
    await expect(w.worker.page('chrome://settings')).resolves.toEqual({ blocked: 'not-lookable' });
    expect(w.api.lookup).not.toHaveBeenCalled();
  });

  it('a server whose probe answer lacks the opt-out header: no URL sent, history-recorded given', async () => {
    const w = world({}, () => ({ historyOff: false }));
    await expect(w.worker.page(PAGE)).resolves.toEqual({ blocked: 'history-recorded' });
    expect(w.pageCalls()).toHaveLength(0);
    await expect(w.worker.status()).resolves.toBe('history-recorded');
  });

  it('a lookup answer without the header turns lookups off for the server, with the reason', async () => {
    let calls = 0;
    const w = world({}, (q) => (q.startsWith('source=="ctxt-history-probe:') ? {} : { historyOff: calls++ > 0 }));
    await expect(w.worker.page(PAGE)).resolves.toEqual({ blocked: 'history-recorded' });
    await expect(w.worker.page('https://example.com/b')).resolves.toEqual({ blocked: 'history-recorded' });
    expect(w.pageCalls()).toHaveLength(1);
  });

  it('a server that cannot be reached rejects, for the section to show the error', async () => {
    const w = world();
    w.api.lookup.mockRejectedValue(Object.assign(new Error('down'), { kind: 'unreachable' }));
    await expect(w.worker.page(PAGE)).rejects.toMatchObject({ kind: 'unreachable' });
  });
});
