/**
 * @jest-environment node
 */
/**
 * The worker as the browser starts it: the real entrypoint, Exo messaging
 * and storage, over a fake `chrome` whose storage areas record every call.
 * The token lands in the worker's own database ctxt-secrets only, never in
 * a storage area, and nothing (app code or Exo) widens an area with
 * setAccessLevel: the session area's default, closed to content scripts, is
 * the boundary for what stays there. The Firefox shape exposes the areas,
 * without setAccessLevel, under `browser` only; `chrome` is a distinct object
 * whose storage is a trap, so the storage rules hold through Exo's `browser`
 * seam and any read of `chrome.storage` fails the test. App code calls
 * `chrome` for everything else.
 */
import { SenderNotAllowed, defineMessages } from '@exo/messaging';
import type { PlatformSenderLike } from '@exo/messaging';
import type { MessageBus, StorageAdapter } from '@exo/types';
import { createChromeStorageAdapter, persisted } from '@exo/storage';
import { settingsService } from '../services/settings';
import { apiService } from '../services/api';
import { captureService } from '../services/contracts';
import { pendingService } from '../services/pending';
import { pageCaptureService } from '../services/page-capture';
import { sessionService } from '../services/session';
import { relatedService } from '../assist/related';
import { suggestService } from '../assist/suggest';
import { EVENT_STREAM_PORT } from './ports';
import {
  BASE,
  EXT_ID,
  Event,
  FIREFOX_BASE,
  fakeChrome,
  startInstalledWorker,
  startWorker,
  stopWorker,
} from './testing/fake-chrome';

const mockTarget = { browser: 'chrome', manifestVersion: 3 };
jest.mock('@exo/cli/env', () => ({
  target: mockTarget,
  mode: 'development',
  env: { EXO_PUBLIC_CTXT_SERVER_URL: 'http://localhost:8080' },
}));

// No IndexedDB on Node: every database goes to memory. A database is what
// is on disk: it outlives worker starts, reloads and browser restarts within
// a test. Every write is recorded, in order, and a test may make one fail.
jest.mock('@exo/storage', () => {
  const actual = jest.requireActual<typeof import('@exo/storage')>('@exo/storage');
  const { createMemoryStorageAdapter } = jest.requireActual<typeof import('@exo/testing')>('@exo/testing');
  return {
    ...actual,
    // One store per database name, kept across worker starts within a test.
    createIndexedDbAdapter: ({ database }: { database: string }) => {
      if (!mockDbs.has(database)) {
        const mem = createMemoryStorageAdapter();
        mockDbs.set(database, {
          ...mem,
          get: mem.get.bind(mem),
          remove: mem.remove.bind(mem),
          clear: mem.clear.bind(mem),
          watch: mem.watch.bind(mem),
          async set<T>(key: string, value: T) {
            if (mockFailWrite(database, key)) throw new Error(`${database}: ${key}: write failed`);
            mockWrites.push({ database, key, value: JSON.parse(JSON.stringify(value)) as unknown });
            return mem.set(key, value);
          },
        });
      }
      return mockDbs.get(database)!;
    },
  };
});
const mockDbs = new Map<string, StorageAdapter>();
const mockWrites: Array<{ database: string; key: string; value: unknown }> = [];
let mockFailWrite: (database: string, key: string) => boolean = () => false;

const TOKEN = 'test-token';

let fake: ReturnType<typeof fakeChrome>;

// No live server: every request the worker makes lands here. The event
// stream (a page port opens it) is answered never, so no reconnect timers are
// left behind. Any other request fails as if the network were down, unless a
// test sets `serverAnswer` to answer a path.
const streams: Array<{ url: string; signal: AbortSignal; auth?: string }> = [];
const realFetch = globalThis.fetch;
let serverAnswer: (path: string) => unknown = () => {
  throw new TypeError('fetch failed (no network in tests)');
};
const fetched: string[] = [];
/** The Authorization header of every request but the event stream. */
const authSent: Array<string | undefined> = [];
/** Every request but the event stream, as sent: method, path with query, JSON body. */
const sent: Array<{ method: string; url: string; body?: Record<string, unknown> }> = [];

