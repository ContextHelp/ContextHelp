/**
 * @jest-environment node
 */
import { createBus, createMemoryHub, createMemoryTransport } from '@exo/messaging';
import { Rejected, ServerError, Unauthorized, Unreachable } from '../api/errors';
import type { Profile } from '../api/types';
import { NO_TOKEN, type BoundToken, type PickedProfile } from '../server-change';
import { settingsService } from '../services/settings';
import { SettingsService, type ConnectionClient, type Store } from './settings';
import { memorySettings } from './testing/storage';
import { createMemoryStorageAdapter } from '@exo/testing';
import { persisted } from '@exo/storage';
import { createSettingsStores } from './settings-store';

function store<T>(initial: T): Store<T> & { value: T } {
  const s = {
    value: initial,
    ready: Promise.resolve(),
    get: () => s.value,
    set: async (v: T) => {
      s.value = v;
    },
  };
  return s;
}

const TOKEN = 'secret-token-value';
const ORIGIN = 'https://ctxt.example.test';

function setup(
  url = ORIGIN,
  token: BoundToken = { origin: ORIGIN, token: TOKEN },
  client: Partial<ConnectionClient> = {},
  access = true,
) {
  const set = memorySettings({ serverUrl: url });
  const stores = {
    ...set.stores,
    token: store(token),
    activeProfile: store<PickedProfile | null>({ slug: 'client-acme', serverOrigin: ORIGIN }),
  };
  const onTokenSaved = jest.fn(async () => {});
  const connect = jest.fn(async () => ({
    health: async () => ({ health: 'healthy' as const }),
    profiles: async (): Promise<Profile[]> => [],
    ...client,
  }));
  const onServerChanged = jest.fn();
  const onChanged = jest.fn();
  const onWritten = jest.fn();
  const serverAccess = jest.fn(async (_: string) => access);
  const service = new SettingsService(
    { settings: set, token: stores.token, activeProfile: stores.activeProfile },
    { connect, onTokenSaved, onServerChanged, onChanged, onWritten, serverAccess },
  );
  return { set, stores, onTokenSaved, onServerChanged, onChanged, onWritten, serverAccess, connect, service };
}

describe('SettingsService.get', () => {
  it('reports whether a token is saved, never the token', async () => {
    const { service } = setup();
    const view = await service.get();
    const ok = (value: unknown) => ({ status: 'ok', value });
    expect(view).toEqual({
      instanceName: ok('default'),
      serverUrl: ok('https://ctxt.example.test'),
      defaultProfile: ok(''),
      defaultPipeline: ok(''),
      domainAllow: ok([]),
      domainDeny: ok([]),
      lookupsEnabled: ok(false),
      redactPreset: ok('default'),
      redactCustom: ok([]),
      defaultHighlightStance: ok('neutral'),
      defaultStance: ok(null),
      openIn: ok('panel'),
      reviewQueued: ok(true),
      stanceStyle: 'thumbs',
      hasToken: true,
    });
    expect(JSON.stringify(view)).not.toContain(TOKEN);
  });

  it('says no token when none is saved', async () => {
    const { service } = setup(ORIGIN, NO_TOKEN);
    expect((await service.get()).hasToken).toBe(false);
  });

  it('says no token when the saved one belongs to another server', async () => {
    // The token stays bound to the server it was saved for.
    const { service } = setup('https://other.example.test');
    expect((await service.get()).hasToken).toBe(false);
  });
});

describe('SettingsService.get lookups', () => {
  it('reports lookups off while the server is not local, whatever is saved', async () => {
    const { stores, service } = setup();
    stores.lookupsEnabled.value = true;
    expect((await service.get()).lookupsEnabled).toEqual({ status: 'ok', value: false });
  });

  it('reports lookups on for a local server', async () => {
    const { stores, service } = setup('http://localhost:8080', NO_TOKEN);
    stores.lookupsEnabled.value = true;
    expect((await service.get()).lookupsEnabled).toEqual({ status: 'ok', value: true });
  });
});

