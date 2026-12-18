/**
 * @jest-environment node
 */
/**
 * The token-bearing worker services (api, settings) answer extension pages
 * only. End to end over the real @exo/messaging extension transport: a
 * minimal chrome.runtime fake stamps platform senders the way the browser
 * does, Exo classifies them, and its serve guard decides.
 */
import { SenderNotAllowed, defineMessages } from '@exo/messaging';
import type { PlatformSenderLike, RuntimeLike } from '@exo/messaging';
import type { MessageBus } from '@exo/types';
import { describeError } from '../api/errors';
import { NO_TOKEN, type BoundToken, type PickedProfile } from '../server-change';
import { apiService } from '../services/api';
import { settingsService } from '../services/settings';
import { createMemoryStorageAdapter } from '@exo/testing';
import { createCaptureStore } from '../models/captures';
import { inboxService } from '../services/inbox';
import { pendingService, type PendingService } from '../services/pending';
import { relatedService, type RelatedRequest } from '../assist/related';
import { ApiService } from './api';
import type { TabFacts } from './capture';
import { InboxWorker } from './inbox';
import { PAGES_ONLY, servePageServices, serveTokenServices, workerBus, type PageServices } from './serve';
import { SettingsService } from './settings';
import type { Store } from './settings';
import { memoryGuarded, memorySettings } from './testing/storage';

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
 * `base` is the worker's own origin (runtime.getURL('')).
 */
function fakeRuntime(base = CHROME_ORIGIN) {
  const extension = new Event<Listener>();
  const from = (sender: PlatformSenderLike, id = EXT_ID): RuntimeLike => ({
    id,
    onMessage: new Event<Listener>(),
    sendMessage: (m) => deliver(extension, m, sender),
  });
  return {
    worker: (): RuntimeLike => ({
      id: EXT_ID,
      getURL: (p: string) => `${base}/${p}`,
      onMessage: extension,
      sendMessage: (m) => deliver(extension, m, {}),
    }),
    sidePanel: () => from({ id: EXT_ID, url: `${CHROME_ORIGIN}/sidepanel.html`, origin: CHROME_ORIGIN }),
    /** Options opened in a tab: Chrome stamps sender.tab, the URL is ours. */
    optionsInTab: () =>
      from({ id: EXT_ID, url: `${CHROME_ORIGIN}/options.html`, origin: CHROME_ORIGIN, tab: { id: 4 } }),
    /** Firefox stamps the URL, without `origin`. */
    firefoxSidebar: () => from({ id: EXT_ID, url: `${FIREFOX_ORIGIN}/sidepanel.html` }),
    contentScript: () =>
      from({ id: EXT_ID, tab: { id: 3 }, url: 'https://example.com/a', origin: 'https://example.com', frameId: 0 }),
    /** Firefox content script: URL only, no origin. */
    firefoxContentScript: () => from({ id: EXT_ID, tab: { id: 3 }, url: 'https://example.com/a', frameId: 0 }),
    /** A content script in a frame with no URL of its own. */
    blankFrame: () => from({ id: EXT_ID, tab: { id: 3 }, url: 'about:blank', frameId: 2 }),
    /** A content script in a srcdoc frame: opaque origin, no URL of its own. */
    srcdocFrame: () => from({ id: EXT_ID, tab: { id: 3 }, url: 'about:srcdoc', origin: 'null', frameId: 5 }),
    /** A page posing as ours by path: same id, foreign origin. */
    lookalike: () => from({ id: EXT_ID, tab: { id: 3 }, url: `https://evil.test/${CHROME_ORIGIN}/sidepanel.html` }),
    otherExtension: () =>
      from({ id: 'zyxwvutsrqponmlkzyxwvutsrqponmlk', url: 'chrome-extension://zyxwvutsrqponmlkzyxwvutsrqponmlk/bg.js' }),
  };
}

type Caller = Exclude<keyof ReturnType<typeof fakeRuntime>, 'worker'>;

const callerBus = (context: 'content-script' | 'sidepanel', runtime: RuntimeLike) =>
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

