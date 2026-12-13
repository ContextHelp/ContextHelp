/** @jest-environment node */
/**
 * The session's profile is bound to the server it was picked on (FR-22):
 * after a pick in the sidebar and a server change in options, the next
 * clip, the next in-page card stage, the next inbox note and the session
 * read no longer carry it. The real settings, session, capture and inbox
 * workers over one set of stores;
 * captures are staged and read back, nothing is sent.
 */
import { createFakeClock, createMemoryStorageAdapter } from '@exo/testing';
import type { ExtractResult } from '../content/protocol';
import { createCaptureStore, type Stance } from '../models/captures';
import type { DailyLimitResult } from '../models/daily-limit';
import { NO_TOKEN, type BoundToken, type PickedProfile } from '../server-change';
import { CaptureWorker, readCaptureSettings } from './capture';
import { InboxWorker } from './inbox';
import { SessionWorker } from './session';
import { SettingsService, type Store } from './settings';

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
  const stores = {
    instanceName: store('default'),
    serverUrl: store(A),
    defaultProfile: store(defaultProfile),
    defaultPipeline: store(''),
    domainAllow: store<string[]>([]),
    domainDeny: store<string[]>([]),
    lookupsEnabled: store(false),
    redactEnabled: store(true),
    redactCustom: store<string[]>([]),
    defaultHighlightStance: store<Stance | null>('neutral'),
    defaultStance: store<Stance | null>(null),
    token: store<BoundToken>(NO_TOKEN),
    activeProfile: store<PickedProfile | null>(null),
  };
  const defaultServerUrl = 'http://localhost:8080';
  const settings = () =>
    readCaptureSettings({
      serverUrl: stores.serverUrl,
      defaultServerUrl,
      defaultProfile: stores.defaultProfile,
      activeProfile: stores.activeProfile,
      defaultPipeline: stores.defaultPipeline,
      rules: {
        domainAllow: stores.domainAllow,
        domainDeny: stores.domainDeny,
        redactEnabled: stores.redactEnabled,
        redactCustom: stores.redactCustom,
      },
    });
  const captures = createCaptureStore({ adapter: createMemoryStorageAdapter(), now: clock.now });
  const sent = async (): Promise<DailyLimitResult> => ({ ok: true });
  const jobs = { submit: sent, retry: async () => undefined, resend: sent };
  const tabInfo = { get: async () => ({ url: PAGE.url, incognito: false }) };
  const capture = new CaptureWorker({
    captures,
    jobs,
    tabs: { ensure: async () => undefined },
    tabInfo,
    content: { extract: async () => PAGE },
    settings,
    server: async () => {
      throw new Error('no server call expected');
    },
    highlightStance: async () => 'neutral',
    isOwner: async () => false,
    now: clock.now,
  });
  const inbox = new InboxWorker({ captures, jobs, tabInfo, settings });
  return {
    stores,
    options: new SettingsService(stores),
    session: new SessionWorker({
      activeProfile: stores.activeProfile,
      defaultProfile: stores.defaultProfile,
      serverUrl: stores.serverUrl,
      defaultServerUrl,
    }),
    /** `profile`: what a sidebar sends as the capture's profile (its cached session read). */
    clip: async (profile?: string) =>
      (await captures.get((await capture.request({ kind: 'page', tabId: TAB, meta: profile ? { profile } : {} })).captureId))
        ?.profile,
    card: async (selection: string) =>
      (
        await captures.get(
          (await capture.stageSelection({ tabId: TAB, url: PAGE.url }, { selection, title: 'A post', stance: null }))
            .captureId,
        )
      )?.profile,
    note: async (profile?: string) =>
      (await captures.get((await inbox.send({ tabId: TAB, content: 'a note', ...(profile ? { profile } : {}) })).captureId))
        ?.profile,
  };
}

describe('session profile across a server change (FR-22)', () => {
  it('pick, change server: the next clip, inbox note and session read fall back to the options default', async () => {
    const w = world('work');
    await w.session.setActiveProfile('client-acme');
    expect(await w.clip()).toBe('client-acme');
    expect(await w.card('first quote')).toBe('client-acme');
    expect(await w.note()).toBe('client-acme');

    await w.options.update({ serverUrl: B });

    expect(await w.clip()).toBe('work');
    expect(await w.card('second quote')).toBe('work');
    expect(await w.note()).toBe('work');
    await expect(w.session.get()).resolves.toEqual({ activeProfile: 'work', defaultProfile: 'work' });
  });

  it('with no options default: no profile at all after the change', async () => {
    const w = world('');
    await w.session.setActiveProfile('client-acme');
    await w.options.update({ serverUrl: B });

    expect(await w.clip()).toBeUndefined();
    expect(await w.card('a quote')).toBeUndefined();
    expect(await w.note()).toBeUndefined();
    await expect(w.session.get()).resolves.toEqual({ activeProfile: null, defaultProfile: null });
  });

  it('back on the first server, the dropped pick does not return', async () => {
    const w = world('work');
    await w.session.setActiveProfile('client-acme');
    await w.options.update({ serverUrl: B });
    await w.options.update({ serverUrl: A });
    expect(await w.clip()).toBe('work');
    await expect(w.session.get()).resolves.toMatchObject({ activeProfile: 'work' });
  });

  it('a sidebar still showing the old pick: its explicit profile is dropped on the new server', async () => {
    const w = world('work');
    await w.session.setActiveProfile('client-acme');
    await w.options.update({ serverUrl: B });

    expect(await w.clip('client-acme')).toBe('work');
    expect(await w.note('client-acme')).toBe('work');
  });

  it('with no options default, the stale explicit profile leaves the capture with none', async () => {
    const w = world('');
    await w.session.setActiveProfile('client-acme');
    await w.options.update({ serverUrl: B });

    expect(await w.clip('client-acme')).toBeUndefined();
    expect(await w.note('client-acme')).toBeUndefined();
  });

  it('an explicit profile equal to the pick or the options default is kept', async () => {
    const w = world('work');
    await w.session.setActiveProfile('client-acme');
    expect(await w.clip('client-acme')).toBe('client-acme');
    expect(await w.note('work')).toBe('work');
    expect(await w.clip('other')).toBe('client-acme');
  });

  it('a pick left in the session area from another server: the card stages without it', async () => {
    const w = world('work');
    await w.session.setActiveProfile('client-acme');
    // The saved server moved without the settings service clearing the pick.
    await w.stores.serverUrl.set(B);
    expect(w.stores.activeProfile.get()).toEqual({ slug: 'client-acme', serverOrigin: A });

    expect(await w.card('a quote')).toBe('work');
    expect(await w.clip()).toBe('work');
  });
});
