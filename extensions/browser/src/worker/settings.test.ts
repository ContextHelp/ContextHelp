/**
 * @jest-environment node
 */
import { createBus, createMemoryHub, createMemoryTransport } from '@exo/messaging';
import { Rejected, ServerError, Unauthorized, Unreachable } from '../api/errors';
import type { Profile } from '../api/types';
import { NO_TOKEN, type BoundToken, type PickedProfile } from '../server-change';
import { settingsService } from '../services/settings';
import type { Stance } from '../models/captures';
import { SettingsService, type ConnectionClient, type Store } from './settings';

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
) {
  const stores = {
    instanceName: store('default'),
    serverUrl: store(url),
    defaultProfile: store(''),
    defaultPipeline: store(''),
    domainAllow: store<string[]>([]),
    domainDeny: store<string[]>([]),
    lookupsEnabled: store(false),
    redactEnabled: store(true),
    redactCustom: store<string[]>([]),
    defaultHighlightStance: store<Stance | null>('neutral'),
    defaultStance: store<Stance | null>(null),
    token: store(token),
    activeProfile: store<PickedProfile | null>({ slug: 'client-acme', serverOrigin: ORIGIN }),
  };
  const onTokenSaved = jest.fn(async () => {});
  const connect = jest.fn(async () => ({
    health: async () => ({ health: 'healthy' as const }),
    profiles: async (): Promise<Profile[]> => [],
    ...client,
  }));
  return { stores, onTokenSaved, connect, service: new SettingsService(stores, { connect, onTokenSaved }) };
}

describe('SettingsService.get', () => {
  it('reports whether a token is saved, never the token', async () => {
    const { service } = setup();
    const view = await service.get();
    expect(view).toEqual({
      instanceName: 'default',
      serverUrl: 'https://ctxt.example.test',
      defaultProfile: '',
      defaultPipeline: '',
      domainAllow: [],
      domainDeny: [],
      lookupsEnabled: false,
      redactEnabled: true,
      redactCustom: [],
      defaultHighlightStance: 'neutral',
      defaultStance: null,
      hasToken: true,
    });
    expect(JSON.stringify(view)).not.toContain(TOKEN);
  });

  it('says no token when none is saved', async () => {
    const { service } = setup(ORIGIN, NO_TOKEN);
    expect((await service.get()).hasToken).toBe(false);
  });

  it('says no token when the saved one belongs to another server', async () => {
    // The server URL was changed behind the worker (another context wrote
    // storage): the token stays bound to the server it was saved for.
    const { service } = setup('https://other.example.test');
    expect((await service.get()).hasToken).toBe(false);
  });
});

describe('SettingsService.get lookups', () => {
  it('reports lookups off while the server is not local, whatever is saved', async () => {
    const { stores, service } = setup();
    stores.lookupsEnabled.value = true;
    expect((await service.get()).lookupsEnabled).toBe(false);
  });

  it('reports lookups on for a local server', async () => {
    const { stores, service } = setup('http://localhost:8080', NO_TOKEN);
    stores.lookupsEnabled.value = true;
    expect((await service.get()).lookupsEnabled).toBe(true);
  });
});

describe('SettingsService.update', () => {
  it('saves every field, normalized', async () => {
    const { stores, service } = setup();
    const res = await service.update({
      defaultPipeline: ' quick ',
      domainAllow: ['*.Example.com', ''],
      domainDeny: ['ads.example.com'],
      redactEnabled: false,
      redactCustom: [' ACME-1 '],
    });
    expect(stores.defaultPipeline.value).toBe('quick');
    expect(stores.domainAllow.value).toEqual(['*.example.com']);
    expect(stores.domainDeny.value).toEqual(['ads.example.com']);
    expect(stores.redactEnabled.value).toBe(false);
    expect(stores.redactCustom.value).toEqual(['ACME-1']);
    expect(res.settings).toMatchObject({ defaultPipeline: 'quick', redactEnabled: false });
  });

  it('saves the stance defaults, and none', async () => {
    const { stores, service } = setup();
    const res = await service.update({ defaultHighlightStance: null, defaultStance: 'agree' });
    expect(stores.defaultHighlightStance.value).toBeNull();
    expect(stores.defaultStance.value).toBe('agree');
    expect(res.settings).toMatchObject({ defaultHighlightStance: null, defaultStance: 'agree' });
  });

  it('rejects a value that is not a stance and saves nothing', async () => {
    const { stores, service } = setup();
    await expect(service.update({ defaultStance: 'maybe' as never, redactEnabled: false })).rejects.toThrow(
      'settings: defaultStance: not a stance',
    );
    expect(stores.defaultStance.value).toBeNull();
    expect(stores.redactEnabled.value).toBe(true);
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
    await expect(service.update({ domainAllow: ['https://example.com'], redactEnabled: false })).rejects.toThrow(
      /domainAllow/,
    );
    expect(stores.domainAllow.value).toEqual([]);
    expect(stores.redactEnabled.value).toBe(true);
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

  it("drops the session's picked profile when the server origin changes, token or not (FR-22)", async () => {
    const { stores, service } = setup(ORIGIN, NO_TOKEN);
    stores.defaultProfile.value = 'work';
    await service.update({ serverUrl: 'https://other.example.test' });
    expect(stores.activeProfile.value).toBeNull();
    // The options default is left as it is (the settings redesign handles it).
    expect(stores.defaultProfile.value).toBe('work');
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
    ['health 5xx', { health: fail(new ServerError(503, '')) }, 'unreachable'],
    ['health 401', { health: fail(new Unauthorized()) }, 'unauthorized'],
    ['profiles 401', { profiles: fail(new Unauthorized()) }, 'unauthorized'],
    ['profiles 403', { profiles: fail(new Rejected(403, '')) }, 'unauthorized'],
    ['profiles 404', { profiles: fail(new Rejected(404, '')) }, 'unreachable'],
    ['profiles 5xx', { profiles: fail(new ServerError(500, '')) }, 'unreachable'],
    ['profiles unreachable', { profiles: fail(new Unreachable('network')) }, 'unreachable'],
    // Errors that crossed messaging keep only their fields.
    ['cloned 401', { profiles: fail({ kind: 'unauthorized', status: 401 }) }, 'unauthorized'],
    ['unknown error', { health: fail(new Error('boom')) }, 'unreachable'],
  ])('%s -> %s', async (_, client, want) => {
    const { service } = setup(ORIGIN, undefined, client);
    expect(await service.testConnection()).toBe(want);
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
