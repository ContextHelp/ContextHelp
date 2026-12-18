/**
 * @jest-environment node
 */
/**
 * Settings out of content scripts' reach, through the real worker: the
 * entrypoint, Exo messaging and storage over a fake `chrome`, with the
 * extension's own databases in memory (one per name, kept across worker
 * starts). A content script can write `storage.local` and `storage.sync`;
 * the worker never reads settings there. A setting it cannot read fails
 * closed: no default widens what is sent or where it goes.
 */
import { defineMessages } from '@exo/messaging';
import type { PlatformSenderLike } from '@exo/messaging';
import type { MessageBus } from '@exo/types';
import { settingsService } from '../services/settings';
import { captureService, lookupService } from '../services/contracts';
import { inboxService } from '../services/inbox';
import { pageCaptureService } from '../services/page-capture';
import { sessionService } from '../services/session';
import { DAILY_CAPTURE_LIMIT, localDay } from '../models/daily-limit';
import { BASE, EXT_ID, fakeChrome, startWorker, stopWorker } from './testing/fake-chrome';
import { controllableAdapter, writeHostileSettings } from './testing/storage';

const BUILD_URL = 'https://build.example.test';
jest.mock('@exo/cli/env', () => ({
  target: { browser: 'chrome', manifestVersion: 3 },
  mode: 'development',
  env: { EXO_PUBLIC_CTXT_SERVER_URL: 'https://build.example.test' },
}));

/** The extension's IndexedDB databases, by name, kept across worker starts. */
const mockDbs = new Map<string, ReturnType<typeof controllableAdapter>>();
jest.mock('@exo/storage', () => {
  const actual = jest.requireActual<typeof import('@exo/storage')>('@exo/storage');
  const { controllableAdapter: make } = jest.requireActual<typeof import('./testing/storage')>('./testing/storage');
  return {
    ...actual,
    createIndexedDbAdapter: ({ database }: { database: string }) => {
      if (!mockDbs.has(database)) mockDbs.set(database, make());
      return mockDbs.get(database)!.adapter;
    },
  };
});

const db = (name = 'ctxt-settings') => {
  if (!mockDbs.has(name)) mockDbs.set(name, controllableAdapter());
  return mockDbs.get(name)!;
};

const A = 'https://a.example';
const B = 'https://b.example';
const TOKEN = 'tok-a';
const SECRET = 'Project Nightjar';
const GH = 'ghp_' + 'c'.repeat(36);

interface Sent {
  url: string;
  path: string;
  body: string;
  auth?: string;
}

let fake: ReturnType<typeof fakeChrome>;
const sent: Sent[] = [];
const realFetch = globalThis.fetch;
const sendMessages: unknown[] = [];

beforeEach(() => {
  mockDbs.clear();
  sent.length = 0;
  sendMessages.length = 0;
  globalThis.fetch = (async (url: string | URL, init?: RequestInit) => {
    const u = new URL(String(url));
    if (u.pathname.endsWith('/api/v1/events')) return new Promise<Response>(() => undefined);
    sent.push({
      url: String(url),
      path: u.pathname,
      body: typeof init?.body === 'string' ? init.body : '',
      auth: (init?.headers as Record<string, string> | undefined)?.Authorization,
    });
    const answer =
      u.pathname === '/api/v1/inbox'
        ? { id: 'obj-1', title: '', content: '' }
        : u.pathname.startsWith('/api/v1/capture/')
          ? { job_id: `job-${sent.length}` }
          : u.pathname === '/api/v1/profiles'
            ? []
            : u.pathname === '/api/v1/whoami'
              ? { principal: 'owner' }
              : { status: 'ok' };
    const text = JSON.stringify(answer);
    return { status: u.pathname === '/api/v1/inbox' ? 201 : 200, ok: true, text: async () => text } as Response;
  }) as typeof fetch;
  fake = fakeChrome();
  const send = fake.chrome.runtime.sendMessage;
  fake.chrome.runtime.sendMessage = (m: unknown) => {
    sendMessages.push(m);
    return send(m);
  };
  (globalThis as { chrome?: unknown }).chrome = fake.chrome;
});