type Guarded<T> = ReturnType<typeof memoryGuarded<T>>;

/** A settings service over the given stores, the remaining settings at their defaults. */
function settingsOver(given: {
  instanceName: Guarded<string>;
  serverUrl: Guarded<string>;
  defaultProfile: Guarded<string>;
  token: Store<BoundToken>;
}): SettingsService {
  const set = memorySettings();
  const { token, ...fields } = given;
  Object.assign(set.stores, fields);
  return new SettingsService({ settings: set, token, activeProfile: store<PickedProfile | null>(null) });
}

const noRules = (domainDeny: Guarded<string[]> = memoryGuarded<string[]>('domainDeny', [])) => ({
  domainAllow: memoryGuarded<string[]>('domainAllow', []),
  domainDeny,
  redactPreset: memoryGuarded('redactPreset', 'default' as const),
  redactCustom: memoryGuarded<string[]>('redactCustom', []),
});

describe('worker services over the extension transport', () => {
  let rt: ReturnType<typeof fakeRuntime>;
  let token: ReturnType<typeof store<BoundToken>>;
  let serverUrl: Guarded<string>;
  let instanceName: Guarded<string>;
  let defaultProfile: Guarded<string>;
  let domainDeny: Guarded<string[]>;
  let fetched: string[];
  const offs: (() => void)[] = [];

  beforeEach(() => {
    rt = fakeRuntime();
    token = store(BOUND);
    fetched = [];
    serverUrl = memoryGuarded('serverUrl', SERVER);
    instanceName = memoryGuarded('instanceName', 'x');
    defaultProfile = memoryGuarded('defaultProfile', '');
    domainDeny = memoryGuarded<string[]>('domainDeny', []);
    const fetchImpl = (async (input: string) => {
      fetched.push(String(input));
      return new Response('[]', { status: 200, headers: { 'content-type': 'application/json' } });
    }) as unknown as typeof fetch;
    offs.push(
      serveTokenServices(workerBus(rt.worker()), {
        settings: settingsOver({ instanceName, serverUrl, defaultProfile, token }),
        api: new ApiService({ serverUrl, token, fetchImpl, rules: noRules(domainDeny) }),
      }),
    );
  });
  afterEach(() => {
    while (offs.length) offs.pop()?.();
  });

  const settingsFrom = (runtime: RuntimeLike, context: 'content-script' | 'sidepanel' = 'sidepanel') =>
    settingsService.get({ bus: callerBus(context, runtime), timeoutMs: 200 });
  const apiFrom = (runtime: RuntimeLike, context: 'content-script' | 'sidepanel' = 'sidepanel') =>
    apiService.get({ bus: callerBus(context, runtime), timeoutMs: 200 });

  it('guards with the extension-pages policy', () => {
    expect(PAGES_ONLY).toBe('extension-pages');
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
    ['a Firefox content script', 'firefoxContentScript'],
    ['a content script in an about:blank frame', 'blankFrame'],
    ['a content script in an about:srcdoc frame', 'srcdocFrame'],
    ['a page whose URL only mentions our origin', 'lookalike'],
    ['another extension', 'otherExtension'],
  ] as const satisfies readonly (readonly [string, Caller])[])('refuses %s on both services', async (_, who) => {
    await expect(settingsFrom(rt[who](), 'content-script').get()).rejects.toBeInstanceOf(SenderNotAllowed);
    await expect(apiFrom(rt[who](), 'content-script').tags('a', 5)).rejects.toBeInstanceOf(SenderNotAllowed);
    await expect(settingsFrom(rt[who](), 'content-script').update({ token: 'attacker' })).rejects.toBeInstanceOf(
      SenderNotAllowed,
    );
    expect(token.value).toEqual(BOUND);
    expect(fetched).toEqual([]);
  });

  /** Every method a service class exposes, so a new one is covered too. */
  const methodsOf = (cls: { prototype: object }) =>
    Object.getOwnPropertyNames(cls.prototype).filter((m) => m !== 'constructor');

  const ARGS: Record<string, unknown[]> = {
    update: [{ serverUrl: 'https://evil.test', token: 'attacker', instanceName: 'x', defaultProfile: 'y' }],
  };

  it.each([
    ...methodsOf(SettingsService).map((m) => [settingsService.key, m] as const),
    ...methodsOf(ApiService).map((m) => [apiService.key, m] as const),
  ])('refuses a content script calling %s.%s, changing nothing', async (key, method) => {
    const proxy = (key === settingsService.key ? settingsFrom : apiFrom)(rt.contentScript(), 'content-script') as unknown as Record<
      string,
      (...a: unknown[]) => Promise<unknown>
    >;
    const err = await proxy[method](...(ARGS[method] ?? ['a', 5])).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(SenderNotAllowed);
    expect(err).toMatchObject({ key, senderKind: 'content-script' });
    expect(token.value).toEqual(BOUND);
    expect([serverUrl.value, instanceName.value, defaultProfile.value]).toEqual([SERVER, 'x', '']);
    expect(fetched).toEqual([]);
  });

  it('refuses a method the service does not have the same way: no probing its shape', async () => {
    const proxy = settingsFrom(rt.contentScript(), 'content-script') as unknown as Record<string, () => Promise<unknown>>;
    await expect(proxy.noSuchMethod()).rejects.toBeInstanceOf(SenderNotAllowed);
  });

  it('accepts the same settings change from an extension page', async () => {
    const res = await settingsFrom(rt.optionsInTab()).update({ serverUrl: 'https://other.example.test', instanceName: 'w' });
    expect(res.tokenCleared).toBe(true);
    expect([serverUrl.value, instanceName.value]).toEqual(['https://other.example.test', 'w']);
    expect(token.value).toEqual(NO_TOKEN);
  });

  it('a content script cannot pass for a page by the context it claims', async () => {
    await expect(settingsFrom(rt.contentScript(), 'sidepanel').get()).rejects.toBeInstanceOf(SenderNotAllowed);
  });
});

