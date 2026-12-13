/**
 * @jest-environment node
 */
/**
 * The worker as the browser starts it: the real entrypoint, Exo messaging
 * and storage, over a fake `chrome` whose storage areas record every call.
 * The token lands in the session area only, and nothing (app code or Exo)
 * widens an area with setAccessLevel: the session area's default, closed
 * to content scripts, is the boundary. The Firefox shape exposes the areas,
 * without setAccessLevel, under `browser` only; `chrome` is a distinct object
 * whose storage is a trap, so the token rules hold through Exo's `browser`
 * seam and any read of `chrome.storage` fails the test. App code calls
 * `chrome` for everything else.
 */
import { SenderNotAllowed, defineMessages } from '@exo/messaging';
import type { PlatformSenderLike, RuntimeLike } from '@exo/messaging';
import type { MessageBus } from '@exo/types';
import { settingsService } from '../services/settings';
import { apiService } from '../services/api';
import { EVENT_STREAM_PORT } from './ports';

const mockTarget = { browser: 'chrome', manifestVersion: 3 };
jest.mock('@exo/cli/env', () => ({
  target: mockTarget,
  mode: 'development',
  env: { EXO_PUBLIC_CTXT_SERVER_URL: 'http://localhost:8080' },
}));

const EXT_ID = 'abcdefghijklmnopabcdefghijklmnop';
const BASE = `chrome-extension://${EXT_ID}`;
const FIREFOX_BASE = 'moz-extension://2f6c2a4e-6f0b-4c7e-9a51-0d3b8c1e5a77';
const TOKEN = 'test-token';

type Fn = (...a: never[]) => unknown;

class Event<F extends Fn = Fn> {
  readonly fns = new Set<F>();
  addListener(fn: F) {
    this.fns.add(fn);
  }
  removeListener(fn: F) {
    this.fns.delete(fn);
  }
  hasListener(fn: F) {
    return this.fns.has(fn);
  }
}

type Listener = (message: unknown, sender: PlatformSenderLike) => Promise<unknown> | undefined | void;

function area(onChanged: Event, name: string) {
  const data = new Map<string, unknown>();
  const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v)) as T;
  return {
    data,
    setAccessLevel: jest.fn(async () => undefined),
    async get(keys?: string | string[] | null) {
      const list = keys == null ? [...data.keys()] : Array.isArray(keys) ? keys : [keys];
      return Object.fromEntries(list.filter((k) => data.has(k)).map((k) => [k, clone(data.get(k))]));
    },
    async set(items: Record<string, unknown>) {
      const changes: Record<string, unknown> = {};
      for (const [k, v] of Object.entries(items)) {
        changes[k] = { oldValue: data.get(k), newValue: clone(v) };
        data.set(k, clone(v));
      }
      for (const fn of onChanged.fns) (fn as (c: unknown, a: string) => void)(changes, name);
    },
    async remove(keys: string | string[]) {
      for (const k of Array.isArray(keys) ? keys : [keys]) data.delete(k);
    },
    async clear() {
      data.clear();
    },
  };
}

function fakeChrome(base = BASE) {
  const onChanged = new Event();
  const toWorker = new Event<Listener>();
  const deliver = async (message: unknown, sender: PlatformSenderLike) => {
    const wire = JSON.parse(JSON.stringify(message)) as unknown;
    for (const fn of toWorker.fns) {
      const answer = fn(wire, sender);
      if (answer !== undefined) return answer;
    }
    throw new Error('Could not establish connection. Receiving end does not exist.');
  };
  const storage = {
    onChanged,
    local: area(onChanged, 'local'),
    session: area(onChanged, 'session'),
    sync: area(onChanged, 'sync'),
  };
  const chrome = {
    runtime: {
      id: EXT_ID,
      getURL: (p: string) => `${base}/${p}`,
      onMessage: toWorker,
      sendMessage: (m: unknown) => deliver(m, {}),
      onConnect: new Event(),
      onInstalled: new Event(),
      onStartup: new Event(),
    },
    storage,
    sidePanel: { setPanelBehavior: jest.fn(async () => undefined), open: jest.fn(async () => undefined) },
    commands: { onCommand: new Event() },
    tabs: { sendMessage: jest.fn(async () => undefined), query: jest.fn(async () => []) },
  };
  /** A runtime as seen from another extension context; the browser stamps `sender`. */
  const from = (sender: PlatformSenderLike): RuntimeLike => ({
    id: EXT_ID,
    onMessage: new Event<Listener>(),
    sendMessage: (m) => deliver(m, sender),
  });
  return { chrome, storage, from };
}