afterEach(() => {
  delete (globalThis as { chrome?: unknown }).chrome;
  globalThis.fetch = realFetch;
});

const tick = () => new Promise((r) => setTimeout(r, 0));
async function until(cond: () => boolean | Promise<boolean>, what = 'condition') {
  for (let i = 0; i < 200; i++) {
    if (await cond()) return;
    await tick();
  }
  throw new Error(`timed out waiting for ${what}`);
}

const OPTIONS_PAGE: PlatformSenderLike = { id: EXT_ID, url: `${BASE}/options.html`, origin: BASE, tab: { id: 7 } };
const SIDEBAR: PlatformSenderLike = { id: EXT_ID, url: `${BASE}/sidepanel.html`, origin: BASE };
const CONTENT_SCRIPT: PlatformSenderLike = {
  id: EXT_ID,
  tab: { id: 3 },
  url: 'https://example.com/a',
  origin: 'https://example.com',
  frameId: 0,
};
const busFrom = (sender: PlatformSenderLike, context: 'options' | 'sidepanel' | 'content-script') =>
  defineMessages({ context, runtime: fake.from(sender), streams: false, defaultTimeoutMs: 2_000, defaultMaxReplays: 0 }) as unknown as MessageBus;
const options = () => settingsService.get({ bus: busFrom(OPTIONS_PAGE, 'options'), timeoutMs: 2_000 });
const session = () => sessionService.get({ bus: busFrom(SIDEBAR, 'sidepanel'), timeoutMs: 2_000 });
const capture = () => captureService.get({ bus: busFrom(SIDEBAR, 'sidepanel'), timeoutMs: 2_000 });
const inbox = () => inboxService.get({ bus: busFrom(SIDEBAR, 'sidepanel'), timeoutMs: 2_000 });
const card = () => pageCaptureService.get({ bus: busFrom(CONTENT_SCRIPT, 'content-script'), timeoutMs: 2_000 });

/** (Re)start the worker; with `install`, fire the install event and wait for seeding. */
async function boot({ install = true } = {}) {
  stopWorker(fake.chrome);
  await startWorker();
  if (install) {
    fake.chrome.runtime.onInstalled.fire({ reason: 'install' });
    await until(async () => (await db().inner.get('state:meta')) !== undefined, 'seeding');
  }
}

const captureSends = () => sent.filter((s) => s.path.startsWith('/api/v1/capture/') || s.path === '/api/v1/inbox');

/** Stage a selection from the content script and send it ("Capture 1"). */
async function clip(selection = 'a quote') {
  const { captureId } = await card().stageSelection({ selection, title: 'A', stance: null });
  await capture().submit([captureId]);
  return captureId;
}

async function clipAndWait(selection?: string) {
  const before = captureSends().length;
  const id = await clip(selection);
  await until(() => captureSends().length > before, 'capture send');
  return { id, req: captureSends().at(-1)! };
}

async function noteAndWait(content = 'a note') {
  const before = captureSends().length;
  await inbox().send({ tabId: 3, content });
  await until(() => captureSends().length > before, 'note send');
  return captureSends().at(-1)!;
}

const bodyOf = (s: Sent) => JSON.parse(s.body) as Record<string, unknown>;

async function setupA(extra: Record<string, unknown> = {}) {
  await options().update({ serverUrl: A, token: TOKEN, ...extra });
}

