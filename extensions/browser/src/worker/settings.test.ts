/**
 * @jest-environment node
 */
import { createBus, createMemoryHub, createMemoryTransport } from '@exo/messaging';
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

function setup(url = 'https://ctxt.example.test', token = TOKEN) {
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
    const { service } = setup('https://ctxt.example.test', '');
    expect((await service.get()).hasToken).toBe(false);
  });
});

describe('SettingsService.update', () => {
  it('keeps the token when none is given and the origin stays', async () => {
    const { stores, service } = setup();
    const res = await service.update({ serverUrl: 'https://ctxt.example.test/prefix', instanceName: 'work' });
    expect(stores.token.value).toBe(TOKEN);
    expect(stores.serverUrl.value).toBe('https://ctxt.example.test/prefix');
    expect(stores.instanceName.value).toBe('work');
    expect(res.tokenCleared).toBe(false);
  });

  it('clears the token when the server origin changes without a new one', async () => {
    const { stores, service } = setup();
    const res = await service.update({ serverUrl: 'https://other.example.test' });
    expect(stores.token.value).toBe('');
    expect(res).toEqual({ settings: expect.objectContaining({ hasToken: false }), tokenCleared: true });
  });

  it('saves a token given together with a new server', async () => {
    const { stores, service } = setup();
    const res = await service.update({ serverUrl: 'https://other.example.test', token: 'new-token' });
    expect(stores.token.value).toBe('new-token');
    expect(res.tokenCleared).toBe(false);
  });

  it('removes the token when given an empty one', async () => {
    const { stores, service } = setup();
    await service.update({ token: '' });
    expect(stores.token.value).toBe('');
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
