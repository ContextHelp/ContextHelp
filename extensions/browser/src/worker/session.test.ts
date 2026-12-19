/**
 * @jest-environment node
 */
import type { PickedProfile } from '../server-change';
import { SessionWorker, type SessionStores } from './session';
import type { Store } from './settings';
import { memoryGuarded } from './testing/storage';

const A = 'https://a.example.test';
const B = 'https://b.example.test';
const on = (slug: string, serverOrigin = A): PickedProfile => ({ slug, serverOrigin });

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

function stores(
  active: PickedProfile | null = null,
  defaultProfile = '',
  serverUrl = `${A}/`,
  instanceName = '',
): SessionStores & {
  activeProfile: ReturnType<typeof store<PickedProfile | null>>;
  defaultProfile: ReturnType<typeof memoryGuarded<string>>;
  serverUrl: ReturnType<typeof memoryGuarded<string>>;
  instanceName: ReturnType<typeof memoryGuarded<string>>;
} {
  return {
    activeProfile: store<PickedProfile | null>(active),
    defaultProfile: memoryGuarded('defaultProfile', defaultProfile),
    serverUrl: memoryGuarded('serverUrl', serverUrl),
    instanceName: memoryGuarded('instanceName', instanceName),
    unnamed: 'default',
  };
}

const ok = (value: string) => ({ status: 'ok', value });