beforeEach(async () => {
  streams.length = 0;
  fetched.length = 0;
  authSent.length = 0;
  sent.length = 0;
  globalThis.fetch = (async (url: string | URL, init?: RequestInit) => {
    const path = new URL(String(url)).pathname;
    if (path.endsWith('/api/v1/events')) {
      streams.push({
        url: String(url),
        signal: init?.signal as AbortSignal,
        auth: (init?.headers as Record<string, string> | undefined)?.Authorization,
      });
      return new Promise<Response>(() => undefined);
    }
    fetched.push(path);
    authSent.push((init?.headers as Record<string, string> | undefined)?.Authorization);
    const u = new URL(String(url));
    sent.push({
      method: init?.method ?? 'GET',
      url: u.pathname + u.search,
      ...(init?.body ? { body: JSON.parse(String(init.body)) as Record<string, unknown> } : {}),
    });
    const text = JSON.stringify(serverAnswer(path));
    return { status: 200, ok: true, text: async () => text } as Response;
  }) as typeof fetch;
  fake = fakeChrome();
  (globalThis as { chrome?: unknown }).chrome = fake.chrome;
  mockDbs.clear();
  mockWrites.length = 0;
  mockFailWrite = () => false;
  await startInstalledWorker(fake.chrome);
});

afterEach(() => {
  delete (globalThis as { chrome?: unknown }).chrome;
  globalThis.fetch = realFetch;
  serverAnswer = () => {
    throw new TypeError('fetch failed (no network in tests)');
  };
});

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

/** The token record as it is on disk, in the worker's own database. */
const tokenOnDisk = () => mockDbs.get('ctxt-secrets')?.get('state:apiToken');

/** Every write to a browser storage area from now on, as JSON. */
function recordAreaWrites(): string[] {
  const writes: string[] = [];
  for (const a of ['local', 'session', 'sync'] as const) {
    const area = fake.storage[a];
    const set = area.set.bind(area);
    area.set = async (items: Record<string, unknown>) => {
      writes.push(`${a}: ${JSON.stringify(items)}`);
      return set(items);
    };
  }
  return writes;
}

const drain = async () => {
  for (let i = 0; i < 50; i++) await new Promise((r) => setTimeout(r, 0));
};

/**
 * The worker ends and starts again as the browser does it. The extension's
 * databases stay. `storage.session` stays only across a worker restart:
 * reload, update, disable and enable, and a browser restart empty it.
 */
async function restart(how: 'worker' | 'reload' | 'update' | 'disable-enable' | 'browser'): Promise<void> {
  stopWorker(fake.chrome);
  if (how === 'browser') {
    fake = fakeChrome();
    (globalThis as { chrome?: unknown }).chrome = fake.chrome;
  } else if (how !== 'worker') {
    fake.storage.session.data.clear();
  }
  await startWorker();
  if (how === 'update') fake.chrome.runtime.onInstalled.fire({ reason: 'update' });
  await drain();
}