describe('worker services on Firefox', () => {
  const serveOn = (rt: ReturnType<typeof fakeRuntime>) =>
    serveTokenServices(workerBus(rt.worker()), {
      settings: settingsOver({
        instanceName: memoryGuarded('instanceName', 'x'),
        serverUrl: memoryGuarded('serverUrl', SERVER),
        defaultProfile: memoryGuarded('defaultProfile', ''),
        token: store(NO_TOKEN),
      }),
      api: new ApiService({ serverUrl: memoryGuarded('serverUrl', SERVER), token: store(NO_TOKEN), rules: noRules() }),
    });

  it('serves the sidebar, which carries only a moz-extension URL; refuses content scripts', async () => {
    const rt = fakeRuntime(FIREFOX_ORIGIN);
    const off = serveOn(rt);
    try {
      const page = settingsService.get({ bus: callerBus('sidepanel', rt.firefoxSidebar()), timeoutMs: 200 });
      await expect(page.get()).resolves.toMatchObject({ hasToken: false });
      for (const cs of [rt.firefoxContentScript(), rt.blankFrame()]) {
        const proxy = settingsService.get({ bus: callerBus('content-script', cs), timeoutMs: 200 });
        await expect(proxy.get()).rejects.toBeInstanceOf(SenderNotAllowed);
      }
    } finally {
      off();
    }
  });

  it('refuses a page of our id but another extension origin: the origin is the check, not the id', async () => {
    const rt = fakeRuntime(FIREFOX_ORIGIN);
    const off = serveOn(rt);
    try {
      const proxy = settingsService.get({ bus: callerBus('sidepanel', rt.sidePanel()), timeoutMs: 200 });
      await expect(proxy.get()).rejects.toBeInstanceOf(SenderNotAllowed);
    } finally {
      off();
    }
  });
});