let fake: ReturnType<typeof fakeChrome>;

beforeEach(async () => {
  fake = fakeChrome();
  (globalThis as { chrome?: unknown }).chrome = fake.chrome;
  await startWorker();
});

afterEach(() => {
  delete (globalThis as { chrome?: unknown }).chrome;
});

async function startWorker() {
  let entry: { main?: () => void } | undefined;
  jest.isolateModules(() => {
    entry = (require('../entrypoints/background') as { default: { main?: () => void } }).default;
  });
  entry?.main?.();
  await new Promise((r) => setTimeout(r, 0));
}

const OPTIONS_PAGE: PlatformSenderLike = { id: EXT_ID, url: `${BASE}/options.html`, origin: BASE, tab: { id: 7 } };
const CONTENT_SCRIPT: PlatformSenderLike = {
  id: EXT_ID,
  tab: { id: 3 },
  url: 'https://example.com/a',
  origin: 'https://example.com',
  frameId: 0,
};

const busFrom = (sender: PlatformSenderLike, context: 'options' | 'content-script') =>
  defineMessages({
    context,
    runtime: fake.from(sender),
    streams: false,
    defaultTimeoutMs: 500,
    defaultMaxReplays: 0,
  }) as unknown as MessageBus;

const optionsPage = () => settingsService.get({ bus: busFrom(OPTIONS_PAGE, 'options'), timeoutMs: 500 });

const setAccessLevelCalls = () =>
  (['local', 'session', 'sync'] as const).flatMap((a) => fake.storage[a].setAccessLevel.mock.calls.map(() => a));

describe('worker start', () => {
  it('widens no storage area', () => {
    expect(setAccessLevelCalls()).toEqual([]);
  });

  it('keeps a saved token in the session area only, bound to its server', async () => {
    const page = optionsPage();
    const res = await page.update({ serverUrl: 'http://127.0.0.1:8080', token: TOKEN });
    expect(res.settings.hasToken).toBe(true);

    const session = JSON.stringify([...fake.storage.session.data]);
    expect(session).toContain(TOKEN);
    expect([...fake.storage.session.data.values()]).toContainEqual({
      v: { origin: 'http://127.0.0.1:8080', token: TOKEN },
    });
    expect(JSON.stringify([...fake.storage.local.data])).not.toContain(TOKEN);
    expect(fake.storage.sync.data.size).toBe(0);
    expect(setAccessLevelCalls()).toEqual([]);
  });

  it('clears the token when the server changes', async () => {
    const page = optionsPage();
    await page.update({ serverUrl: 'http://127.0.0.1:8080', token: TOKEN });
    const res = await page.update({ serverUrl: 'https://other.example.test' });
    expect(res).toMatchObject({ tokenCleared: true, settings: { hasToken: false } });
    expect(JSON.stringify([...fake.storage.session.data])).not.toContain(TOKEN);
  });
});

describe('worker start: services', () => {
  it('refuses a content script on both token services, reads and writes alike', async () => {
    const settings = settingsService.get({ bus: busFrom(CONTENT_SCRIPT, 'content-script'), timeoutMs: 500 });
    const api = apiService.get({ bus: busFrom(CONTENT_SCRIPT, 'content-script'), timeoutMs: 500 });
    await expect(settings.get()).rejects.toBeInstanceOf(SenderNotAllowed);
    await expect(settings.update({ serverUrl: 'http://127.0.0.1:8080', token: TOKEN })).rejects.toBeInstanceOf(
      SenderNotAllowed,
    );
    await expect(api.tags('a', 5)).rejects.toBeInstanceOf(SenderNotAllowed);
    expect(JSON.stringify([...fake.storage.session.data])).not.toContain(TOKEN);
  });
});

describe('worker start: ports', () => {
  const open = (sender: PlatformSenderLike, name = EVENT_STREAM_PORT) => {
    const port = {
      name,
      sender,
      postMessage: jest.fn(),
      disconnect: jest.fn(),
      onMessage: new Event(),
      onDisconnect: new Event(),
    };
    for (const fn of fake.chrome.runtime.onConnect.fns) (fn as (p: unknown) => void)(port);
    return port;
  };

  it('disconnects a content script unanswered', () => {
    const port = open({ id: EXT_ID, tab: { id: 3 }, url: 'https://example.com/a', origin: 'https://example.com' });
    expect(port.disconnect).toHaveBeenCalledTimes(1);
    expect(port.postMessage).not.toHaveBeenCalled();
  });

  it('keeps a port from the side panel', () => {
    const port = open({ id: EXT_ID, url: `${BASE}/sidepanel.html`, origin: BASE });
    expect(port.disconnect).not.toHaveBeenCalled();
  });

  it("refuses a content script's bus port and closes it: none of its messages reach a page", () => {
    const page = open({ id: EXT_ID, url: `${BASE}/sidepanel.html`, origin: BASE }, 'exo-events:page');
    const cs = open(CONTENT_SCRIPT, 'exo-events:cs');
    expect(cs.postMessage.mock.calls).toEqual([
      [{ proto: 'exo-msg/1', type: 'exo:refused', reason: 'sender-not-allowed' }],
    ]);
    expect(cs.disconnect).toHaveBeenCalledTimes(1);
    expect(cs.onMessage.fns.size).toBe(0);
    expect(page.onMessage.fns.size).toBe(1);
    expect(page.disconnect).not.toHaveBeenCalled();
  });
});