describe('worker start', () => {
  it('widens no storage area', () => {
    expect(setAccessLevelCalls()).toEqual([]);
  });

  it("keeps a saved token in the worker's own database ctxt-secrets only, bound to its server", async () => {
    const areaWrites = recordAreaWrites();
    const page = optionsPage();
    const res = await page.update({ serverUrl: 'http://127.0.0.1:8080', token: TOKEN });
    expect(res.settings.hasToken).toBe(true);
    expect(JSON.stringify(res)).not.toContain(TOKEN);

    expect(await tokenOnDisk()).toEqual({ origin: 'http://127.0.0.1:8080', token: TOKEN });
    expect(mockWrites.filter((w) => JSON.stringify(w.value).includes(TOKEN)).map((w) => [w.database, w.key])).toEqual([
      ['ctxt-secrets', 'state:apiToken'],
    ]);
    expect(areaWrites.filter((w) => w.includes(TOKEN))).toEqual([]);
    for (const a of ['local', 'session', 'sync'] as const) {
      expect(JSON.stringify([...fake.storage[a].data])).not.toContain(TOKEN);
    }
    expect(setAccessLevelCalls()).toEqual([]);
  });

  it('the settings database never holds the token, so settings reads, repairs and change notices never carry it', async () => {
    await optionsPage().update({ serverUrl: 'http://127.0.0.1:8080', token: TOKEN });
    await optionsPage().update({ defaultProfile: 'work' });
    const settingsWrites = mockWrites.filter((w) => w.database === 'ctxt-settings');
    expect(settingsWrites.length).toBeGreaterThan(0);
    expect(settingsWrites.filter((w) => JSON.stringify(w).includes(TOKEN) || w.key.includes('apiToken'))).toEqual([]);
  });

  it.each(['worker', 'reload', 'update', 'disable-enable', 'browser'] as const)(
    'the token and the server survive: %s',
    async (how) => {
      await optionsPage().update({ serverUrl: 'http://127.0.0.1:8080', token: TOKEN });
      await restart(how);
      const view = await optionsPage().get();
      expect(view).toMatchObject({ hasToken: true, serverUrl: { status: 'ok', value: 'http://127.0.0.1:8080' } });
      expect(await tokenOnDisk()).toEqual({ origin: 'http://127.0.0.1:8080', token: TOKEN });
      expect(JSON.stringify([...fake.storage.session.data])).not.toContain(TOKEN);
    },
  );

  it('the restarted worker sends the kept token', async () => {
    await optionsPage().update({ serverUrl: 'http://127.0.0.1:8080', token: TOKEN });
    await restart('browser');
    serverAnswer = (path) => (path === '/api/v1/whoami' ? { principal: 'owner' } : {});
    const card = pageCaptureService.get({ bus: busFrom(CONTENT_SCRIPT, 'content-script'), timeoutMs: 2_000 });
    await expect(card.defaults()).resolves.toMatchObject({ owner: true });
    expect(fetched).toEqual(['/api/v1/whoami']);
    expect(authSent).toEqual([`Bearer ${TOKEN}`]);
  });

  it('a wiped database reads as no token', async () => {
    await optionsPage().update({ serverUrl: 'http://127.0.0.1:8080', token: TOKEN });
    mockDbs.delete('ctxt-secrets');
    await restart('browser');
    await expect(optionsPage().get()).resolves.toMatchObject({ hasToken: false });
  });

  it('Forget token: the settings write with an empty token clears it on disk; the reply carries no token', async () => {
    await optionsPage().update({ serverUrl: 'http://127.0.0.1:8080', token: TOKEN });
    const res = await optionsPage().update({ token: '' });
    expect(res.settings.hasToken).toBe(false);
    expect(JSON.stringify(res)).not.toContain(TOKEN);
    expect(await tokenOnDisk()).toEqual({ origin: '', token: '' });
    await restart('browser');
    await expect(optionsPage().get()).resolves.toMatchObject({ hasToken: false });
  });

  it('Forget token is refused to a content script: the token stays', async () => {
    await optionsPage().update({ serverUrl: 'http://127.0.0.1:8080', token: TOKEN });
    const cs = settingsService.get({ bus: busFrom(CONTENT_SCRIPT, 'content-script'), timeoutMs: 500 });
    await expect(cs.update({ token: '' })).rejects.toBeInstanceOf(SenderNotAllowed);
    expect(await tokenOnDisk()).toEqual({ origin: 'http://127.0.0.1:8080', token: TOKEN });
    await expect(optionsPage().get()).resolves.toMatchObject({ hasToken: true });
  });

  it('clears the token when the server changes', async () => {
    const page = optionsPage();
    await page.update({ serverUrl: 'http://127.0.0.1:8080', token: TOKEN });
    const res = await page.update({ serverUrl: 'https://other.example.test' });
    expect(res).toMatchObject({ tokenCleared: true, settings: { hasToken: false } });
    expect(await tokenOnDisk()).toEqual({ origin: '', token: '' });
  });

  it('on a server change the token is cleared before the server is written, then a token entered with it is saved', async () => {
    await optionsPage().update({ serverUrl: 'http://127.0.0.1:8080', token: TOKEN });
    mockWrites.length = 0;
    await optionsPage().update({ serverUrl: 'https://other.example.test', token: 'new-token' });
    const order = mockWrites
      .filter((w) => w.key === 'state:apiToken' || w.key === 'state:serverUrl')
      .map((w) => [w.database, w.key, w.value]);
    expect(order).toEqual([
      ['ctxt-secrets', 'state:apiToken', { origin: '', token: '' }],
      ['ctxt-settings', 'state:serverUrl', 'https://other.example.test'],
      ['ctxt-secrets', 'state:apiToken', { origin: 'https://other.example.test', token: 'new-token' }],
    ]);
    expect(await tokenOnDisk()).toEqual({ origin: 'https://other.example.test', token: 'new-token' });
  });

  it('a server write that fails after the clear leaves no token on disk, never the old token beside a new server', async () => {
    await optionsPage().update({ serverUrl: 'http://127.0.0.1:8080', token: TOKEN });
    mockFailWrite = (database, key) => database === 'ctxt-settings' && key === 'state:serverUrl';
    await expect(optionsPage().update({ serverUrl: 'https://other.example.test' })).rejects.toThrow();
    mockFailWrite = () => false;
    expect(await tokenOnDisk()).toEqual({ origin: '', token: '' });
    // A worker started over what is on disk: the old server, and no token.
    await restart('browser');
    await expect(optionsPage().get()).resolves.toMatchObject({
      hasToken: false,
      serverUrl: { status: 'ok', value: 'http://127.0.0.1:8080' },
    });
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
    expect(await tokenOnDisk()).toBeUndefined();
  });

  it('refuses a content script on the suggest service: a page cannot ask about any tab', async () => {
    const suggest = suggestService.get({ bus: busFrom(CONTENT_SCRIPT, 'content-script'), timeoutMs: 500 });
    await expect(suggest.draft({ tabId: 3 })).rejects.toBeInstanceOf(SenderNotAllowed);
    await expect(suggest.prefix({ tabId: 3, sigil: '#', query: 'go' })).rejects.toBeInstanceOf(SenderNotAllowed);
    expect(fake.chrome.tabs.get).not.toHaveBeenCalled();
  });

  it('serves the suggest service to an extension page', async () => {
    const suggest = suggestService.get({ bus: busFrom(OPTIONS_PAGE, 'options'), timeoutMs: 500 });
    // Answered by the worker itself: an empty token is never sent.
    await expect(suggest.prefix({ tabId: 3, sigil: '#', query: '' })).resolves.toBeNull();
  });
});

