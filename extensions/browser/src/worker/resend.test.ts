/** @jest-environment node */
/**
 * Resend of a held capture after a server change, and the read order that
 * keeps a profile on its server. Real pieces end to end: the guarded
 * settings stores (in memory), the settings service that drops the default
 * profile and pipeline on an origin change, the capture worker, the job
 * registry with its daily limit, and the API client against a fake server.
 */
import { createFakeAlarms, createFakeClock, createMemoryStorageAdapter } from '@exo/testing';
import type { ExtractResult } from '../content/protocol';
import { createCaptureJobs } from '../jobs/registry';
import { createCaptureStore } from '../models/captures';
import { seededCaptureCounter } from './testing/day-counter';
import { NO_TOKEN, type BoundToken, type PickedProfile } from '../server-change';
import { REPO_PIPELINE } from '../services/pipeline';
import { serverConnection, type ApiServiceDeps } from './api';
import { CaptureWorker, readCaptureSettings } from './capture';
import { SettingsService, type Store } from './settings';
import { createSettingsStores, seedSettings } from './settings-store';
import { SETTINGS_DEFAULTS } from '../models/settings';
import { controllableAdapter } from './testing/storage';

declare const require: (id: string) => unknown;

const A = 'https://a.example';
const B = 'https://b.example';

function memoryStore<T>(initial: T): Store<T> & { value: T } {
  const s = {
    value: initial,
    ready: Promise.resolve(),
    get: () => s.value,
    set: async (v: T) => void (s.value = v),
  };
  return s;
}

const NEWS: ExtractResult = { kind: 'page', url: 'https://news.example/a', title: 'News', content: '# News\n\nBody.' };
const REPO: ExtractResult = { kind: 'page', url: 'https://github.com/acme/widgets', title: 'w', content: '# README' };

interface Sent {
  url: string;
  body: Record<string, unknown>;
}

async function world() {
  const clock = createFakeClock({ start: 1_000_000 });
  const settingsDb = controllableAdapter();
  const set = createSettingsStores({ adapter: settingsDb.adapter });
  await seedSettings(set, { ...SETTINGS_DEFAULTS, domainAllow: [], domainDeny: [], redactCustom: [], instanceName: 'x', serverUrl: A });
  const token = memoryStore<BoundToken>(NO_TOKEN);
  const activeProfile = memoryStore<PickedProfile | null>(null);
  const settings = new SettingsService({ settings: set, token, activeProfile });
  const sent: Sent[] = [];
  const fetchImpl = (async (url: string, init: RequestInit) => {
    sent.push({ url, body: JSON.parse(String(init.body)) as Record<string, unknown> });
    const text = JSON.stringify({ job_id: `job-${sent.length}` });
    return { status: 202, ok: true, text: async () => text } as Response;
  }) as unknown as typeof fetch;
  const s = set.stores;
  const apiDeps: ApiServiceDeps = {
    serverUrl: s.serverUrl,
    token,
    fetchImpl,
    rules: { domainAllow: s.domainAllow, domainDeny: s.domainDeny, redactPreset: s.redactPreset, redactCustom: s.redactCustom },
  };
  const adapter = createMemoryStorageAdapter();
  const captures = createCaptureStore({ adapter, now: clock.now });
  let taken = 0;
  const limit = seededCaptureCounter({ adapter, now: clock.now });
  const counted = {
    take: async (want: Record<string, number>) => {
      taken += Object.values(want).reduce((a, b) => a + b, 0);
      return limit.take(want);
    },
  };
  const jobs = createCaptureJobs({
    adapter,
    captures,
    limit: counted as unknown as typeof limit,
    connect: () => serverConnection(apiDeps),
    alarms: createFakeAlarms(clock),
    now: clock.now,
  });
  const pages = new Map<number, ExtractResult>();
  const worker = new CaptureWorker({
    captures,
    jobs,
    tabs: { ensure: async () => undefined },
    tabInfo: { get: async (id) => ({ url: pages.get(id)?.url, incognito: false }) },
    content: { extract: async (id, kind) => ({ ...pages.get(id)!, kind }), selection: async () => null, stopPick: async () => undefined },
    settings: () => readCaptureSettings({ ...s, activeProfile, rules: apiDeps.rules }),
    server: async () => {
      throw new Error('unused');
    },
    highlightStance: async () => null,
    stanceStyle: async () => 'swatch',
    isOwner: async () => false,
    now: clock.now,
  });
  return {
    settingsDb,
    stores: s,
    settings,
    activeProfile,
    captures,
    jobs,
    worker,
    sent,
    taken: () => taken,
    /** Stage `page` (tab 1) on the current server, then let a server change hold it. */
    async heldAfterMove(page: ExtractResult, move: () => Promise<unknown>) {
      pages.set(1, page);
      const { captureId } = await worker.request({ kind: 'page', tabId: 1, meta: {} });
      await move();
      await worker.submit([captureId]);
      await jobs.settled();
      expect((await captures.get(captureId))!.state).toBe('held');
      sent.length = 0;
      taken = 0;
      return captureId;
    },
  };
}

