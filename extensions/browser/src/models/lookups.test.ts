import { createMemoryStorageAdapter } from '@exo/testing';
import { LOOKUP_TTL_MS, createLookupStore, type LookupEntry } from './lookups';

const URL_A = 'https://example.com/a';
const SCOPE = { serverOrigin: 'http://localhost:8080', profile: 'work' };

function entry(over: Partial<LookupEntry> = {}): LookupEntry {
  return { urlNormalized: URL_A, total: 3, objectIds: ['o1', 'o2', 'o3'], fetchedAt: 1000, ...SCOPE, ...over };
}

describe('lookups store', () => {
  it('keeps an entry for ten minutes', async () => {
    let t = 1000;
    const store = createLookupStore({ adapter: createMemoryStorageAdapter(), now: () => t });
    await store.put(entry());

    t = 1000 + LOOKUP_TTL_MS - 1;
    await expect(store.fresh(URL_A, SCOPE)).resolves.toMatchObject({ total: 3 });
    t = 1000 + LOOKUP_TTL_MS;
    await expect(store.fresh(URL_A, SCOPE)).resolves.toBeNull();
    expect(LOOKUP_TTL_MS).toBe(10 * 60 * 1000);
  });

  it('survives a new store over the same database (worker restart)', async () => {
    const adapter = createMemoryStorageAdapter();
    await createLookupStore({ adapter, now: () => 1000 }).put(entry());
    await expect(createLookupStore({ adapter, now: () => 2000 }).fresh(URL_A, SCOPE)).resolves.toMatchObject({
      total: 3,
      objectIds: ['o1', 'o2', 'o3'],
    });
  });

  it('misses for another profile or another server', async () => {
    const store = createLookupStore({ adapter: createMemoryStorageAdapter(), now: () => 1000 });
    await store.put(entry());
    await expect(store.fresh(URL_A, { ...SCOPE, profile: 'home' })).resolves.toBeNull();
    await expect(store.fresh(URL_A, { ...SCOPE, serverOrigin: 'http://127.0.0.1:9000' })).resolves.toBeNull();
  });

  it('invalidates by URL and by object id, and clears', async () => {
    const store = createLookupStore({ adapter: createMemoryStorageAdapter(), now: () => 1000 });
    await store.put(entry());
    await store.put(entry({ urlNormalized: 'https://example.com/b', objectIds: ['o9'] }));
    await store.put(entry({ urlNormalized: 'https://example.com/c', objectIds: ['o7'] }));

    await store.invalidate(URL_A);
    await expect(store.fresh(URL_A, SCOPE)).resolves.toBeNull();

    await expect(store.invalidateObject('o9')).resolves.toEqual(['https://example.com/b']);
    await expect(store.fresh('https://example.com/b', SCOPE)).resolves.toBeNull();
    await expect(store.fresh('https://example.com/c', SCOPE)).resolves.not.toBeNull();

    await store.clear();
    await expect(store.fresh('https://example.com/c', SCOPE)).resolves.toBeNull();
  });

  it('refuses an entry without a URL', async () => {
    const store = createLookupStore({ adapter: createMemoryStorageAdapter() });
    await expect(store.put(entry({ urlNormalized: '' }))).rejects.toThrow(/urlNormalized/);
  });
});