describe('SettingsService.update', () => {
  it('saves every field, normalized', async () => {
    const { stores, service } = setup();
    const res = await service.update({
      defaultPipeline: ' quick ',
      domainAllow: ['*.Example.com', ''],
      domainDeny: ['ads.example.com'],
      redactPreset: 'off' as const,
      redactCustom: [' ACME-1 '],
    });
    expect(stores.defaultPipeline.value).toBe('quick');
    expect(stores.domainAllow.value).toEqual(['*.example.com']);
    expect(stores.domainDeny.value).toEqual(['ads.example.com']);
    expect(stores.redactPreset.value).toBe('off');
    expect(stores.redactCustom.value).toEqual(['ACME-1']);
    expect(res.settings).toMatchObject({
      defaultPipeline: { status: 'ok', value: 'quick' },
      redactPreset: { status: 'ok', value: 'off' },
    });
  });

  it('saves the stance defaults, and none', async () => {
    const { stores, service } = setup();
    const res = await service.update({ defaultHighlightStance: null, defaultStance: 'agree' });
    expect(stores.defaultHighlightStance.value).toBeNull();
    expect(stores.defaultStance.value).toBe('agree');
    expect(res.settings).toMatchObject({
      defaultHighlightStance: { status: 'ok', value: null },
      defaultStance: { status: 'ok', value: 'agree' },
    });
  });

  it('rejects a value that is not a stance and saves nothing', async () => {
    const { stores, service } = setup();
    await expect(service.update({ defaultStance: 'maybe' as never, redactPreset: 'off' as const })).rejects.toThrow(
      'settings: defaultStance: not a stance',
    );
    expect(stores.defaultStance.value).toBeNull();
    expect(stores.redactPreset.value).toBe('default');
  });

  it('rejects an invalid server URL and saves nothing', async () => {
    const { stores, service } = setup();
    await expect(
      service.update({ serverUrl: 'https://user:pw@other.example.test', defaultPipeline: 'x', token: 'n' }),
    ).rejects.toThrow(/serverUrl: remove the user name or password/);
    expect(stores.serverUrl.value).toBe(ORIGIN);
    expect(stores.defaultPipeline.value).toBe('');
    expect(stores.token.value).toEqual({ origin: ORIGIN, token: TOKEN });
  });

  it('rejects an invalid domain entry and saves nothing', async () => {
    const { stores, service } = setup();
    await expect(service.update({ domainAllow: ['https://example.com'], redactPreset: 'off' as const })).rejects.toThrow(
      /domainAllow/,
    );
    expect(stores.domainAllow.value).toEqual([]);
    expect(stores.redactPreset.value).toBe('default');
  });

  it.each([
    ['token', { token: 42 }],
    ['instanceName', { instanceName: ['x'] }],
  ])('rejects a %s that is not text and saves nothing', async (field, bad) => {
    const { stores, service } = setup();
    await expect(service.update({ ...(bad as object), defaultPipeline: 'x' })).rejects.toThrow(
      `settings: ${field}: not text`,
    );
    expect(stores.defaultPipeline.value).toBe('');
    expect(stores.instanceName.value).toBe('default');
    expect(stores.token.value).toEqual({ origin: ORIGIN, token: TOKEN });
  });

  it('retries captures parked as unauthorized when a new token is saved', async () => {
    const { onTokenSaved, service } = setup();
    await service.update({ token: 'fresh' });
    expect(onTokenSaved).toHaveBeenCalledTimes(1);
  });

  it('does not retry them when the token is kept, removed or cleared', async () => {
    const { onTokenSaved, service } = setup();
    await service.update({ defaultProfile: 'p' });
    await service.update({ serverUrl: 'https://other.example.test' });
    await service.update({ token: '' });
    expect(onTokenSaved).not.toHaveBeenCalled();
  });


  it('keeps the token when none is given and the origin stays', async () => {
    const { stores, service } = setup();
    const res = await service.update({ serverUrl: 'https://ctxt.example.test/prefix', instanceName: 'work' });
    expect(stores.token.value).toEqual({ origin: ORIGIN, token: TOKEN });
    expect(stores.serverUrl.value).toBe('https://ctxt.example.test/prefix');
    expect(stores.instanceName.value).toBe('work');
    expect(res.tokenCleared).toBe(false);
  });

  it('clears the token when the server origin changes without a new one', async () => {
    const { stores, service } = setup();
    const res = await service.update({ serverUrl: 'https://other.example.test' });
    expect(stores.token.value).toEqual(NO_TOKEN);
    expect(res).toEqual({ settings: expect.objectContaining({ hasToken: false }), tokenCleared: true });
  });

  it("drops the session's pick, the default profile and the default pipeline when the server origin changes", async () => {
    const { stores, service } = setup(ORIGIN, NO_TOKEN);
    stores.defaultProfile.value = 'work';
    stores.defaultPipeline.value = 'quick';
    await service.update({ serverUrl: 'https://other.example.test' });
    expect(stores.activeProfile.value).toBeNull();
    expect(stores.defaultProfile.value).toBe('');
    expect(stores.defaultPipeline.value).toBe('');
  });

  it('restarts the event stream after a server or token write, and announces every write', async () => {
    const { onServerChanged, onChanged, service } = setup();
    await service.update({ redactPreset: 'off' as const });
    expect(onServerChanged).not.toHaveBeenCalled();
    expect(onChanged).toHaveBeenCalledTimes(1);
    await service.update({ token: 'fresh' });
    expect(onServerChanged).toHaveBeenCalledTimes(1);
    await service.update({ serverUrl: 'https://other.example.test' });
    expect(onServerChanged).toHaveBeenCalledTimes(2);
    expect(onChanged).toHaveBeenCalledTimes(3);
  });

  it('names the fields each write wrote, the ones an origin change clears included, the token never', async () => {
    const { onWritten, service } = setup();
    const written = () => [...(onWritten.mock.calls.at(-1)![0] as Set<string>)].sort();
    await service.update({ domainDeny: ['example.com'], lookupsEnabled: true });
    expect(written()).toEqual(['domainDeny', 'lookupsEnabled']);
    await service.update({ token: 'fresh' });
    expect(written()).toEqual([]);
    await service.update({ serverUrl: `${ORIGIN}/kb` });
    expect(written()).toEqual(['serverUrl']);
    await service.update({ serverUrl: 'https://other.example.test' });
    expect(written()).toEqual(['defaultPipeline', 'defaultProfile', 'serverUrl']);
  });

  it('refuses a token while the server setting cannot be read; removing it is allowed', async () => {
    const { stores, service } = setup();
    stores.serverUrl.cause = 'invalid';
    await expect(service.update({ token: 'n', redactPreset: 'off' as const })).rejects.toThrow('Save the server address first.');
    expect(stores.redactPreset.value).toBe('default');
    await service.update({ token: '' });
    expect(stores.token.value).toEqual(NO_TOKEN);
    expect((await service.get()).hasToken).toBe(false);
  });

  it('writes only the fields in the patch', async () => {
    const { stores, service } = setup();
    stores.domainDeny.cause = 'unreadable';
    await service.update({ redactPreset: 'off' as const });
    expect((await service.get()).domainDeny).toEqual({ status: 'unreadable' });
  });

  it("keeps the session's picked profile while the origin stays", async () => {
    const { stores, service } = setup();
    await service.update({ serverUrl: 'https://ctxt.example.test/prefix' });
    await service.update({ instanceName: 'work', defaultProfile: 'work' });
    expect(stores.activeProfile.value).toEqual({ slug: 'client-acme', serverOrigin: ORIGIN });
  });

  it('drops a picked profile with a new token for a new server too', async () => {
    const { stores, service } = setup();
    await service.update({ serverUrl: 'https://other.example.test', token: 'new-token' });
    expect(stores.activeProfile.value).toBeNull();
  });

  it('saves a token given together with a new server', async () => {
    const { stores, service } = setup();
    const res = await service.update({ serverUrl: 'https://other.example.test/x', token: 'new-token' });
    expect(stores.token.value).toEqual({ origin: 'https://other.example.test', token: 'new-token' });
    expect(res.tokenCleared).toBe(false);
  });

  it('removes the token when given an empty one', async () => {
    const { stores, service } = setup();
    await service.update({ token: '' });
    expect(stores.token.value).toEqual(NO_TOKEN);
  });

  it('binds a token entered alone to the saved server', async () => {
    const { stores, service } = setup('http://localhost:8080/ctxt', NO_TOKEN);
    const res = await service.update({ token: 'fresh' });
    expect(stores.token.value).toEqual({ origin: 'http://localhost:8080', token: 'fresh' });
    expect(res.settings.hasToken).toBe(true);
  });

  it('never returns the token it saved', async () => {
    const { service } = setup();
    const res = await service.update({ token: 'fresh-secret' });
    expect(JSON.stringify(res)).not.toMatch(/fresh-secret|secret-token-value/);
  });
});