type World = Awaited<ReturnType<typeof world>>;

async function onA(w: World, profile: string, pipeline: string) {
  await w.settings.update({ serverUrl: A, defaultProfile: profile, defaultPipeline: pipeline });
}

describe('19j: Resend after a server change re-stamps for the new server', () => {
  it('j: no profile and no pipeline of A reach B; the capture is re-bound and queued', async () => {
    const w = await world();
    await onA(w, 'acme-matter', 'a-pipe');
    const id = await w.heldAfterMove(NEWS, () => w.settings.update({ serverUrl: B }));
    expect(await w.stores.defaultPipeline.read()).toEqual({ ok: true, value: '' });
    expect(await w.stores.defaultProfile.read()).toEqual({ ok: true, value: '' });
    await w.worker.resend(id);
    const c = (await w.captures.get(id))!;
    expect(c.serverOrigin).toBe(B);
    expect(c).not.toHaveProperty('profile');
    expect(c).not.toHaveProperty('pipeline');
    await w.jobs.settled();
    expect(w.sent).toHaveLength(1);
    expect(w.sent[0].url.startsWith(`${B}/`)).toBe(true);
    expect(w.sent[0].body).not.toHaveProperty('profile');
    expect(w.sent[0].body).not.toHaveProperty('pipeline');
    expect(JSON.stringify(w.sent)).not.toMatch(/acme-matter|a-pipe/);
  });

  it('j: a pick made on B is stamped', async () => {
    const w = await world();
    await onA(w, 'acme-matter', 'a-pipe');
    const id = await w.heldAfterMove(NEWS, () => w.settings.update({ serverUrl: B }));
    w.activeProfile.value = { slug: 'beta', serverOrigin: B };
    await w.worker.resend(id);
    await w.jobs.settled();
    expect(w.sent[0].body.profile).toBe('beta');
  });

  it('j-refused: default profile unreadable and no pick on B -> refused, still held, nothing counted or sent', async () => {
    const w = await world();
    await onA(w, 'acme-matter', 'a-pipe');
    const id = await w.heldAfterMove(NEWS, () => w.settings.update({ serverUrl: B }));
    w.settingsDb.ctl.failGetKeys.add('state:defaultProfile');
    const fresh = createSettingsStores({ adapter: w.settingsDb.adapter });
    Object.assign(w.stores, { defaultProfile: fresh.stores.defaultProfile });
    await expect(w.worker.resend(id)).rejects.toMatchObject({ kind: 'settings-unavailable', field: 'defaultProfile' });
    const c = (await w.captures.get(id))!;
    expect(c).toMatchObject({ state: 'held', serverOrigin: A, profile: 'acme-matter', pipeline: 'a-pipe' });
    expect(w.taken()).toBe(0);
    expect(w.sent).toEqual([]);
  });

  it('j-refused: default pipeline unreadable -> refused', async () => {
    const w = await world();
    await onA(w, 'acme-matter', 'a-pipe');
    const id = await w.heldAfterMove(NEWS, () => w.settings.update({ serverUrl: B }));
    await w.settingsDb.inner.set('state:defaultPipeline', 7);
    const fresh = createSettingsStores({ adapter: w.settingsDb.adapter });
    Object.assign(w.stores, { defaultPipeline: fresh.stores.defaultPipeline });
    await expect(w.worker.resend(id)).rejects.toMatchObject({ field: 'defaultPipeline' });
    expect((await w.captures.get(id))!.state).toBe('held');
    expect(w.taken()).toBe(0);
  });

  it.each(['invalid', 'unreadable', 'lost'])('j-refused: server setting %s -> refused, even for a capture of that server', async (how) => {
    const w = await world();
    await onA(w, 'acme-matter', 'a-pipe');
    const id = await w.heldAfterMove(NEWS, () => w.settings.update({ serverUrl: B }));
    if (how === 'invalid') await w.settingsDb.inner.set('state:serverUrl', 'not a url');
    else if (how === 'unreadable') w.settingsDb.ctl.failGetKeys.add('state:serverUrl');
    else await w.settingsDb.inner.remove('state:serverUrl');
    const fresh = createSettingsStores({ adapter: w.settingsDb.adapter });
    Object.assign(w.stores, { serverUrl: fresh.stores.serverUrl });
    await expect(w.worker.resend(id)).rejects.toMatchObject({ kind: 'settings-unavailable', field: 'serverUrl' });
    expect((await w.captures.get(id))!.state).toBe('held');
    expect(w.taken()).toBe(0);
    expect(w.sent).toEqual([]);
  });

  it('j-repo: a repository page re-derived to a text pipeline -> ResendNeedsRecapture, still held', async () => {
    const w = await world();
    await onA(w, 'acme-matter', '');
    const id = await w.heldAfterMove(REPO, () => w.settings.update({ serverUrl: B, defaultPipeline: 'b-pipe' }));
    expect((await w.captures.get(id))!.pipeline).toBe(REPO_PIPELINE);
    await expect(w.worker.resend(id)).rejects.toMatchObject({
      kind: 'resend-needs-recapture',
      message: 'This capture was made for another pipeline. Clip the page again.',
    });
    expect((await w.captures.get(id))!.state).toBe('held');
    expect(w.taken()).toBe(0);
    expect(w.sent).toEqual([]);
  });

  it('j-repo: a text page on a code host re-derived to the repository pipeline -> ResendNeedsRecapture', async () => {
    const w = await world();
    await onA(w, 'acme-matter', 'a-pipe');
    const id = await w.heldAfterMove(REPO, () => w.settings.update({ serverUrl: B }));
    expect((await w.captures.get(id))!.pipeline).toBe('a-pipe');
    await expect(w.worker.resend(id)).rejects.toMatchObject({ kind: 'resend-needs-recapture' });
    expect((await w.captures.get(id))!.state).toBe('held');
  });

  it('j-same: held through A -> B -> A, the staged profile and pipeline are kept', async () => {
    const w = await world();
    await onA(w, 'acme-matter', 'a-pipe');
    const id = await w.heldAfterMove(NEWS, async () => {
      await w.settings.update({ serverUrl: B });
    });
    await w.settings.update({ serverUrl: A });
    await w.worker.resend(id);
    await w.jobs.settled();
    expect(w.sent[0].url.startsWith(`${A}/`)).toBe(true);
    expect(w.sent[0].body).toMatchObject({ profile: 'acme-matter', pipeline: 'a-pipe' });
  });

  it('the fingerprint is recomputed for the new server', async () => {
    const w = await world();
    await onA(w, 'acme-matter', 'a-pipe');
    const id = await w.heldAfterMove(NEWS, () => w.settings.update({ serverUrl: B }));
    const before = (await w.captures.get(id))!.fingerprint;
    await w.worker.resend(id);
    expect((await w.captures.get(id))!.fingerprint).not.toBe(before);
  });
});

