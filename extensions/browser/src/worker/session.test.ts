/**
 * @jest-environment node
 */
import { SessionWorker, type SessionStores } from './session';
import type { Store } from './settings';

function store<T>(value: T): Store<T> & { writes: T[] } {
  let v = value;
  const writes: T[] = [];
  return {
    writes,
    ready: Promise.resolve(),
    get: () => v,
    set: async (next) => {
      v = next;
      writes.push(next);
    },
  };
}

function stores(active: string | null = null, defaultProfile = ''): SessionStores & {
  activeProfile: ReturnType<typeof store<string | null>>;
} {
  return { activeProfile: store<string | null>(active), defaultProfile: store(defaultProfile) };
}

describe('session service (FR-22)', () => {
  it('starts at the options default while none is picked this session', async () => {
    await expect(new SessionWorker(stores(null, 'work')).get()).resolves.toEqual({
      activeProfile: 'work',
      defaultProfile: 'work',
    });
    await expect(new SessionWorker(stores(null, '')).get()).resolves.toEqual({
      activeProfile: null,
      defaultProfile: null,
    });
  });

  it('keeps the picked profile, leaving the options default as it is', async () => {
    const s = stores(null, 'work');
    const session = new SessionWorker(s);
    await expect(session.setActiveProfile('research')).resolves.toEqual({
      activeProfile: 'research',
      defaultProfile: 'work',
    });
    expect(s.activeProfile.writes).toEqual(['research']);
    expect(s.defaultProfile.get()).toBe('work');
    await expect(new SessionWorker(s).get()).resolves.toMatchObject({ activeProfile: 'research' });
  });

  it('null goes back to the options default', async () => {
    const s = stores('research', 'work');
    await expect(new SessionWorker(s).setActiveProfile(null)).resolves.toEqual({
      activeProfile: 'work',
      defaultProfile: 'work',
    });
    expect(s.activeProfile.writes).toEqual([null]);
  });

  it.each([[''], ['  '], [42], [{}], ['x'.repeat(201)], ['a\nb']])('refuses %p, nothing written', async (bad) => {
    const s = stores('research', 'work');
    await expect(new SessionWorker(s).setActiveProfile(bad as string)).rejects.toThrow(/session: profile/);
    expect(s.activeProfile.writes).toEqual([]);
  });

  it('trims the slug it keeps', async () => {
    const s = stores();
    await new SessionWorker(s).setActiveProfile('  work ');
    expect(s.activeProfile.writes).toEqual(['work']);
  });
});