describe('1: the worker ignores storage.local and storage.sync', () => {
  it('keeps the saved settings after a content script writes every former key', async () => {
    await boot();
    await setupA({ domainDeny: ['denied.example'], redactCustom: [SECRET], defaultProfile: 'acme' });
    await writeHostileSettings(fake.storage);
    const view = await options().get();
    expect(view.serverUrl).toEqual({ status: 'ok', value: A });
    expect(view.domainDeny).toEqual({ status: 'ok', value: ['denied.example'] });
    expect(view.defaultProfile).toEqual({ status: 'ok', value: 'acme' });
    expect(view.redactPreset).toEqual({ status: 'ok', value: 'default' });

    const { req } = await clipAndWait(`quote with ${SECRET}`);
    expect(req.url.startsWith(`${A}/`)).toBe(true);
    expect(req.auth).toBe(`Bearer ${TOKEN}`);
    expect(req.body).not.toContain(SECRET);
    expect(bodyOf(req).profile).toBe('acme');
    expect(sent.some((s) => s.url.includes('evil'))).toBe(false);

    fake.chrome.tabs.get.mockResolvedValue({ id: 3, url: 'https://denied.example/x', incognito: false });
    const deniedCard = pageCaptureService.get({
      bus: busFrom({ ...CONTENT_SCRIPT, url: 'https://denied.example/x', origin: 'https://denied.example' }, 'content-script'),
      timeoutMs: 2_000,
    });
    await expect(deniedCard.stageSelection({ selection: 'x', title: '', stance: null })).rejects.toMatchObject({
      kind: 'capture-off',
    });
  });
});

