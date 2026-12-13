/**
 * @jest-environment node
 */
import { createBus, createMemoryHub, createMemoryTransport } from '@exo/messaging';
import { NO_TOKEN, type BoundToken } from '../server-change';
import { settingsService } from '../services/settings';
import { SettingsService, type Store } from './settings';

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

function setup(url = ORIGIN, token: BoundToken = { origin: ORIGIN, token: TOKEN }) {
  const stores = {
    instanceName: store('default'),
    serverUrl: store(url),
    defaultProfile: store(''),
    token: store(token),
  };
  return { stores, service: new SettingsService(stores) };
}

describe('SettingsService.get', () => {
  it('reports whether a token is saved, never the token', async () => {
    const { service } = setup();
    const view = await service.get();
    expect(view).toEqual({
      instanceName: 'default',
      serverUrl: 'https://ctxt.example.test',
      defaultProfile: '',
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

describe('SettingsService.update', () => {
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