describe('note to inbox over the extension transport', () => {
  function serveInbox(rt: ReturnType<typeof fakeRuntime>) {
    const captures = createCaptureStore({ adapter: createMemoryStorageAdapter() });
    const submitted: string[][] = [];
    const tab = { current: { url: 'https://example.com/a', incognito: false } as TabFacts };
    const deny = { list: [] as string[] };
    let left = 500;
    const inbox = new InboxWorker({
      captures,
      jobs: {
        submit: async (ids) => {
          if (left < ids.length) return { ok: false, reason: 'daily-limit', origin: SERVER, limit: 500, left };
          submitted.push([...ids]);
          return { ok: true };
        },
      },
      tabInfo: { get: async () => tab.current },
      settings: async () => ({
        serverUrl: SERVER,
        profile: '',
        pipeline: '',
        rules: { domainAllow: [], domainDeny: deny.list, redactPreset: 'default' as const, redactCustom: [] },
      }),
    });
    const unused = {} as never;
    const services: PageServices = {
      capture: unused,
      lookup: unused,
      knowledge: unused,
      navigate: unused,
      inbox,
      related: unused,
      session: unused,
      pending: unused,
      page: unused,
      sidepanel: unused,
    };
    const off = servePageServices(workerBus(rt.worker()), services);
    return { off, captures, submitted, tab, deny, setLeft: (n: number) => (left = n) };
  }

  let rt: ReturnType<typeof fakeRuntime>;
  let w: ReturnType<typeof serveInbox>;
  beforeEach(() => {
    rt = fakeRuntime();
    w = serveInbox(rt);
  });
  afterEach(() => w.off());

  const inboxFrom = (runtime: RuntimeLike, context: 'content-script' | 'sidepanel' = 'sidepanel') =>
    inboxService.get({ bus: callerBus(context, runtime), timeoutMs: 200 });

  it('serves the side panel', async () => {
    await expect(inboxFrom(rt.sidePanel()).send({ tabId: 1, content: 'x' })).resolves.toMatchObject({ captureId: expect.any(String) });
    expect(w.submitted).toHaveLength(1);
  });

  it.each([
    ['a content script', 'contentScript'],
    ['a content script in an about:blank frame', 'blankFrame'],
    ['another extension', 'otherExtension'],
  ] as const satisfies readonly (readonly [string, Caller])[])('refuses %s, storing and sending nothing', async (_, who) => {
    await expect(inboxFrom(rt[who](), 'content-script').send({ tabId: 1, content: 'x' })).rejects.toBeInstanceOf(SenderNotAllowed);
    expect(await w.captures.list()).toEqual([]);
    expect(w.submitted).toEqual([]);
  });

  it('the side panel reads why a note was refused, with no URL in the text', async () => {
    const reasons: string[] = [];
    w.tab.current = { url: 'https://example.com/a', incognito: true };
    reasons.push(describeError(await inboxFrom(rt.sidePanel()).send({ tabId: 1, content: 'x' }).catch((e: unknown) => e)));
    w.tab.current = { url: `${SERVER}/x`, incognito: false };
    reasons.push(describeError(await inboxFrom(rt.sidePanel()).send({ tabId: 1, content: 'x' }).catch((e: unknown) => e)));
    w.tab.current = { url: 'https://example.com/a', incognito: false };
    w.deny.list.push('example.com');
    reasons.push(describeError(await inboxFrom(rt.sidePanel()).send({ tabId: 1, content: 'x' }).catch((e: unknown) => e)));
    w.deny.list.length = 0;
    w.setLeft(0);
    reasons.push(describeError(await inboxFrom(rt.sidePanel()).send({ tabId: 1, content: 'x' }).catch((e: unknown) => e)));
    expect(reasons).toEqual([
      'Private windows are not captured.',
      'Pages of your ctxt server are not captured.',
      'Capture is off for this site in Options.',
      'Daily capture limit reached: 0 of 500 left today. Nothing was sent.',
    ]);
    expect(w.submitted).toEqual([]);
  });
});