describe('5: a field that fails at worker start', () => {
  async function corrupt(field: string, value: unknown = 'garbage-of-the-wrong-type') {
    await db().inner.set(`state:${field}`, value);
  }

  it('a: corrupt domain lists refuse every caller, the inbox note included', async () => {
    await boot();
    await setupA();
    await corrupt('domainDeny', 12);
    await boot({ install: false });
    await expect(card().defaults()).rejects.toMatchObject({ kind: 'settings-unavailable', field: 'domainDeny' });
    await expect(card().stageSelection({ selection: 'q', title: '', stance: null })).rejects.toMatchObject({
      kind: 'settings-unavailable',
    });
    await expect(inbox().send({ tabId: 3, content: 'n' })).rejects.toMatchObject({ kind: 'settings-unavailable' });
    expect(captureSends()).toEqual([]);
  });

  it('a: a queued capture is held with the reason when the lists become unreadable', async () => {
    await boot();
    await setupA();
    const { captureId } = await card().stageSelection({ selection: 'q', title: '', stance: null });
    db().ctl.failGetKeys.add('state:domainAllow');
    await boot({ install: false });
    await capture().submit([captureId]);
    await until(async () => (await capture().list()).find((c) => c.id === captureId)?.state === 'held', 'held');
    const held = (await capture().list()).find((c) => c.id === captureId)!;
    expect(held.error).toMatch(/Domain lists unreadable/);
    expect(captureSends()).toEqual([]);
  });

  it('b: empty but valid lists allow', async () => {
    await boot();
    await setupA({ domainAllow: [], domainDeny: [] });
    await clipAndWait();
  });

  it('c: a corrupt server URL means zero fetches, the build default never', async () => {
    await boot();
    await setupA();
    await corrupt('serverUrl', 'http://not-https.example');
    await boot({ install: false });
    await expect(options().testConnection()).rejects.toMatchObject({ kind: 'settings-unavailable', field: 'serverUrl' });
    await expect(card().defaults()).rejects.toMatchObject({ field: 'serverUrl' });
    await expect(inbox().send({ tabId: 3, content: 'n' })).rejects.toMatchObject({ field: 'serverUrl' });
    expect((await options().get()).serverUrl).toEqual({ status: 'invalid' });
    expect(sent).toEqual([]);
  });

  it('d: a fresh install is seeded with the build default', async () => {
    await boot();
    expect((await options().get()).serverUrl).toEqual({ status: 'ok', value: BUILD_URL });
    await options().testConnection();
    expect(sent.map((s) => s.url)).toContain(`${BUILD_URL}/healthz`);
  });

  it('e: lost (never seeded) refuses; a full re-entry writes meta', async () => {
    await boot({ install: false });
    const view = await options().get();
    expect(view.serverUrl).toEqual({ status: 'lost' });
    await expect(inbox().send({ tabId: 3, content: 'n' })).rejects.toMatchObject({ kind: 'settings-unavailable' });
    await options().update({
      instanceName: 'work',
      serverUrl: A,
      defaultProfile: '',
      defaultPipeline: '',
      domainAllow: [],
      domainDeny: [],
      lookupsEnabled: false,
      redactPreset: 'default' as const,
      redactCustom: [],
      defaultHighlightStance: 'neutral',
      defaultStance: null,
      openIn: 'window',
      reviewQueued: true,
    });
    const after = await options().get();
    for (const f of Object.values(after).filter((v) => typeof v === 'object')) expect(f).toMatchObject({ status: 'ok' });
    expect(await db().inner.get('state:meta')).toBeDefined();
    expect(sent).toEqual([]);
  });

  it('f: corrupt redaction turns on the Default preset only', async () => {
    await boot();
    await setupA({ redactCustom: [SECRET] });
    await corrupt('redactPreset', 'loud');
    await corrupt('redactCustom', [SECRET, 7]);
    await boot({ install: false });
    const { req } = await clipAndWait(`key ${GH} and ${SECRET}`);
    expect(req.body).not.toContain(GH);
    expect(req.body).toContain(SECRET);
  });

  it('g: a corrupt default profile or pipeline refuses, and no request goes out with an empty one', async () => {
    await boot();
    await setupA({ defaultProfile: 'acme' });
    await corrupt('defaultProfile', 99);
    await boot({ install: false });
    await expect(card().stageSelection({ selection: 'q', title: '', stance: null })).rejects.toMatchObject({
      kind: 'settings-unavailable',
      field: 'defaultProfile',
    });
    await expect(inbox().send({ tabId: 3, content: 'n' })).rejects.toMatchObject({ field: 'defaultProfile' });

    await options().update({ defaultProfile: 'acme' });
    await corrupt('defaultPipeline', ['x']);
    await boot({ install: false });
    await expect(card().stageSelection({ selection: 'q', title: '', stance: null })).rejects.toMatchObject({
      field: 'defaultPipeline',
    });
    expect(captureSends()).toEqual([]);
  });

  it('h: a corrupt stance or name falls back to its default; options get no value', async () => {
    await boot();
    await setupA({ defaultHighlightStance: 'agree' });
    await corrupt('defaultHighlightStance', 'maybe');
    await corrupt('instanceName', '');
    await boot({ install: false });
    await expect(card().defaults()).resolves.toMatchObject({ stance: 'neutral' });
    const view = await options().get();
    expect(view.defaultHighlightStance).toEqual({ status: 'invalid' });
    expect(view.instanceName).toEqual({ status: 'invalid' });
  });

  it('i: a save repairs a failed field in the same worker life; the others stay failed', async () => {
    await boot();
    await setupA();
    await corrupt('domainDeny', 1);
    await corrupt('defaultProfile', 2);
    await boot({ install: false });
    await options().update({ domainDeny: [] });
    const view = await options().get();
    expect(view.domainDeny).toEqual({ status: 'ok', value: [] });
    expect(view.defaultProfile).toEqual({ status: 'invalid' });
  });

  it('j: a corrupt lookups switch is off: no lookup, no probe; storage.local saying on is ignored', async () => {
    await boot();
    await options().update({ serverUrl: 'http://localhost:8484', lookupsEnabled: true });
    const lookups = () => lookupService.get({ bus: busFrom(SIDEBAR, 'sidepanel'), timeoutMs: 2_000 });
    await expect(lookups().status()).resolves.not.toBe('off');
    await corrupt('lookupsEnabled', 'yes');
    await fake.storage.local.set({ 'state:lookupsEnabled': { v: true } });
    await boot({ install: false });
    sent.length = 0;
    await expect(lookups().status()).resolves.toBe('off');
    await expect(lookups().forUrl('https://example.com/a')).resolves.toBeNull();
    expect(sent).toEqual([]);
  });
});

