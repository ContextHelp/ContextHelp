/** @jest-environment node */
/**
 * The session's profile is bound to the server it was picked on,
 * and a server change in options clears the options default too: after
 * it, the next clip, the next in-page card stage, the next inbox note and
 * the session read carry neither. The worker stamps the profile; a caller
 * cannot name one. The real settings, session, capture and inbox
 * workers over one set of stores;
 * captures are staged and read back, nothing is sent.
 */
import { createFakeClock, createMemoryStorageAdapter } from '@exo/testing';
import type { ExtractResult } from '../content/protocol';
import { createCaptureStore } from '../models/captures';
import type { DailyLimitResult } from '../models/daily-limit';
import { NO_TOKEN, type BoundToken, type PickedProfile } from '../server-change';
import { CaptureWorker, readCaptureSettings } from './capture';
import { InboxWorker } from './inbox';
import { SessionWorker } from './session';
import { SettingsService, type Store } from './settings';
import { memorySettings } from './testing/storage';

function store<T>(initial: T): Store<T> {
  let v = initial;
  return {
    ready: Promise.resolve(),
    get: () => v,
    set: async (next: T) => {
      v = next;
    },
  };
}

const A = 'https://a.example.test';
const B = 'https://b.example.test';
const PAGE: ExtractResult = { kind: 'page', url: 'https://example.com/post', title: 'A post', content: 'Body.' };
const TAB = 4;

function world(defaultProfile: string) {
  const clock = createFakeClock({ start: 1_000_000 });
  const set = memorySettings({ serverUrl: A, defaultProfile });
  const stores = { ...set.stores, token: store<BoundToken>(NO_TOKEN), activeProfile: store<PickedProfile | null>(null) };
  const settings = () =>
    readCaptureSettings({
      serverUrl: stores.serverUrl,
      defaultProfile: stores.defaultProfile,
      activeProfile: stores.activeProfile,
      defaultPipeline: stores.defaultPipeline,
      rules: {
        domainAllow: stores.domainAllow,
        domainDeny: stores.domainDeny,
        redactPreset: stores.redactPreset,
        redactCustom: stores.redactCustom,
      },
    });
  const captures = createCaptureStore({ adapter: createMemoryStorageAdapter(), now: clock.now });
  const sent = async (): Promise<DailyLimitResult> => ({ ok: true });
  const jobs = { submit: sent, retry: sent, resend: sent, discard: async () => undefined };
  const tabInfo = { get: async () => ({ url: PAGE.url, incognito: false }) };
  const capture = new CaptureWorker({
    captures,
    jobs,
    tabs: { ensure: async () => undefined },
    tabInfo,
    content: { extract: async () => PAGE, selection: async () => null, stopPick: async () => undefined },
    settings,
    server: async () => {
      throw new Error('no server call expected');
    },
    highlightStance: async () => 'neutral',
    stanceStyle: async () => 'swatch',
    isOwner: async () => false,
    now: clock.now,
  });
  const inbox = new InboxWorker({ captures, jobs, tabInfo, settings });
  return {
    stores,
    options: new SettingsService({ settings: set, token: stores.token, activeProfile: stores.activeProfile }),
    session: new SessionWorker({
      activeProfile: stores.activeProfile,
      defaultProfile: stores.defaultProfile,
      serverUrl: stores.serverUrl,
      instanceName: stores.instanceName,
      unnamed: 'default',
    }),
    /** `profile`: what a stale sidebar might still put on the wire; the worker ignores it. */
    clip: async (profile?: string) =>
      (
        await captures.get(
          (await capture.request({ kind: 'page', tabId: TAB, meta: (profile ? { profile } : {}) as never })).captureId,
        )
      )?.profile,
    card: async (selection: string) =>
      (
        await captures.get(
          (await capture.stageSelection({ tabId: TAB, url: PAGE.url }, { selection, title: 'A post', stance: null }))
            .captureId,
        )
      )?.profile,
    note: async (profile?: string) =>
      (
        await captures.get(
          (await inbox.send({ tabId: TAB, content: 'a note', ...((profile ? { profile } : {}) as object) })).captureId,
        )
      )?.profile,
  };
}

const ok = (value: string) => ({ status: 'ok', value });

describe('session profile across a server change', () => {
  it('pick, change server: the next clip, card stage, inbox note and session read carry no profile of the first server', async () => {
    const w = world('work');
    await w.session.setActiveProfile('client-acme');
    expect(await w.clip()).toBe('client-acme');
    expect(await w.card('first quote')).toBe('client-acme');
    expect(await w.note()).toBe('client-acme');

    await w.options.update({ serverUrl: B });

    expect(await w.clip()).toBeUndefined();
    expect(await w.card('second quote')).toBeUndefined();
    expect(await w.note()).toBeUndefined();
    await expect(w.session.get()).resolves.toEqual({ activeProfile: null, defaultProfile: ok(''), server: 'b.example.test', serverOrigin: B });
  });

  it('a default saved for the new server is stamped', async () => {
    const w = world('work');
    await w.options.update({ serverUrl: B, defaultProfile: 'beta' });
    expect(await w.clip()).toBe('beta');
    await expect(w.session.get()).resolves.toEqual({ activeProfile: 'beta', defaultProfile: ok('beta'), server: 'b.example.test', serverOrigin: B });
  });

  it('back on the first server, neither the dropped pick nor the dropped default returns', async () => {
    const w = world('work');
    await w.session.setActiveProfile('client-acme');
    await w.options.update({ serverUrl: B });
    await w.options.update({ serverUrl: A });
    expect(await w.clip()).toBeUndefined();
    await expect(w.session.get()).resolves.toMatchObject({ activeProfile: null });
  });

  it('a profile the caller names is ignored, before and after the change', async () => {
    const w = world('work');
    await w.session.setActiveProfile('client-acme');
    expect(await w.clip('other')).toBe('client-acme');
    expect(await w.note('work')).toBe('client-acme');
    await w.options.update({ serverUrl: B });
    expect(await w.clip('client-acme')).toBeUndefined();
    expect(await w.note('client-acme')).toBeUndefined();
  });

  it('a pick left in the session area from another server: the card stages with the options default', async () => {
    const w = world('work');
    await w.session.setActiveProfile('client-acme');
    // The saved server moved without the settings service clearing the pick.
    await w.stores.serverUrl.set(B);
    expect(w.stores.activeProfile.get()).toEqual({ slug: 'client-acme', serverOrigin: A });

    expect(await w.card('a quote')).toBe('work');
    expect(await w.clip()).toBe('work');
  });
});
