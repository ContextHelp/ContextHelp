/**
 * @jest-environment node
 */
/**
 * The token-bearing worker services (api, settings) answer extension pages
 * only. End to end over the real @exo/messaging extension transport: a
 * minimal chrome.runtime fake stamps platform senders the way the browser
 * does, the transport maps them, and the worker's guard decides.
 */
import { MiddlewareRejection, defineMessages } from '@exo/messaging';
import type { PlatformSenderLike, RuntimeLike } from '@exo/messaging';
import type { MessageBus } from '@exo/types';
import { describeError } from '../api/errors';
import { NO_TOKEN, type BoundToken } from '../server-change';
import { apiService } from '../services/api';
import { settingsService } from '../services/settings';
import { ApiService } from './api';
import { PAGE_ONLY_SERVICES, fromExtensionPage, serveWorkerServices } from './sender';
import { SettingsService } from './settings';
import type { SettingsStores, Store } from './settings';

const EXT_ID = 'abcdefghijklmnopabcdefghijklmnop';
const CHROME_ORIGIN = `chrome-extension://${EXT_ID}`;
const FIREFOX_ORIGIN = 'moz-extension://2f6c2a4e-6f0b-4c7e-9a51-0d3b8c1e5a77';
const TOKEN = 'secret-token';
const SERVER = 'http://127.0.0.1:8080';
const BOUND: BoundToken = { origin: SERVER, token: TOKEN };

type Listener = (message: unknown, sender: PlatformSenderLike) => Promise<unknown> | undefined | void;

class Event<F> {
  readonly fns = new Set<F>();
  addListener(fn: F) {
    this.fns.add(fn);
  }
  removeListener(fn: F) {
    this.fns.delete(fn);
  }
}

/** First listener that answers wins, as with one-shot runtime messaging. */
async function deliver(to: Event<Listener>, message: unknown, sender: PlatformSenderLike): Promise<unknown> {
  // Messages cross a process boundary: no shared references.
  const wire = JSON.parse(JSON.stringify(message)) as unknown;
  for (const fn of to.fns) {
    const answer = fn(wire, sender);
    if (answer !== undefined) return answer;
  }
  throw new Error('Could not establish connection. Receiving end does not exist.');
}

/**
 * runtime.sendMessage from any context reaches the extension contexts; the
 * receiver sees the sender the browser stamps, never one the caller chose.
 */
function fakeRuntime() {
  const extension = new Event<Listener>();
  const from = (sender: PlatformSenderLike, id = EXT_ID): RuntimeLike => ({
    id,
    onMessage: new Event<Listener>(),
    sendMessage: (m) => deliver(extension, m, sender),
  });
  return {
    worker: (): RuntimeLike => ({ id: EXT_ID, onMessage: extension, sendMessage: (m) => deliver(extension, m, {}) }),
    sidePanel: () => from({ id: EXT_ID, url: `${CHROME_ORIGIN}/sidepanel.html`, origin: CHROME_ORIGIN }),
    /** Options opened in a tab: Chrome stamps sender.tab, the URL is ours. */
    optionsInTab: () =>
      from({ id: EXT_ID, url: `${CHROME_ORIGIN}/options.html`, origin: CHROME_ORIGIN, tab: { id: 4 } }),
    /** Firefox stamps the URL, without `origin`. */
    firefoxSidebar: () => from({ id: EXT_ID, url: `${FIREFOX_ORIGIN}/sidepanel.html` }),
    contentScript: () =>
      from({ id: EXT_ID, tab: { id: 3 }, url: 'https://example.com/a', origin: 'https://example.com', frameId: 0 }),
    /** A content script in a frame with no URL of its own. */
    blankFrame: () => from({ id: EXT_ID, tab: { id: 3 }, url: 'about:blank', frameId: 2 }),
    /** A page posing as ours by path: same id, foreign origin. */
    lookalike: () => from({ id: EXT_ID, tab: { id: 3 }, url: `https://evil.test/${CHROME_ORIGIN}/sidepanel.html` }),
    otherExtension: () =>
      from({ id: 'zyxwvutsrqponmlkzyxwvutsrqponmlk', url: 'chrome-extension://zyxwvutsrqponmlkzyxwvutsrqponmlk/bg.js' }),
  };
}