describe('worker start: one embedder kind for suggest and related (ADR-092 rule 18)', () => {
  const page = () => ({
    suggest: suggestService.get({ bus: busFrom(OPTIONS_PAGE, 'options'), timeoutMs: 2_000 }),
    related: relatedService.get({ bus: busFrom(OPTIONS_PAGE, 'options'), timeoutMs: 2_000 }),
  });
  const DRAFT = { tabId: 3, content: 'my typed note' };
  let kind = 'hosted';

  beforeEach(async () => {
    kind = 'hosted';
    serverAnswer = (path) =>
      path === '/api/v1/related'
        ? { data: [], seen_before: null, embedding: kind }
        : path.startsWith('/api/v1/suggest/')
          ? { data: [], model: 'none', embedding: kind }
          : {};
    fake.chrome.tabs.get.mockResolvedValue({ id: 3, url: 'https://example.com/a', title: 'A post', incognito: false } as never);
    await optionsPage().update({ serverUrl: 'http://127.0.0.1:8080', token: TOKEN, lookupsEnabled: true });
  });

  it('a suggest GET naming hosted: related sends no title and no typed text, and asks no kind probe', async () => {
    const { suggest, related } = page();
    await suggest.prefix({ tabId: 3, sigil: '#', query: 'go' });
    sent.length = 0;
    await expect(related.forDraft(DRAFT)).resolves.toMatchObject({ status: 'ok', draftSent: false, withheld: 'hosted' });
    expect(sent).toEqual([
      { method: 'POST', url: '/api/v1/related', body: { url: 'https://example.com/a', limit: 5, no_hosted_embedding: true } },
    ]);
  });

  it('a suggest POST naming local: related sends the title and typed text; a later GET naming hosted stops them', async () => {
    const { suggest, related } = page();
    kind = 'local';
    await suggest.draft({ tabId: 3 });
    sent.length = 0;
    await expect(related.forDraft(DRAFT)).resolves.toMatchObject({ status: 'ok', draftSent: true });
    expect(sent).toEqual([
      {
        method: 'POST',
        url: '/api/v1/related',
        body: { url: 'https://example.com/a', title: 'A post', content: 'my typed note', limit: 5, no_hosted_embedding: true },
      },
    ]);
    kind = 'hosted';
    await suggest.prefix({ tabId: 3, sigil: '@', query: 'ada' });
    sent.length = 0;
    await expect(related.forDraft(DRAFT)).resolves.toMatchObject({ draftSent: false, withheld: 'hosted' });
    expect(sent[0].body).toEqual({ url: 'https://example.com/a', limit: 5, no_hosted_embedding: true });
  });

  it('the kind related learned is the one the suggest answers show', async () => {
    const { suggest, related } = page();
    // The probe and the related answer say local; a suggest answer silent on the kind shows it.
    kind = 'local';
    await related.forDraft(DRAFT);
    serverAnswer = () => ({ data: [], model: 'none' });
    await expect(suggest.prefix({ tabId: 3, sigil: '#', query: 'go' })).resolves.toMatchObject({
      backends: { model: 'none', embedding: 'local' },
    });
  });
});