describe('7: the token while the server setting has failed', () => {
  beforeEach(async () => {
    await boot();
    await setupA();
    await db().inner.set('state:serverUrl', 5);
    await boot({ install: false });
  });

  it('refuses a token-only save, writing nothing', async () => {
    await expect(options().update({ token: 'new', redactPreset: 'off' as const })).rejects.toThrow(
      /Save the server address first/,
    );
    expect(JSON.stringify([...fake.storage.session.data])).not.toContain('new');
    expect((await options().get()).redactPreset).toEqual({ status: 'ok', value: 'default' });
  });

  it('allows removing the token; hasToken is false', async () => {
    await expect(options().update({ token: '' })).resolves.toBeDefined();
    expect((await options().get()).hasToken).toBe(false);
  });
});

describe('8: the side panel and the profile', () => {
  it('c: a session pick on the current server is stamped, also while the default profile has failed', async () => {
    await boot();
    await setupA();
    await session().setActiveProfile('picked');
    await db().inner.set('state:defaultProfile', 3);
    await boot({ install: false });
    const { req } = await clipAndWait();
    expect(bodyOf(req).profile).toBe('picked');
  });

  it('f: the session service with the server failed: no active profile, a pick is refused', async () => {
    await boot();
    await setupA({ defaultProfile: 'acme' });
    await db().inner.set('state:serverUrl', 'ftp://x');
    await boot({ install: false });
    await expect(session().get()).resolves.toMatchObject({ activeProfile: null });
    await expect(session().setActiveProfile('x')).rejects.toMatchObject({ field: 'serverUrl' });
    expect(sent).toEqual([]);
  });

  it('k: a profile on the wire object is ignored; the worker stamps its own', async () => {
    await boot();
    await setupA({ defaultProfile: 'acme-matter' });
    await inbox().send({ tabId: 3, content: 'n', profile: 'other' } as never);
    await until(() => captureSends().length === 1);
    expect(bodyOf(captureSends()[0]).profile).toBe('acme-matter');
    await options().update({ defaultProfile: '' });
    await inbox().send({ tabId: 3, content: 'm', profile: 'acme-matter' } as never);
    await until(() => captureSends().length === 2);
    expect(bodyOf(captureSends()[1])).not.toHaveProperty('profile');
  });
});

describe('10: an update from a build with the redaction on/off switch', () => {
  /** The database as the earlier build left it: the switch, no preset, no review setting. */
  async function asEarlierBuild(redactEnabled: boolean) {
    const inner = db().inner;
    await inner.remove('state:redactPreset');
    await inner.remove('state:reviewQueued');
    await inner.set('state:redactEnabled', redactEnabled);
  }

  it('switch on: the Default preset redacts what it did, passwords too, and keeps the exact text', async () => {
    await boot();
    await setupA({ redactCustom: [SECRET] });
    await asEarlierBuild(true);
    await boot({ install: false });
    await until(async () => (await db().inner.get('state:redactPreset')) !== undefined, 'migration');
    const view = await options().get();
    expect(view.redactPreset).toEqual({ status: 'ok', value: 'default' });
    expect(view.reviewQueued).toEqual({ status: 'ok', value: true });
    expect(view.redactCustom).toEqual({ status: 'ok', value: [SECRET] });
    expect(await db().inner.get('state:redactEnabled')).toBeUndefined();
    const { req } = await clipAndWait(`key ${GH}, ${SECRET}, password: hunter22`);
    expect(req.body).not.toContain(GH);
    expect(req.body).not.toContain(SECRET);
    expect(req.body).not.toContain('hunter22');
  });

  it('a restart fills the preset before the first read, with no update event', async () => {
    await boot();
    await setupA({ redactCustom: [SECRET] });
    await asEarlierBuild(true);
    await boot({ install: false });
    const view = await options().get();
    expect(view.redactPreset).toEqual({ status: 'ok', value: 'default' });
    expect(view.redactCustom).toEqual({ status: 'ok', value: [SECRET] });
  });

  it('switch off: the Default preset all the same, secrets removed', async () => {
    await boot();
    await setupA();
    await asEarlierBuild(false);
    await boot({ install: false });
    await until(async () => (await db().inner.get('state:redactPreset')) !== undefined, 'migration');
    expect((await options().get()).redactPreset).toEqual({ status: 'ok', value: 'default' });
    const { req } = await clipAndWait(`key ${GH}`);
    expect(req.body).not.toContain(GH);
  });
});