describe('SettingsService.update: where ctxt opens', () => {
  it('saves the choice and names it among the fields written', async () => {
    const { set, service, onWritten } = setup();
    const res = await service.update({ openIn: 'window' });
    expect(await set.stores.openIn.read()).toEqual({ ok: true, value: 'window' });
    expect(res.settings.openIn).toEqual({ status: 'ok', value: 'window' });
    expect(onWritten).toHaveBeenLastCalledWith(new Set(['openIn']));
  });

  it.each(['auto', 'tab'])('refuses %s, writing nothing', async (openIn) => {
    const { set, service, onWritten } = setup();
    await expect(service.update({ openIn: openIn as never })).rejects.toThrow('settings: openIn: not side panel or window');
    expect(await set.stores.openIn.read()).toEqual({ ok: true, value: 'panel' });
    expect(onWritten).not.toHaveBeenCalled();
  });

  it('a stored choice that fails the check (automatic, from an older build) reads as the side panel', async () => {
    const adapter = createMemoryStorageAdapter();
    const raw = persisted<unknown>('openIn', null, { adapter });
    await raw.ready;
    await raw.set('auto');
    const set = createSettingsStores({ adapter });
    expect(await set.stores.openIn.read()).toMatchObject({ ok: false, cause: 'invalid' });
    const service = new SettingsService({ settings: set, token: store(NO_TOKEN), activeProfile: store<PickedProfile | null>(null) });
    expect((await service.get()).openIn).toEqual({ status: 'ok', value: 'panel' });
  });

  it('an unreadable choice stays unreadable: no default is shown for it', async () => {
    const { set, service } = setup();
    set.stores.openIn.cause = 'unreadable';
    expect((await service.get()).openIn).toEqual({ status: 'unreadable' });
  });
});