describe('worker start: the in-page card', () => {
  const DRAFT = { selection: 'a quote', title: 'A', stance: 'agree' as const, note: 'mine' };

  it('stages a selection for a content script, in its own tab, and sends nothing', async () => {
    const card = pageCaptureService.get({ bus: busFrom(CONTENT_SCRIPT, 'content-script'), timeoutMs: 500 });
    const { captureId } = await card.stageSelection(DRAFT);
    expect(captureId).toEqual(expect.any(String));
    expect(fake.chrome.tabs.get).toHaveBeenCalledWith(3);
    const list = await captureService.get({ bus: busFrom(OPTIONS_PAGE, 'options'), timeoutMs: 500 }).list();
    expect(list).toEqual([
      expect.objectContaining({ id: captureId, kind: 'selection', state: 'pending', stance: 'agree', url: 'https://example.com/a' }),
    ]);
  });

  it("card stages join the page visit's sitting; the sidebar lists them pending; nothing is sent", async () => {
    const card = pageCaptureService.get({ bus: busFrom(CONTENT_SCRIPT, 'content-script'), timeoutMs: 500 });
    const a = (await card.stageSelection(DRAFT)).captureId;
    const b = (await card.stageSelection({ ...DRAFT, selection: 'another quote' })).captureId;
    const sidebar = pendingService.get({ bus: busFrom(OPTIONS_PAGE, 'options'), timeoutMs: 500 });
    const view = await sidebar.forTab(3);
    expect(view?.captures.map((c) => c.id)).toEqual([a, b]);
    const list = await captureService.get({ bus: busFrom(OPTIONS_PAGE, 'options'), timeoutMs: 500 }).list();
    expect(new Set(list.map((c) => c.sittingId))).toEqual(new Set([view!.sittingId]));
    expect(fetched).toEqual([]);
    // The tab goes elsewhere: the visit ends; its pending captures are kept for a return.
    fake.chrome.tabs.get.mockResolvedValue({ id: 3, url: 'https://example.com/elsewhere', incognito: false });
    fake.chrome.tabs.onUpdated.fire(3, { url: 'https://example.com/elsewhere' }, { id: 3, url: 'https://example.com/elsewhere' });
    await new Promise((r) => setTimeout(r, 20));
    expect(await sidebar.forTab(3)).toBeNull();
    fake.chrome.tabs.get.mockResolvedValue({ id: 3, url: 'https://example.com/a', incognito: false });
    expect((await sidebar.forTab(3))?.captures).toHaveLength(2);
  });

  it("Whole page holds the page's ingest preview in its tab, includable; include anyway reads the block; Discard all takes it off; nothing is sent", async () => {
    // The tab's content script: the readable page for an extract, and the preview it is asked to show.
    const asked: Array<{ type: string; data: unknown }> = [];
    fake.chrome.tabs.sendMessage.mockImplementation((async (_tabId: number, m: { type: string; data: unknown }) => {
      asked.push({ type: m.type, data: m.data });
      if (m.type === 'content.extract' && (m.data as { kind: string }).kind === 'element') {
        const { selector } = m.data as { selector: string };
        return { ok: true, res: { kind: 'element', url: 'https://example.com/a', title: 'A', selector, content: 'the ad' } };
      }
      if (m.type === 'content.extract') {
        return { ok: true, res: { kind: 'page', url: 'https://example.com/a', title: 'A', content: 'the article' } };
      }
      if (m.type === 'content.preview') return { ok: true, res: { shown: (m.data as { show: string }).show !== 'none' } };
      return { ok: true, res: { removed: 0 } };
    }) as never);
    const card = pageCaptureService.get({ bus: busFrom(CONTENT_SCRIPT, 'content-script'), timeoutMs: 500 });
    const { captureId } = await card.stagePage({ stance: 'agree' });
    await new Promise((r) => setTimeout(r, 20));
    const previews = () => asked.filter((x) => x.type === 'content.preview').map((x) => x.data);
    expect(previews()).toEqual([{ show: 'page', includable: true }]);
    await expect(card.include({ selector: 'div.ad-slot' })).resolves.toEqual({ captureId });
    expect(asked.filter((x) => x.type === 'content.extract').map((x) => x.data)).toEqual([
      { kind: 'page' },
      { kind: 'element', selector: 'div.ad-slot', dropped: true },
    ]);
    const sidebar = pendingService.get({ bus: busFrom(OPTIONS_PAGE, 'options'), timeoutMs: 500 });
    await sidebar.discardAll((await sidebar.forTab(3))!.sittingId);
    await new Promise((r) => setTimeout(r, 20));
    expect(previews()).toEqual([{ show: 'page', includable: true }, { show: 'none' }]);
    expect(fetched).toEqual([]);
  });

  it('answers the card its defaults: the highlight stance set in options, the owner flag, the stance style and the profile, and only that', async () => {
    const card = pageCaptureService.get({ bus: busFrom(CONTENT_SCRIPT, 'content-script'), timeoutMs: 2_000 });
    // The server cannot be reached: the worker cannot confirm the owner, so the card gets the restricted note notice.
    await expect(card.defaults()).resolves.toStrictEqual({ stance: 'neutral', owner: false, stanceStyle: 'thumbs', profile: '' });
    // A write to storage.local (a content script can make one) changes nothing.
    const local = persisted<string | null>('defaultHighlightStance', 'neutral', {
      adapter: createChromeStorageAdapter('local'),
    });
    await local.ready;
    await local.set('agree');
    await expect(card.defaults()).resolves.toStrictEqual({ stance: 'neutral', owner: false, stanceStyle: 'thumbs', profile: '' });
    // Options' side: saved through the settings service.
    await optionsPage().update({ defaultHighlightStance: 'lean-disagree' });
    await expect(card.defaults()).resolves.toStrictEqual({ stance: 'lean-disagree', owner: false, stanceStyle: 'thumbs', profile: '' });
  });

  it('answers the card the stance style saved in options; one written to storage.sync changes nothing', async () => {
    const card = pageCaptureService.get({ bus: busFrom(CONTENT_SCRIPT, 'content-script'), timeoutMs: 2_000 });
    await expect(card.defaults()).resolves.toMatchObject({ stanceStyle: 'thumbs' });
    // Where the rating preference would keep it without an adapter (a content script can write there).
    const sync = persisted<string>('exo.rating.appearance.stance', 'face', { adapter: createChromeStorageAdapter('sync') });
    await sync.ready;
    await sync.set('emoji');
    await expect(card.defaults()).resolves.toMatchObject({ stanceStyle: 'thumbs' });
    await optionsPage().update({ stanceStyle: 'swatch' });
    await expect(card.defaults()).resolves.toMatchObject({ stanceStyle: 'swatch' });
    expect((await optionsPage().get()).stanceStyle).toBe('swatch');
  });

  it("owner: true when the server says the stored token is the owner's, asked as the sidebar asks", async () => {
    serverAnswer = (path) => (path === '/api/v1/whoami' ? { principal: 'owner' } : {});
    const card = pageCaptureService.get({ bus: busFrom(CONTENT_SCRIPT, 'content-script'), timeoutMs: 2_000 });
    await expect(card.defaults()).resolves.toStrictEqual({ stance: 'neutral', owner: true, stanceStyle: 'thumbs', profile: '' });
    expect(fetched).toEqual(['/api/v1/whoami']);
    serverAnswer = (path) => (path === '/api/v1/whoami' ? { principal: 'reader-1' } : {});
    await expect(card.defaults()).resolves.toStrictEqual({ stance: 'neutral', owner: false, stanceStyle: 'thumbs', profile: '' });
  });

  it('refuses the card its defaults in an incognito tab', async () => {
    fake.chrome.tabs.get.mockResolvedValueOnce({ id: 3, url: 'https://example.com/a', incognito: true });
    const card = pageCaptureService.get({ bus: busFrom(CONTENT_SCRIPT, 'content-script'), timeoutMs: 500 });
    await expect(card.defaults()).rejects.toMatchObject({ name: 'CaptureRefused' });
  });

  it('refuses a content script on the capture service: no list, no retry, no submit', async () => {
    const capture = captureService.get({ bus: busFrom(CONTENT_SCRIPT, 'content-script'), timeoutMs: 500 });
    await expect(capture.list()).rejects.toBeInstanceOf(SenderNotAllowed);
    await expect(capture.retry('x')).rejects.toBeInstanceOf(SenderNotAllowed);
    await expect(capture.submit(['x'])).rejects.toBeInstanceOf(SenderNotAllowed);
  });

  it('refuses an incognito tab: nothing staged', async () => {
    fake.chrome.tabs.get.mockResolvedValueOnce({ id: 3, url: 'https://example.com/a', incognito: true });
    const card = pageCaptureService.get({ bus: busFrom(CONTENT_SCRIPT, 'content-script'), timeoutMs: 500 });
    await expect(card.stageSelection(DRAFT)).rejects.toMatchObject({ name: 'CaptureRefused' });
    const list = await captureService.get({ bus: busFrom(OPTIONS_PAGE, 'options'), timeoutMs: 500 }).list();
    expect(list).toEqual([]);
  });
});