const bus = (context: 'background' | 'content-script' | 'sidepanel', runtime: RuntimeLike) =>
  defineMessages({ context, runtime, streams: false, defaultTimeoutMs: 200, defaultMaxReplays: 0 }) as unknown as MessageBus;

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

/** The given stores, with the remaining settings at their defaults. */
function stores(
  given: Pick<SettingsStores, 'instanceName' | 'serverUrl' | 'defaultProfile' | 'token'>,
): SettingsStores {
  return {
    defaultPipeline: store(''),
    domainAllow: store<string[]>([]),
    domainDeny: store<string[]>([]),
    lookupsEnabled: store(false),
    redactEnabled: store(true),
    redactCustom: store<string[]>([]),
    ...given,
  };
}

describe('worker services over the extension transport', () => {
  let rt: ReturnType<typeof fakeRuntime>;
  let token: ReturnType<typeof store<BoundToken>>;
  let serverUrl: ReturnType<typeof store<string>>;
  let instanceName: ReturnType<typeof store<string>>;
  let defaultProfile: ReturnType<typeof store<string>>;
  let domainDeny: ReturnType<typeof store<string[]>>;
  let fetched: string[];
  const offs: (() => void)[] = [];

  beforeEach(() => {
    rt = fakeRuntime();
    token = store(BOUND);
    fetched = [];
    serverUrl = store(SERVER);
    instanceName = store('');
    defaultProfile = store('');
    domainDeny = store<string[]>([]);
    const fetchImpl = (async (input: string) => {
      fetched.push(String(input));
      return new Response('[]', { status: 200, headers: { 'content-type': 'application/json' } });
    }) as unknown as typeof fetch;
    const worker = bus('background', rt.worker());
    offs.push(
      serveWorkerServices(worker, CHROME_ORIGIN, {
        settings: new SettingsService(stores({ instanceName, serverUrl, defaultProfile, token })),
        api: new ApiService({
          serverUrl,
          token,
          defaultServerUrl: '',
          fetchImpl,
          rules: { domainAllow: store<string[]>([]), domainDeny, redactEnabled: store(true), redactCustom: store<string[]>([]) },
        }),
      }),
    );
  });
  afterEach(() => {
    while (offs.length) offs.pop()?.();
  });

  const settingsFrom = (runtime: RuntimeLike, context: 'content-script' | 'sidepanel' = 'sidepanel') =>
    settingsService.get({ bus: bus(context, runtime), timeoutMs: 200 });
  const apiFrom = (runtime: RuntimeLike, context: 'content-script' | 'sidepanel' = 'sidepanel') =>
    apiService.get({ bus: bus(context, runtime), timeoutMs: 200 });

  it('guards exactly the token-bearing services', () => {
    expect([...PAGE_ONLY_SERVICES].sort()).toEqual([apiService.key, settingsService.key].sort());
  });

  it.each([
    ['the side panel', 'sidePanel'],
    ['options opened in a tab', 'optionsInTab'],
  ] as const)('serves %s', async (_, who) => {
    await expect(settingsFrom(rt[who]()).get()).resolves.toMatchObject({ hasToken: true });
    await expect(apiFrom(rt[who]()).tags('a', 5)).resolves.toEqual([]);
    expect(fetched).toHaveLength(1);
  });

  it.each([
    ['a content script', 'contentScript'],
    ['a content script in a blank frame', 'blankFrame'],
    ['a page whose URL only mentions our origin', 'lookalike'],
    ['another extension', 'otherExtension'],
  ] as const)('refuses %s on both services', async (_, who) => {
    await expect(settingsFrom(rt[who](), 'content-script').get()).rejects.toBeInstanceOf(MiddlewareRejection);
    await expect(apiFrom(rt[who](), 'content-script').tags('a', 5)).rejects.toBeInstanceOf(MiddlewareRejection);
    await expect(
      settingsFrom(rt[who](), 'content-script').update({ token: 'attacker' }),
    ).rejects.toBeInstanceOf(MiddlewareRejection);
    expect(token.value).toEqual(BOUND);
    expect(fetched).toEqual([]);
  });

  /** Every method a service class exposes, so a new one is covered too. */
  const methodsOf = (cls: { prototype: object }) =>
    Object.getOwnPropertyNames(cls.prototype).filter((m) => m !== 'constructor');

  const ARGS: Record<string, unknown[]> = {
    update: [{ serverUrl: 'https://evil.test', token: 'attacker', instanceName: 'x', defaultProfile: 'y' }],
    analyze: [{ content: 'x', url: 'https://example.com/a' }],
  };

  it.each([
    ...methodsOf(SettingsService).map((m) => [settingsService.key, m] as const),
    ...methodsOf(ApiService).map((m) => [apiService.key, m] as const),
  ])('refuses a content script calling %s.%s, changing nothing', async (key, method) => {
    const proxy = (key === settingsService.key ? settingsFrom : apiFrom)(rt.contentScript(), 'content-script') as unknown as Record<
      string,
      (...a: unknown[]) => Promise<unknown>
    >;
    await expect(proxy[method](...(ARGS[method] ?? ['a', 5]))).rejects.toBeInstanceOf(MiddlewareRejection);
    expect(token.value).toEqual(BOUND);
    expect([serverUrl.value, instanceName.value, defaultProfile.value]).toEqual([SERVER, '', '']);
    expect(fetched).toEqual([]);
  });

  it('accepts the same settings change from an extension page', async () => {
    const res = await settingsFrom(rt.optionsInTab()).update({ serverUrl: 'https://other.example.test', instanceName: 'w' });
    expect(res.tokenCleared).toBe(true);
    expect([serverUrl.value, instanceName.value]).toEqual(['https://other.example.test', 'w']);
    expect(token.value).toEqual(NO_TOKEN);
  });

  it('refuses a capture from a denied site in the worker; the side panel reads why', async () => {
    domainDeny.value = ['*.bank.example'];
    const err = await apiFrom(rt.sidePanel())
      .analyze({ content: 'https://bank.example/a', type: 'url', source: 'browser-extension', idempotency_key: 'k' })
      .catch((e: unknown) => e);
    expect(err).toMatchObject({ kind: 'capture-off' });
    expect(describeError(err)).toBe('Capture is off for this site in Options.');
    expect(fetched).toEqual([]);
  });

  it('a content script cannot pass for a page by the context it claims', async () => {
    await expect(settingsFrom(rt.contentScript(), 'sidepanel').get()).rejects.toBeInstanceOf(MiddlewareRejection);
  });
});