describe('SettingsService: stance style', () => {
  function onDatabase(adapter = createMemoryStorageAdapter()) {
    const onChanged = jest.fn();
    const onWritten = jest.fn();
    const service = new SettingsService(
      { settings: createSettingsStores({ adapter }), token: store(NO_TOKEN), activeProfile: store<PickedProfile | null>(null) },
      { onChanged, onWritten },
    );
    return { adapter, service, onChanged, onWritten };
  }

  it('is thumbs and faces while none is picked, and writes nothing for it', async () => {
    const { adapter, service } = onDatabase();
    expect((await service.get()).stanceStyle).toBe('thumbs');
    const raw = persisted<unknown>('exo.rating.appearance.stance', null, { adapter });
    await raw.ready;
    expect(raw.get()).toBeNull();
  });

  it('a style stored before the default moved to thumbs and faces stays as stored', async () => {
    const adapter = createMemoryStorageAdapter();
    const raw = persisted<unknown>('exo.rating.appearance.stance', null, { adapter });
    await raw.ready;
    await raw.set('swatch');
    expect((await onDatabase(adapter).service.get()).stanceStyle).toBe('swatch');
  });

  it('writes a picked style, tells pages to read again, and a fresh worker reads it', async () => {
    const { adapter, service, onChanged } = onDatabase();
    const res = await service.update({ stanceStyle: 'icon-label' });
    expect(res.settings.stanceStyle).toBe('icon-label');
    expect(onChanged).toHaveBeenCalledTimes(1);
    expect((await onDatabase(adapter).service.get()).stanceStyle).toBe('icon-label');
  });

  it('a style alone writes no setting field', async () => {
    const { service, onWritten } = onDatabase();
    await service.update({ stanceStyle: 'emoji' });
    expect(onWritten).toHaveBeenLastCalledWith(new Set());
  });

  it.each(['sparkles', '', 7, null])('refuses %p, writing nothing', async (style) => {
    const { service, onChanged } = onDatabase();
    await expect(service.update({ stanceStyle: style as never })).rejects.toThrow('settings: stanceStyle: not a stance style');
    expect((await service.get()).stanceStyle).toBe('thumbs');
    expect(onChanged).not.toHaveBeenCalled();
  });

  it('a stored style it does not offer reads as thumbs and faces', async () => {
    const adapter = createMemoryStorageAdapter();
    const raw = persisted<unknown>('exo.rating.appearance.stance', null, { adapter });
    await raw.ready;
    await raw.set('sparkles');
    expect((await onDatabase(adapter).service.get()).stanceStyle).toBe('thumbs');
  });
});