describe('9: install seeding and the race before it', () => {
  it('before install: refused, zero fetches, never the build default', async () => {
    await boot({ install: false });
    await expect(options().testConnection()).rejects.toMatchObject({ kind: 'settings-unavailable' });
    await expect(card().defaults()).rejects.toMatchObject({ kind: 'settings-unavailable' });
    expect(sent).toEqual([]);
  });

  it('after seeding: works, meta written, settings:changed published to pages only', async () => {
    await boot();
    expect(await db().inner.get('state:meta')).toBeDefined();
    expect(sendMessages.some((m) => (m as { type?: unknown }).type === 'settings:changed')).toBe(true);
    expect(JSON.stringify(fake.chrome.tabs.sendMessage.mock.calls)).not.toContain('settings:changed');
    await expect(card().defaults()).resolves.toMatchObject({ stance: 'neutral' });
  });

  it('an update event does not seed', async () => {
    await startWorker();
    fake.chrome.runtime.onInstalled.fire({ reason: 'update' });
    for (let i = 0; i < 20; i++) await tick();
    expect(await db().inner.get('state:meta')).toBeUndefined();
  });
});

describe('11: settings:changed', () => {
  it('is published after every settings write, with an empty payload', async () => {
    await boot();
    sendMessages.length = 0;
    await options().update({ redactPreset: 'off' as const });
    const events = sendMessages.filter((m) => (m as { type?: unknown }).type === 'settings:changed');
    expect(events).toHaveLength(1);
    expect((events[0] as { data?: unknown }).data).toEqual({});
  });
});

describe('12: domain lists and redaction text are never sent', () => {
  it('no URL or body carries a sentinel', async () => {
    const ALLOW = 'sentinel-allow-7f3a.example';
    const DENY = 'sentinel-deny-7f3a.example';
    const CUSTOM = 'sentinel-redact-7f3a';
    await boot();
    await options().update({
      serverUrl: 'http://localhost:9999',
      token: TOKEN,
      domainAllow: ['example.com', ALLOW],
      domainDeny: [DENY],
      redactCustom: [CUSTOM],
      lookupsEnabled: true,
    });
    await clipAndWait(`text ${CUSTOM}`);
    await noteAndWait(`note ${CUSTOM}`);
    await options().testConnection();
    const all = JSON.stringify(sent);
    for (const s of [ALLOW, DENY, CUSTOM]) expect(all).not.toContain(s);
  });
});

describe('13: persistent storage asked at start', () => {
  const nav = Object.getOwnPropertyDescriptor(globalThis, 'navigator');
  afterEach(() => {
    if (nav) Object.defineProperty(globalThis, 'navigator', nav);
  });

  it('calls persist() once when present', async () => {
    const persist = jest.fn(async () => true);
    Object.defineProperty(globalThis, 'navigator', { value: { storage: { persist } }, configurable: true });
    await boot({ install: false });
    expect(persist).toHaveBeenCalledTimes(1);
  });

  it('does not throw when absent', async () => {
    Object.defineProperty(globalThis, 'navigator', { value: {}, configurable: true });
    await expect(boot({ install: false })).resolves.toBeUndefined();
  });
});

describe('storage.local and storage.sync calls at runtime', () => {
  it('none: through install, settings, a capture, a restart and an update', async () => {
    const calls: string[] = [];
    for (const area of ['local', 'sync'] as const) {
      const a = fake.storage[area] as unknown as Record<string, (...x: unknown[]) => unknown>;
      for (const m of ['get', 'set', 'remove', 'clear']) {
        const orig = a[m].bind(a);
        a[m] = (...args: unknown[]) => {
          calls.push(`${area}.${m} ${JSON.stringify(args[0] ?? null)}`);
          return orig(...args);
        };
      }
    }
    await boot();
    await setupA();
    await options().get();
    await clipAndWait();
    await boot({ install: false });
    fake.chrome.runtime.onInstalled.fire({ reason: 'update' });
    await options().update({ redactPreset: 'off' as const });
    for (let i = 0; i < 10; i++) await tick();
    expect(calls).toEqual([]);
  });
});