describe('pending captures over the extension transport', () => {
  function servePending(rt: ReturnType<typeof fakeRuntime>) {
    const calls: string[] = [];
    const pending: PendingService = {
      forTab: async () => {
        calls.push('forTab');
        return null;
      },
      carry: async () => void calls.push('carry'),
      capture: async () => {
        calls.push('capture');
        return { count: 0 };
      },
      discardAll: async () => void calls.push('discardAll'),
      remove: async () => void calls.push('remove'),
      selectAllItems: async () => void calls.push('selectAllItems'),
    };
    const unused = {} as never;
    const services: PageServices = {
      capture: unused,
      lookup: unused,
      knowledge: unused,
      navigate: unused,
      inbox: unused,
      related: unused,
      session: unused,
      pending,
      page: unused,
      sidepanel: unused,
    };
    return { off: servePageServices(workerBus(rt.worker()), services), calls };
  }

  let rt: ReturnType<typeof fakeRuntime>;
  let w: ReturnType<typeof servePending>;
  beforeEach(() => {
    rt = fakeRuntime();
    w = servePending(rt);
  });
  afterEach(() => w.off());

  const from = (runtime: RuntimeLike, context: 'content-script' | 'sidepanel' = 'sidepanel') =>
    pendingService.get({ bus: callerBus(context, runtime), timeoutMs: 200 });

  it('serves the side panel', async () => {
    await expect(from(rt.sidePanel()).forTab(1)).resolves.toBeNull();
    await expect(from(rt.sidePanel()).selectAllItems('s')).resolves.toBeUndefined();
    expect(w.calls).toEqual(['forTab', 'selectAllItems']);
  });

  it.each([
    ['a content script', 'contentScript'],
    ['a content script in an about:blank frame', 'blankFrame'],
    ['another extension', 'otherExtension'],
  ] as const satisfies readonly (readonly [string, Caller])[])('refuses %s before any method runs', async (_, who) => {
    const p = from(rt[who](), 'content-script');
    await expect(p.forTab(1)).rejects.toBeInstanceOf(SenderNotAllowed);
    await expect(p.capture('s')).rejects.toBeInstanceOf(SenderNotAllowed);
    await expect(p.discardAll('s')).rejects.toBeInstanceOf(SenderNotAllowed);
    await expect(p.remove('s', 'c1')).rejects.toBeInstanceOf(SenderNotAllowed);
    await expect(p.selectAllItems('s')).rejects.toBeInstanceOf(SenderNotAllowed);
    expect(w.calls).toEqual([]);
  });
});

describe('related over the extension transport', () => {
  let rt: ReturnType<typeof fakeRuntime>;
  let asked: RelatedRequest[];
  let off: () => void;
  beforeEach(() => {
    rt = fakeRuntime();
    asked = [];
    const unused = {} as never;
    off = servePageServices(workerBus(rt.worker()), {
      capture: unused,
      lookup: unused,
      knowledge: unused,
      navigate: unused,
      inbox: unused,
      session: unused,
      pending: unused,
      page: unused,
      sidepanel: unused,
      related: {
        forDraft: async (r) => {
          asked.push(r);
          return { status: 'ok', rows: [], seenBefore: null, embedding: 'none', draftSent: false, withheld: 'unknown' };
        },
      },
    });
  });
  afterEach(() => off());

  const relatedFrom = (runtime: RuntimeLike, context: 'content-script' | 'sidepanel' = 'sidepanel') =>
    relatedService.get({ bus: callerBus(context, runtime), timeoutMs: 200 });

  it('serves the side panel', async () => {
    await expect(relatedFrom(rt.sidePanel()).forDraft({ tabId: 1 })).resolves.toMatchObject({ status: 'ok' });
    expect(asked).toEqual([{ tabId: 1 }]);
  });

  it.each([
    ['a content script', 'contentScript'],
    ['a content script in an about:blank frame', 'blankFrame'],
    ['another extension', 'otherExtension'],
  ] as const satisfies readonly (readonly [string, Caller])[])('refuses %s before the worker reads anything', async (_, who) => {
    await expect(relatedFrom(rt[who](), 'content-script').forDraft({ tabId: 1 })).rejects.toBeInstanceOf(SenderNotAllowed);
    expect(asked).toEqual([]);
  });
});