const SIDE_PANEL: PlatformSenderLike = { id: EXT_ID, url: `${BASE}/sidepanel.html`, origin: BASE };
const ok = (value: string) => ({ status: 'ok', value });
const sidePanel = () => sessionService.get({ bus: busFrom(SIDE_PANEL, 'options'), timeoutMs: 500 });

describe('worker start: session', () => {
  it("keeps the panel's active profile in the session area only; a reopened panel reads it back", async () => {
    await optionsPage().update({ defaultProfile: 'work' });
    await expect(sidePanel().get()).resolves.toEqual({ activeProfile: 'work', defaultProfile: ok('work'), server: 'localhost:8080', serverOrigin: 'http://localhost:8080' });
    await expect(sidePanel().setActiveProfile('research')).resolves.toEqual({
      activeProfile: 'research',
      defaultProfile: ok('work'),
      server: 'localhost:8080',
      serverOrigin: 'http://localhost:8080',
    });
    expect(fake.storage.session.data.get('state:activeProfile')).toEqual({
      v: { slug: 'research', serverOrigin: 'http://localhost:8080' },
    });
    expect(JSON.stringify([...fake.storage.local.data])).not.toContain('research');
    // A second panel (the sidebar closed and opened again) on a fresh bus.
    await expect(sidePanel().get()).resolves.toEqual({ activeProfile: 'research', defaultProfile: ok('work'), server: 'localhost:8080', serverOrigin: 'http://localhost:8080' });
    // The options default is unchanged.
    await expect(optionsPage().get()).resolves.toMatchObject({ defaultProfile: ok('work') });
    expect(setAccessLevelCalls()).toEqual([]);
  });

  it('a server change in options drops the pick and the options default: the panel has no profile', async () => {
    await optionsPage().update({ defaultProfile: 'work' });
    await sidePanel().setActiveProfile('client-acme');
    await optionsPage().update({ serverUrl: 'https://other.example.test' });
    await expect(sidePanel().get()).resolves.toEqual({ activeProfile: null, defaultProfile: ok(''), server: 'other.example.test', serverOrigin: 'https://other.example.test' });
    expect(JSON.stringify([...fake.storage.session.data])).not.toContain('client-acme');
  });

  it('the active profile survives a worker restart', async () => {
    await sidePanel().setActiveProfile('research');
    const kept = new Map(fake.storage.session.data);
    fake = fakeChrome();
    for (const [k, v] of kept) fake.storage.session.data.set(k, v);
    (globalThis as { chrome?: unknown }).chrome = fake.chrome;
    await startWorker();
    await expect(sidePanel().get()).resolves.toMatchObject({ activeProfile: 'research' });
  });

  it('refuses a content script, reads and writes alike', async () => {
    const cs = sessionService.get({ bus: busFrom(CONTENT_SCRIPT, 'content-script'), timeoutMs: 500 });
    await expect(cs.get()).rejects.toBeInstanceOf(SenderNotAllowed);
    await expect(cs.setActiveProfile('research')).rejects.toBeInstanceOf(SenderNotAllowed);
    expect(fake.storage.session.data.has('state:activeProfile')).toBe(false);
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

  describe('event stream', () => {
    const settle = async () => {
      for (let i = 0; i < 5; i++) await new Promise((r) => setTimeout(r, 0));
    };

    it('a side panel port opens the stream on the configured server; the last disconnect closes it', async () => {
      const page = open({ id: EXT_ID, url: `${BASE}/sidepanel.html`, origin: BASE });
      await settle();
      expect(streams.map((s) => s.url)).toEqual(['http://localhost:8080/api/v1/events']);
      expect(streams[0].signal.aborted).toBe(false);
      page.onDisconnect.fire();
      expect(streams[0].signal.aborted).toBe(true);
    });

    it('a content script port opens nothing', async () => {
      open(CONTENT_SCRIPT);
      await settle();
      expect(streams).toEqual([]);
    });

    it('a token saved while a page is connected restarts the stream with it', async () => {
      open({ id: EXT_ID, url: `${BASE}/sidepanel.html`, origin: BASE });
      await settle();
      const page = settingsService.get({ bus: busFrom(OPTIONS_PAGE, 'options'), timeoutMs: 500 });
      await page.update({ serverUrl: 'http://127.0.0.1:8080', token: TOKEN });
      await settle();
      expect(streams[0].signal.aborted).toBe(true);
      expect(streams.at(-1)).toMatchObject({ url: 'http://127.0.0.1:8080/api/v1/events', auth: `Bearer ${TOKEN}` });
    });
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

  it("keeps a saved token in the worker's own database ctxt-secrets only, bound to its server", async () => {
    const page = settingsService.get({ bus: ffBus(OPTIONS, 'options'), timeoutMs: 500 });
    const res = await page.update({ serverUrl: 'http://127.0.0.1:8080', token: TOKEN });
    expect(res.settings.hasToken).toBe(true);
    expect(await tokenOnDisk()).toEqual({ origin: 'http://127.0.0.1:8080', token: TOKEN });
    expect(JSON.stringify([...ff.storage.session.data])).not.toContain(TOKEN);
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