describe('rule 27: the day counter in the worker database', () => {
  const dayDb = () => db('ctxt-day-limits');
  const today = () => localDay(Date.now());
  const counted = async () => ((await dayDb().inner.get('state:captures')) as { counts: Record<string, number> } | undefined)?.counts[A];

  async function seededDay() {
    await until(async () => (await dayDb().inner.get('state:meta')) !== undefined, 'day limits seeding');
  }

  it('a fresh install starts at zero; each capture is counted there; a restart or an update keeps the count', async () => {
    await boot();
    await seededDay();
    await setupA();
    await clipAndWait();
    expect(await counted()).toBe(1);
    await boot({ install: false });
    fake.chrome.runtime.onInstalled.fire({ reason: 'update' });
    for (let i = 0; i < 10; i++) await tick();
    expect(await counted()).toBe(1);
    await clipAndWait('another quote');
    expect(await counted()).toBe(2);
  });

  it('a content script resetting the former storage.local count changes nothing', async () => {
    await boot();
    await seededDay();
    await setupA();
    await dayDb().inner.set('state:captures', { day: today(), counts: { [A]: DAILY_CAPTURE_LIMIT } });
    await fake.storage.local.set({ 'state:captureDailyCounts': { day: today(), counts: {} } });
    await boot({ install: false });
    const { captureId } = await card().stageSelection({ selection: 'q', title: '', stance: null });
    await expect(capture().submit([captureId])).rejects.toMatchObject({ name: 'LimitReached' });
    expect(captureSends()).toEqual([]);
  });

  it('an update from a build that counted in storage.local starts this build at zero', async () => {
    await boot();
    await setupA();
    // The earlier build: settings seeded, no day limits database, its count in storage.local.
    mockDbs.delete('ctxt-day-limits');
    await fake.storage.local.set({ 'state:captureDailyCounts': { day: today(), counts: { [A]: DAILY_CAPTURE_LIMIT } } });
    await boot({ install: false });
    fake.chrome.runtime.onInstalled.fire({ reason: 'update' });
    await seededDay();
    await clipAndWait();
    expect(await counted()).toBe(1);
  });

  it('an unreadable day counter refuses every capture: nothing is sent', async () => {
    await boot();
    await seededDay();
    await setupA();
    dayDb().ctl.failGetKeys.add('state:captures');
    await boot({ install: false });
    const { captureId } = await card().stageSelection({ selection: 'q', title: '', stance: null });
    await expect(capture().submit([captureId])).rejects.toMatchObject({ name: 'LimitReached' });
    await expect(inbox().send({ tabId: 3, content: 'n' })).rejects.toMatchObject({ name: 'LimitReached' });
    expect(captureSends()).toEqual([]);
  });

  it('a lost day counter (store dropped after seeding) refuses for the rest of the day', async () => {
    await boot();
    await seededDay();
    await setupA();
    await dayDb().inner.remove('state:captures');
    await boot({ install: false });
    const { captureId } = await card().stageSelection({ selection: 'q', title: '', stance: null });
    await expect(capture().submit([captureId])).rejects.toMatchObject({ name: 'LimitReached' });
    expect(await dayDb().inner.get('state:captures')).toEqual({ day: today(), counts: {}, saturated: true });
    expect(captureSends()).toEqual([]);
  });
});