describe('19f: reads and writes interleaved', () => {
  it('one save while the reader is between its server and profile reads: never B with A\'s profile', async () => {
    const w = await world();
    await onA(w, 'acme-matter', 'a-pipe');
    let reads = 0;
    const profileStore = {
      field: 'defaultProfile',
      set: (v: string) => w.stores.defaultProfile.set(v),
      read: async () => {
        if (++reads === 1) await w.settings.update({ serverUrl: B });
        return w.stores.defaultProfile.read();
      },
    };
    const s = await readCaptureSettings({
      ...w.stores,
      defaultProfile: profileStore,
      activeProfile: w.activeProfile,
      rules: { domainAllow: w.stores.domainAllow, domainDeny: w.stores.domainDeny, redactPreset: w.stores.redactPreset, redactCustom: w.stores.redactCustom },
    });
    expect(s.serverUrl).toBe(B);
    expect(s.profile).toBe('');
    expect(s.pipeline).toBe('');
  });

  it('two saves inside one read: the reader starts over once, and A never gets B\'s profile', async () => {
    const w = await world();
    await onA(w, 'acme-matter', 'a-pipe');
    let reads = 0;
    const profileStore = {
      field: 'defaultProfile',
      set: (v: string) => w.stores.defaultProfile.set(v),
      read: async () => {
        reads++;
        if (reads === 1) {
          await w.settings.update({ serverUrl: B });
          await w.settings.update({ defaultProfile: 'beta' });
        }
        return w.stores.defaultProfile.read();
      },
    };
    const s = await readCaptureSettings({
      ...w.stores,
      defaultProfile: profileStore,
      activeProfile: w.activeProfile,
      rules: { domainAllow: w.stores.domainAllow, domainDeny: w.stores.domainDeny, redactPreset: w.stores.redactPreset, redactCustom: w.stores.redactCustom },
    });
    expect(reads).toBe(2);
    expect(s.serverUrl).toBe(B);
    expect(s.profile).toBe('beta');
  });

  it('a server that changes again during the retry refuses with "try again"', async () => {
    const w = await world();
    await onA(w, 'acme-matter', 'a-pipe');
    let reads = 0;
    const servers = [A, 'https://c.example', 'https://d.example'];
    const profileStore = {
      field: 'defaultProfile',
      set: (v: string) => w.stores.defaultProfile.set(v),
      read: async () => {
        await w.settings.update({ serverUrl: servers[++reads] ?? A });
        return w.stores.defaultProfile.read();
      },
    };
    await expect(
      readCaptureSettings({
        ...w.stores,
        defaultProfile: profileStore,
        activeProfile: w.activeProfile,
        rules: { domainAllow: w.stores.domainAllow, domainDeny: w.stores.domainDeny, redactPreset: w.stores.redactPreset, redactCustom: w.stores.redactCustom },
      }),
    ).rejects.toMatchObject({ kind: 'settings-unavailable', field: 'serverUrl', message: expect.stringMatching(/try again/i) });
  });
});

describe('19k: no caller-slug path remains', () => {
  const { readFileSync } = require('node:fs') as { readFileSync(p: string, enc: 'utf8'): string };
  const { join } = require('node:path') as { join(...p: string[]): string };
  const src = join(__dirname, '..');
  const code = (f: string) => readFileSync(join(src, f), 'utf8');

  it('profileOf is gone from the capture worker', () => {
    expect(code('worker/capture.ts')).not.toMatch(/export function profileOf\b/);
  });

  it('neither CaptureMeta nor InboxNote declares a profile', () => {
    const meta = /export interface CaptureMeta \{[\s\S]*?\n\}/.exec(code('services/contracts.ts'))![0];
    expect(meta).not.toMatch(/\bprofile\??:/);
    const note = /export interface InboxNote \{[\s\S]*?\n\}/.exec(code('services/inbox.ts'))![0];
    expect(note).not.toMatch(/\bprofile\??:/);
  });
});