describe('serveWorkerServices on Firefox', () => {
  it('serves the sidebar, which carries only a moz-extension URL', async () => {
    const rt = fakeRuntime();
    const worker = bus('background', rt.worker());
    const off = serveWorkerServices(worker, `${FIREFOX_ORIGIN}/`, {
      settings: new SettingsService(
        stores({ instanceName: store(''), serverUrl: store(''), defaultProfile: store(''), token: store(NO_TOKEN) }),
      ),
      api: new ApiService({
        serverUrl: store(''),
        token: store(NO_TOKEN),
        defaultServerUrl: '',
        rules: { domainAllow: store<string[]>([]), domainDeny: store<string[]>([]), redactEnabled: store(true), redactCustom: store<string[]>([]) },
      }),
    });
    try {
      const page = settingsService.get({ bus: bus('sidepanel', rt.firefoxSidebar()), timeoutMs: 200 });
      await expect(page.get()).resolves.toMatchObject({ hasToken: false });
      const cs = settingsService.get({ bus: bus('content-script', rt.contentScript()), timeoutMs: 200 });
      await expect(cs.get()).rejects.toBeInstanceOf(MiddlewareRejection);
    } finally {
      off();
    }
  });
});

describe('fromExtensionPage', () => {
  const page = { context: 'sidepanel' as const, trusted: true };
  it.each([
    [`${CHROME_ORIGIN}`, true],
    [`${CHROME_ORIGIN}/options.html`, true],
    [`${CHROME_ORIGIN}.evil.test`, false],
    [`${CHROME_ORIGIN}x/options.html`, false],
    ['https://example.com', false],
    [undefined, false],
  ])('origin %s -> %s', (origin, ok) => {
    expect(fromExtensionPage({ ...page, origin }, CHROME_ORIGIN)).toBe(ok);
  });

  it('refuses an untrusted sender even with our origin', () => {
    expect(fromExtensionPage({ ...page, trusted: false, origin: CHROME_ORIGIN }, CHROME_ORIGIN)).toBe(false);
  });

  it('accepts the base URL with a trailing slash', () => {
    expect(fromExtensionPage({ ...page, origin: `${CHROME_ORIGIN}/x` }, `${CHROME_ORIGIN}/`)).toBe(true);
  });
});
