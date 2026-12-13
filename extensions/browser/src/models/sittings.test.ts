/** @jest-environment node */
import { createFakeClock, createMemoryStorageAdapter } from '@exo/testing';
import { SITTING_RETENTION_MS, createSittingStore } from './sittings';

const URL_A = 'https://example.com/post';
const URL_B = 'https://example.com/other';

function world() {
  const clock = createFakeClock({ start: 1_000_000 });
  let n = 0;
  const store = createSittingStore({ adapter: createMemoryStorageAdapter(), now: clock.now, newId: () => `s${++n}` });
  return { clock, store };
}

describe('sittings', () => {
  it('a new sitting is open, for one page and tab, with the carry it starts with', async () => {
    const { store } = world();
    const s = await store.create(URL_A, 7, 'work');
    expect(s).toEqual({
      id: 's1',
      urlNormalized: URL_A,
      tabId: 7,
      startedAt: 1_000_000,
      carry: { hints: [], mentions: [], profile: 'work' },
    });
    expect(await store.latest(URL_A)).toEqual(s);
    expect(await store.latest(URL_B)).toBeNull();
  });

  it('leaving the page ends the sitting of that tab, not another tab or the same page reloaded', async () => {
    const { store, clock } = world();
    const a = await store.create(URL_A, 1, '');
    const b = await store.create(URL_B, 2, '');
    expect(await store.leave(1, URL_A)).toEqual([]);
    clock.advance(5);
    expect(await store.leave(1, URL_B)).toEqual([a.id]);
    expect((await store.get(a.id))?.endedAt).toBe(1_000_005);
    expect((await store.get(b.id))?.endedAt).toBeUndefined();
    // A page whose URL the browser withholds is another page.
    expect(await store.leave(2, null)).toEqual([b.id]);
  });

  it('resume reopens an ended sitting for the tab it came back in', async () => {
    const { store } = world();
    const s = await store.create(URL_A, 1, '');
    await store.leave(1, URL_B);
    const r = await store.resume(s.id, 3);
    expect(r.endedAt).toBeUndefined();
    expect(r.tabId).toBe(3);
  });

  it('carry keeps the hints and mentions, deduplicated, and the profile', async () => {
    const { store } = world();
    const s = await store.create(URL_A, 1, '');
    await store.setCarry(s.id, { hints: ['go', 'go', 'db'], mentions: ['@acme.widgets'] });
    await store.setProfile(s.id, 'work');
    expect((await store.get(s.id))?.carry).toEqual({ hints: ['go', 'db'], mentions: ['@acme.widgets'], profile: 'work' });
  });

  it('a sitting ended more than 24 h ago is expired; an open one never is', async () => {
    const { store, clock } = world();
    const ended = await store.create(URL_A, 1, '');
    const open = await store.create(URL_B, 2, '');
    await store.leave(1, null);
    clock.advance(SITTING_RETENTION_MS);
    expect(await store.expired()).toEqual([]);
    clock.advance(1);
    expect((await store.expired()).map((s) => s.id)).toEqual([ended.id]);
    await store.delete(ended.id);
    expect(await store.get(ended.id)).toBeNull();
    expect(await store.get(open.id)).not.toBeNull();
  });

  it('refuses a malformed record', async () => {
    const { store } = world();
    await expect(store.create('', 1, '')).rejects.toThrow(/urlNormalized/);
  });
});