describe('worker start on Firefox', () => {
  /**
   * Firefox, as the extension sees it, no setAccessLevel. `browser` carries
   * the storage areas; `chrome` is a separate object with the same
   * non-storage members and a trap for storage: touching it is recorded,
   * and every area call rejects.
   */
  function firefox() {
    const f = fakeChrome(FIREFOX_BASE);
    for (const a of ['local', 'session', 'sync'] as const) {
      delete (f.storage[a] as { setAccessLevel?: unknown }).setAccessLevel;
    }
    const { sidePanel: _, ...rest } = f.chrome;
    const ns = {
      ...rest,
      sidebarAction: { open: jest.fn(async () => undefined), close: jest.fn(async () => undefined) },
      action: { onClicked: new Event() },
    };
    const chromeStorageUses: string[] = [];
    const trapArea = (name: string) =>
      new Proxy(
        {},
        {
          get: (_t, prop) => {
            chromeStorageUses.push(`${name}.${String(prop)}`);
            return () => Promise.reject(new Error(`chrome.storage.${name}.${String(prop)} used`));
          },
        },
      );
    const { storage: _storage, ...chromeRest } = ns;
    const chromeNs = {
      ...chromeRest,
      get storage() {
        chromeStorageUses.push('storage');
        return {
          local: trapArea('local'),
          session: trapArea('session'),
          sync: trapArea('sync'),
          onChanged: new Event(),
        };
      },
    };
    return { ...f, ns, chromeNs, chromeStorageUses };
  }
  let ff: ReturnType<typeof firefox>;
  const OPTIONS: PlatformSenderLike = { id: EXT_ID, url: `${FIREFOX_BASE}/options.html`, tab: { id: 7 } };
  const CS: PlatformSenderLike = { id: EXT_ID, tab: { id: 3 }, url: 'https://example.com/a', frameId: 0 };
  const ffBus = (sender: PlatformSenderLike, context: 'options' | 'content-script') =>
    defineMessages({
      context,
      runtime: ff.from(sender),
      streams: false,
      defaultTimeoutMs: 500,
      defaultMaxReplays: 0,
    }) as unknown as MessageBus;

  beforeEach(async () => {
    mockTarget.browser = 'firefox';
    ff = firefox();
    const g = globalThis as { chrome?: unknown; browser?: unknown };
    g.chrome = ff.chromeNs;
    g.browser = ff.ns;
    await startWorker();
  });

  afterEach(() => {
    expect(ff.chromeStorageUses).toEqual([]);
    mockTarget.browser = 'chrome';
    delete (globalThis as { browser?: unknown }).browser;
  });

  it('keeps a saved token in the session area only, bound to its server', async () => {
    const page = settingsService.get({ bus: ffBus(OPTIONS, 'options'), timeoutMs: 500 });
    const res = await page.update({ serverUrl: 'http://127.0.0.1:8080', token: TOKEN });
    expect(res.settings.hasToken).toBe(true);
    expect([...ff.storage.session.data.values()]).toContainEqual({
      v: { origin: 'http://127.0.0.1:8080', token: TOKEN },
    });
    expect(JSON.stringify([...ff.storage.local.data])).not.toContain(TOKEN);
    expect(ff.storage.sync.data.size).toBe(0);
    expect((await page.get()).hasToken).toBe(true);
  });

  it('refuses a content script on both token services', async () => {
    const settings = settingsService.get({ bus: ffBus(CS, 'content-script'), timeoutMs: 500 });
    const api = apiService.get({ bus: ffBus(CS, 'content-script'), timeoutMs: 500 });
    await expect(settings.get()).rejects.toBeInstanceOf(SenderNotAllowed);
    await expect(api.tags('a', 5)).rejects.toBeInstanceOf(SenderNotAllowed);
  });
});