describe('SettingsService.testConnection', () => {
  const fail = (e: unknown) => async () => {
    throw e;
  };

  it('is connected when health and profiles answer', async () => {
    const { connect, service } = setup();
    expect(await service.testConnection()).toBe('connected');
    expect(connect).toHaveBeenCalledTimes(1);
  });

  it.each<[string, Partial<ConnectionClient>, string]>([
    ['health unreachable', { health: fail(new Unreachable('network')) }, 'unreachable'],
    ['health timeout', { health: fail(new Unreachable('timeout')) }, 'unreachable'],
    ['health 5xx', { health: fail(new ServerError(503, '')) }, 'error'],
    ['health 401', { health: fail(new Unauthorized()) }, 'unauthorized'],
    ['profiles 401', { profiles: fail(new Unauthorized()) }, 'unauthorized'],
    ['profiles 403', { profiles: fail(new Rejected(403, '')) }, 'unauthorized'],
    ['profiles 404', { profiles: fail(new Rejected(404, '')) }, 'error'],
    ['profiles 5xx', { profiles: fail(new ServerError(500, '')) }, 'error'],
    ['profiles unreachable', { profiles: fail(new Unreachable('network')) }, 'unreachable'],
    // Errors that crossed messaging keep only their fields.
    ['cloned 401', { profiles: fail({ kind: 'unauthorized', status: 401 }) }, 'unauthorized'],
    ['cloned 5xx', { health: fail({ kind: 'server', status: 502 }) }, 'error'],
    ['unknown error', { health: fail(new Error('boom')) }, 'error'],
  ])('%s -> %s', async (_, client, want) => {
    const { service } = setup(ORIGIN, undefined, client);
    expect(await service.testConnection()).toBe(want);
  });

  it('unreachable without the host permission for the saved server: no access', async () => {
    const { service, serverAccess } = setup(ORIGIN, undefined, { health: fail(new Unreachable('network')) }, false);
    expect(await service.testConnection()).toBe('no-access');
    expect(serverAccess).toHaveBeenCalledWith(ORIGIN);
  });

  it('unreachable with the host permission: unreachable', async () => {
    const { service, serverAccess } = setup(ORIGIN, undefined, { health: fail(new Unreachable('network')) }, true);
    expect(await service.testConnection()).toBe('unreachable');
    expect(serverAccess).toHaveBeenCalledWith(ORIGIN);
  });

  it('an answer from the server needs no permission check', async () => {
    const { service, serverAccess } = setup(ORIGIN, undefined, { profiles: fail(new Unauthorized()) }, false);
    expect(await service.testConnection()).toBe('unauthorized');
    expect(serverAccess).not.toHaveBeenCalled();
  });

  it('checks the token only after health answers', async () => {
    const profiles = jest.fn(async () => []);
    const { service } = setup(ORIGIN, undefined, { health: fail(new Unreachable('network')), profiles });
    await service.testConnection();
    expect(profiles).not.toHaveBeenCalled();
  });
});

describe('settings service over the transport', () => {
  it('serves pages a token-free view', async () => {
    const hub = createMemoryHub();
    const worker = createBus({ transport: createMemoryTransport({ hub }), context: 'background' });
    const page = createBus({ transport: createMemoryTransport({ hub }), context: 'options' });
    const { service } = setup();
    const stop = settingsService.serve(service, { bus: worker });
    try {
      const proxy = settingsService.get({ bus: page });
      const view = await proxy.get();
      expect(view.hasToken).toBe(true);
      expect(JSON.stringify(view)).not.toContain(TOKEN);
      const res = await proxy.update({ defaultProfile: 'p' });
      expect(JSON.stringify(res)).not.toContain(TOKEN);
    } finally {
      stop();
    }
  });
});