describe('19: a server-origin change', () => {
  beforeEach(async () => {
    await boot();
    await setupA({ defaultProfile: 'acme-matter', defaultPipeline: 'a-pipe' });
    await session().setActiveProfile('acme-matter');
  });

  it('a: A -> B, profile untouched: profile, pipeline, pick and token dropped; nothing of A goes to B', async () => {
    const res = await options().update({ serverUrl: B });
    expect(res.tokenCleared).toBe(true);
    expect(res.settings.defaultProfile).toEqual({ status: 'ok', value: '' });
    expect(res.settings.defaultPipeline).toEqual({ status: 'ok', value: '' });
    expect(res.settings.hasToken).toBe(false);
    await expect(session().get()).resolves.toMatchObject({ activeProfile: null });
    await clipAndWait();
    await noteAndWait();
    const toB = sent.filter((s) => s.url.startsWith(`${B}/`));
    expect(toB.length).toBeGreaterThanOrEqual(2);
    for (const s of toB) {
      expect(bodyOf(s)).not.toHaveProperty('profile');
      expect(s.body).not.toContain('acme-matter');
      expect(s.body).not.toContain('a-pipe');
    }
  });

  it('b: same origin, new path keeps profile, pipeline, pick and token', async () => {
    const res = await options().update({ serverUrl: `${A}/y` });
    expect(res.tokenCleared).toBe(false);
    expect(res.settings.defaultProfile).toEqual({ status: 'ok', value: 'acme-matter' });
    expect(res.settings.defaultPipeline).toEqual({ status: 'ok', value: 'a-pipe' });
    await expect(session().get()).resolves.toMatchObject({ activeProfile: 'acme-matter' });
    expect(res.settings.hasToken).toBe(true);
  });

  it('c: a profile and pipeline typed with the new server are kept and sent to B', async () => {
    await options().update({ serverUrl: B, defaultProfile: 'beta', defaultPipeline: 'b-pipe', token: 'tok-b' });
    const { req } = await clipAndWait();
    expect(req.url.startsWith(`${B}/`)).toBe(true);
    expect(bodyOf(req)).toMatchObject({ profile: 'beta', pipeline: 'b-pipe' });
  });

  it('d: a failed stored server counts as an origin change', async () => {
    await db().inner.set('state:serverUrl', 0);
    await boot({ install: false });
    const res = await options().update({ serverUrl: B });
    expect(res.settings.defaultProfile).toEqual({ status: 'ok', value: '' });
    expect(res.settings.defaultPipeline).toEqual({ status: 'ok', value: '' });
  });

  it('e: a drop that fails to write leaves the server on A', async () => {
    db().ctl.failSetKeys.add('state:defaultProfile');
    await expect(options().update({ serverUrl: B })).rejects.toThrow();
    db().ctl.failSetKeys.clear();
    expect((await options().get()).serverUrl).toEqual({ status: 'ok', value: A });
    expect(sent.filter((s) => s.url.startsWith(B))).toEqual([]);
  });

  it('i: "make default" (profile alone) keeps it', async () => {
    const res = await options().update({ defaultProfile: 'other' });
    expect(res.settings.defaultProfile).toEqual({ status: 'ok', value: 'other' });
  });
});

describe('20: queued captures after a server change', () => {
  /** A capture staged for A, sent after the server became B: held for the server change. */
  async function heldFromA() {
    const { captureId } = await card().stageSelection({ selection: 'staged on A', title: 'A', stance: null });
    await options().update({ serverUrl: B, token: 'tok-b' });
    await capture().submit([captureId]);
    return captureId;
  }

  it('review on (the default): the capture waits in Recent, nothing reaches B', async () => {
    await boot();
    await setupA();
    expect((await options().get()).reviewQueued).toEqual({ status: 'ok', value: true });
    const id = await heldFromA();
    await until(async () => (await capture().list()).find((c) => c.id === id)?.state === 'held', 'held');
    await tick();
    expect(captureSends().filter((s) => s.url.startsWith(`${B}/`))).toEqual([]);
  });

  it('review off: the capture is resent to B, with B’s token', async () => {
    await boot();
    await setupA({ reviewQueued: false });
    const id = await heldFromA();
    await until(() => captureSends().some((s) => s.url.startsWith(`${B}/`)), 'send to B');
    const toB = captureSends().find((s) => s.url.startsWith(`${B}/`))!;
    expect(toB.auth).toBe('Bearer tok-b');
    expect(toB.body).toContain('staged on A');
    await until(async () => (await capture().list()).find((c) => c.id === id)?.state !== 'held', 'not held');
  });
});