describe('session service', () => {
  it('starts at the options default while none is picked this session', async () => {
    await expect(new SessionWorker(stores(null, 'work')).get()).resolves.toEqual({
      activeProfile: 'work',
      defaultProfile: ok('work'),
      server: 'a.example.test',
      serverOrigin: A,
    });
    await expect(new SessionWorker(stores(null, '')).get()).resolves.toEqual({
      activeProfile: null,
      defaultProfile: ok(''),
      server: 'a.example.test',
      serverOrigin: A,
    });
  });

  it('keeps the picked profile, leaving the options default as it is', async () => {
    const s = stores(null, 'work');
    const session = new SessionWorker(s);
    await expect(session.setActiveProfile('research')).resolves.toEqual({
      activeProfile: 'research',
      defaultProfile: ok('work'),
      server: 'a.example.test',
      serverOrigin: A,
    });
    expect(s.activeProfile.writes).toEqual([on('research')]);
    expect(s.defaultProfile.value).toBe('work');
    await expect(new SessionWorker(s).get()).resolves.toMatchObject({ activeProfile: 'research' });
  });

  it('null goes back to the options default', async () => {
    const s = stores(on('research'), 'work');
    await expect(new SessionWorker(s).setActiveProfile(null)).resolves.toEqual({
      activeProfile: 'work',
      defaultProfile: ok('work'),
      server: 'a.example.test',
      serverOrigin: A,
    });
    expect(s.activeProfile.writes).toEqual([null]);
  });

  it.each([[''], ['  '], [42], [{}], ['x'.repeat(201)], ['a\nb']])('refuses %p, nothing written', async (bad) => {
    const s = stores(on('research'), 'work');
    await expect(new SessionWorker(s).setActiveProfile(bad as string)).rejects.toThrow(/session: profile/);
    expect(s.activeProfile.writes).toEqual([]);
  });

  it('trims the slug it keeps', async () => {
    const s = stores();
    await new SessionWorker(s).setActiveProfile('  work ');
    expect(s.activeProfile.writes).toEqual([on('work')]);
  });

  it('binds the pick to the server it was made on: another server ignores it and falls back to the options default', async () => {
    const s = stores(null, 'work');
    await new SessionWorker(s).setActiveProfile('client-acme');
    await s.serverUrl.set(`${B}/`);
    await expect(new SessionWorker(s).get()).resolves.toEqual({ activeProfile: 'work', defaultProfile: ok('work'), server: 'b.example.test', serverOrigin: B });
    await s.defaultProfile.set('');
    await expect(new SessionWorker(s).get()).resolves.toEqual({ activeProfile: null, defaultProfile: ok(''), server: 'b.example.test', serverOrigin: B });
    // Back on the server it was picked on, the pick holds again.
    await s.serverUrl.set(A);
    await expect(new SessionWorker(s).get()).resolves.toMatchObject({ activeProfile: 'client-acme' });
  });

  it('names the saved server by its origin, path left out; none while the setting cannot be read', async () => {
    const s = stores(null, 'work', `${B}/ctxt/`);
    await expect(new SessionWorker(s).get()).resolves.toMatchObject({ serverOrigin: B });
    s.serverUrl.cause = 'invalid';
    expect(await new SessionWorker(s).get()).not.toHaveProperty('serverOrigin');
  });

  it('a path change on the same origin keeps the pick', async () => {
    const s = stores(on('research'), 'work');
    await s.serverUrl.set(`${A}/ctxt`);
    await expect(new SessionWorker(s).get()).resolves.toMatchObject({ activeProfile: 'research' });
  });

  it('with the server setting unreadable: no active profile, and a pick is refused, nothing written', async () => {
    const s = stores(on('research'), 'work');
    s.serverUrl.cause = 'invalid';
    await expect(new SessionWorker(s).get()).resolves.toEqual({ activeProfile: null, defaultProfile: ok('work'), server: null, serverUnknown: true });
    await expect(new SessionWorker(s).setActiveProfile('x')).rejects.toMatchObject({ kind: 'settings-unavailable', field: 'serverUrl' });
    expect(s.activeProfile.writes).toEqual([]);
  });

  it('with the default unreadable: the view says so, and only a pick on this server is active', async () => {
    const s = stores(null, 'work');
    s.defaultProfile.cause = 'unreadable';
    await expect(new SessionWorker(s).get()).resolves.toEqual({ activeProfile: null, defaultProfile: { status: 'unreadable' }, server: 'a.example.test', serverOrigin: A });
    await new SessionWorker(s).setActiveProfile('research');
    await expect(new SessionWorker(s).get()).resolves.toMatchObject({ activeProfile: 'research' });
  });

  it('names the saved server by its host, with the port when it has one', async () => {
    await expect(new SessionWorker(stores()).get()).resolves.toMatchObject({ server: 'a.example.test' });
    await expect(new SessionWorker(stores(null, '', 'http://localhost:8080/ctxt')).get()).resolves.toMatchObject({
      server: 'localhost:8080',
    });
  });

  it('names the saved server by its instance name when one is set, as the pill and Saving to show it', async () => {
    await expect(new SessionWorker(stores(null, 'work', `${A}/`, 'Home')).get()).resolves.toEqual({
      activeProfile: 'work',
      defaultProfile: ok('work'),
      server: 'Home',
      serverOrigin: A,
    });
    await expect(new SessionWorker(stores(null, '', `${A}/`, '  Work laptop ')).get()).resolves.toMatchObject({ server: 'Work laptop' });
  });

  it.each([[''], ['   '], ['default'], [' default ']])('with no instance name set (%p; "default" is the install default and what a cleared field saves): the host names the server', async (name) => {
    await expect(new SessionWorker(stores(null, '', 'http://localhost:8080/ctxt', name)).get()).resolves.toMatchObject({
      server: 'localhost:8080',
    });
  });

  it('with the instance name unreadable: the host names the server, nothing unknown about it', async () => {
    const s = stores(null, 'work', `${A}/`, 'Home');
    s.instanceName.cause = 'unreadable';
    const view = await new SessionWorker(s).get();
    expect(view.server).toBe('a.example.test');
    expect(view.serverUnknown).toBeUndefined();
  });

  it('a name with no server behind it names nothing: none saved, or the server setting unreadable', async () => {
    const none = await new SessionWorker(stores(null, 'work', '', 'Home')).get();
    expect(none.server).toBeNull();
    expect(none.serverUnknown).toBeUndefined();
    const s = stores(null, 'work', `${A}/`, 'Home');
    s.serverUrl.cause = 'invalid';
    await expect(new SessionWorker(s).get()).resolves.toMatchObject({ server: null, serverUnknown: true });
  });

  it('no server saved: no name, and nothing unknown about it', async () => {
    const view = await new SessionWorker(stores(null, 'work', '')).get();
    expect(view.server).toBeNull();
    expect(view.serverUnknown).toBeUndefined();
  });

  it.each([
    ['example.com:8080', 'example.com:8080'],
    ['user:secret@example.com:8080/ctxt', 'example.com:8080'],
    ['https://user:secret@a.example.test/ctxt', 'a.example.test'],
    ['not a url', 'not a url'],
  ])('a saved address that is no URL (%p) is named by its host, never its scheme or credentials', async (url, name) => {
    const view = await new SessionWorker(stores(null, 'work', url)).get();
    expect(view.server).toBe(name);
    expect(view.serverUnknown).toBeUndefined();
  });

  it.each([['https://'], ['user:secret@'], ['  /path?token=abc']])('a saved address with no host left (%p): unknown, nothing of it passed on', async (url) => {
    const view = await new SessionWorker(stores(null, 'work', url)).get();
    expect(view).toMatchObject({ server: null, serverUnknown: true });
    expect(JSON.stringify(view)).not.toMatch(/secret|token|path/);
  });

  it('no server name while the server setting is unreadable: unknown, not unset', async () => {
    const s = stores(null, 'work');
    s.serverUrl.cause = 'invalid';
    await expect(new SessionWorker(s).get()).resolves.toMatchObject({ server: null, serverUnknown: true });
  });

  it.each([['research'], [{ slug: 'research' }], [{ slug: 42, serverOrigin: A }], [{ slug: '', serverOrigin: A }]])(
    'ignores a kept value without a server origin or slug: %p',
    async (kept) => {
      const s = stores(kept as unknown as PickedProfile, 'work');
      await expect(new SessionWorker(s).get()).resolves.toMatchObject({ activeProfile: 'work' });
    },
  );
});
