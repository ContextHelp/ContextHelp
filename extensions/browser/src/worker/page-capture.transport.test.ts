/**
 * @jest-environment node
 */
/**
 * The one worker service a content script reaches: the in-page card's
 * defaults and staging a selection from it. End to end over the real @exo/messaging extension
 * transport, with a runtime fake that stamps senders the way the browser
 * does. Identity comes from the stamped sender only; every other worker
 * service refuses a content script.
 */
import { pageService } from '../services/page';
import { SenderNotAllowed, defineMessages } from '@exo/messaging';
import type { PlatformSenderLike, RuntimeLike } from '@exo/messaging';
import type { MessageBus } from '@exo/types';
import { NO_TOKEN, type PickedProfile } from '../server-change';
import { apiService } from '../services/api';
import { captureService, lookupService } from '../services/contracts';
import { inboxService } from '../services/inbox';
import { pendingService } from '../services/pending';
import { knowledgeService } from '../services/knowledge';
import { navigateService } from '../services/navigate';
import { pageCaptureService } from '../services/page-capture';
import { sessionService } from '../services/session';
import { settingsService } from '../services/settings';
import { ApiService } from './api';
import { CaptureRefused } from '../models/outbound';
import type { ElementDraft, IncludeDraft, NoteDraft, PageDraft, PageSender, SelectionDraft } from './page-staging';
import type { ItemsDraft, UnstageItemsDraft } from '../models/item-draft';
import { CardGestures } from './card-gestures';
import { PageCaptureWorker } from './page-capture';
import { CONTENT_SCRIPTS_ONLY, servePageCapture, servePageServices, serveTokenServices, workerBus } from './serve';
import { SettingsService, type Store } from './settings';
import { memoryGuarded, memorySettings } from './testing/storage';
import { KnowledgeWorker } from './knowledge';

const EXT_ID = 'abcdefghijklmnopabcdefghijklmnop';
const ORIGIN = `chrome-extension://${EXT_ID}`;
const PAGE = 'https://example.com/post';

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

async function deliver(to: Event<Listener>, message: unknown, sender: PlatformSenderLike): Promise<unknown> {
  const wire = JSON.parse(JSON.stringify(message)) as unknown;
  for (const fn of to.fns) {
    const answer = fn(wire, sender);
    if (answer !== undefined) return answer;
  }
  throw new Error('Could not establish connection. Receiving end does not exist.');
}

function fakeRuntime() {
  const extension = new Event<Listener>();
  const from = (sender: PlatformSenderLike): RuntimeLike => ({
    id: EXT_ID,
    onMessage: new Event<Listener>(),
    sendMessage: (m) => deliver(extension, m, sender),
  });
  return {
    worker: (): RuntimeLike => ({
      id: EXT_ID,
      getURL: (p: string) => `${ORIGIN}/${p}`,
      onMessage: extension,
      sendMessage: (m) => deliver(extension, m, {}),
    }),
    contentScript: (tabId = 3, url = `${PAGE}#intro`) =>
      from({ id: EXT_ID, tab: { id: tabId }, url, origin: new URL(url).origin, frameId: 0 }),
    /** Firefox stamps the URL without `origin`. */
    firefoxContentScript: () => from({ id: EXT_ID, tab: { id: 3 }, url: PAGE, frameId: 0 }),
    /** A content script in a child frame of the tab. */
    childFrame: () =>
      from({ id: EXT_ID, tab: { id: 3 }, url: 'https://example.com/embed', origin: 'https://example.com', frameId: 4 }),
    blankFrame: () => from({ id: EXT_ID, tab: { id: 3 }, url: 'about:blank', frameId: 2 }),
    sidePanel: () => from({ id: EXT_ID, url: `${ORIGIN}/sidepanel.html`, origin: ORIGIN }),
    otherExtension: () =>
      from({ id: 'zyxwvutsrqponmlkzyxwvutsrqponmlk', url: 'chrome-extension://zyxwvutsrqponmlkzyxwvutsrqponmlk/bg.js' }),
  };
}

const callerBus = (context: 'content-script' | 'sidepanel', runtime: RuntimeLike) =>
  defineMessages({ context, runtime, streams: false, defaultTimeoutMs: 200, defaultMaxReplays: 0 }) as unknown as MessageBus;

function store<T>(value: T): Store<T> {
  return { ready: Promise.resolve(), get: () => value, set: async () => undefined };
}

const DRAFT: SelectionDraft = {
  selection: 'first quote',
  title: 'A post',
  anchor: { exact: 'first quote', prefix: 'before ', suffix: ' after' },
  stance: 'agree',
  note: 'mine',
};

describe('page capture service over the extension transport', () => {
  let rt: ReturnType<typeof fakeRuntime>;
  let staged: {
    from: PageSender;
    draft: SelectionDraft | ElementDraft | PageDraft | NoteDraft | IncludeDraft | ItemsDraft | UnstageItemsDraft;
  }[];
  let asked: PageSender[];
  let refuse: Error | undefined;
  /** Every call any page or token service received. */
  let reached: string[];
  let gestures: CardGestures;
  const offs: (() => void)[] = [];

  beforeEach(() => {
    rt = fakeRuntime();
    staged = [];
    asked = [];
    refuse = undefined;
    reached = [];
    gestures = new CardGestures();
    const bus = workerBus(rt.worker());
    const capture = {
      async stageSelection(from: PageSender, draft: SelectionDraft) {
        if (refuse) throw refuse;
        staged.push({ from, draft });
        return { captureId: `c${staged.length}` };
      },
      async stageElement(from: PageSender, draft: ElementDraft) {
        if (refuse) throw refuse;
        staged.push({ from, draft });
        return { captureId: `c${staged.length}` };
      },
      async stagePage(from: PageSender, draft: PageDraft) {
        if (refuse) throw refuse;
        staged.push({ from, draft });
        return { captureId: `c${staged.length}` };
      },
      async stageNote(from: PageSender, draft: NoteDraft) {
        if (refuse) throw refuse;
        staged.push({ from, draft });
        return { captureId: `c${staged.length}` };
      },
      async include(from: PageSender, draft: IncludeDraft) {
        if (refuse) throw refuse;
        staged.push({ from, draft });
        return { captureId: `c${staged.length}` };
      },
      async stageItems(from: PageSender, draft: ItemsDraft) {
        if (refuse) throw refuse;
        staged.push({ from, draft });
        return { captureIds: [`c${staged.length}`], refused: { domain: 0 }, embedding: null };
      },
      async selectionDefaults(from: PageSender) {
        if (refuse) throw refuse;
        asked.push(from);
        // More than the card may see: the service must pass on the stance, owner and stance style only.
        return {
          stance: 'lean-agree' as const,
          owner: true,
          stanceStyle: 'face' as const,
          profile: 'research',
          capturedAt: '2026-03-02T10:00:00Z',
          serverUrl: 'http://kb.test',
          domainDeny: ['x.test'],
        };
      },
    };
    const record = <T extends object>(name: string, impl: T): T =>
      new Proxy(impl, {
        get(target, prop, recv) {
          const v = Reflect.get(target, prop, recv) as unknown;
          if (typeof v !== 'function') return v;
          return (...a: unknown[]) => {
            reached.push(`${name}.${String(prop)}`);
            return (v as (...x: unknown[]) => unknown).apply(target, a);
          };
        },
      });
    const settings = new SettingsService({
      settings: memorySettings({ serverUrl: 'http://kb.test' }),
      token: store(NO_TOKEN),
      activeProfile: store<PickedProfile | null>(null),
    });
    const pageCapture = {
      request: async () => ({ captureId: 'x' }),
      submit: async () => undefined,
      retry: async () => undefined,
      list: async () => [],
      resend: async () => undefined,
      discard: async () => undefined,
      recent: async () => [],
      pick: async () => ({ selector: '', url: '', title: '', preview: '', label: '' }),
      selection: async () => null,
      stopPick: async () => undefined,
    };
    offs.push(
      servePageCapture(
        bus,
        new PageCaptureWorker(capture, gestures, {
          async unstage(from: PageSender, draft: UnstageItemsDraft) {
            if (refuse) throw refuse;
            staged.push({ from, draft });
            return { removed: draft.captureIds.length };
          },
        }),
      ),
      servePageServices(bus, {
        capture: record('capture', pageCapture),
        lookup: record('lookup', {
          forUrl: async () => null,
          invalidate: async () => undefined,
          status: async () => 'off' as const,
        }),
        knowledge: record('knowledge', new KnowledgeWorker({ connect: () => Promise.reject(new Error('no server')), profile: async () => '' })),
        navigate: record('navigate', { navigate: async () => undefined }),
        inbox: record('inbox', { send: async () => ({ captureId: 'x' }) }),
        related: record('related', { forDraft: async () => ({ status: 'off' as const, reason: 'lookups' as const }) }),
        session: record('session', {
          get: async () => ({ activeProfile: null, defaultProfile: { status: 'ok' as const, value: '' }, server: null }),
          setActiveProfile: async () => ({ activeProfile: null, defaultProfile: { status: 'ok' as const, value: '' }, server: null }),
        }),
        pending: record('pending', {
          forTab: async () => null,
          carry: async () => undefined,
          capture: async () => ({ count: 0 }),
          discardAll: async () => undefined,
          remove: async () => undefined,
          selectAllItems: async () => undefined,
        }),
        page: record('page', {
          view: async () => ({ blocked: 'no-tab' as const }),
          related: async () => ({ items: [] }),
          captures: async () => ({ blocked: 'no-tab' as const }),
          stanceSpread: async () => ({ blocked: 'no-tab' as const }),
          uiLink: async () => null,
        }),
        sidepanel: record('sidepanel', { showSearch: async () => undefined }),
      }),
      serveTokenServices(bus, {
        settings: record('settings', settings),
        api: record(
          'api',
          new ApiService({
            serverUrl: memoryGuarded('serverUrl', 'http://kb.test'),
            token: store(NO_TOKEN),
            rules: {
              domainAllow: memoryGuarded<string[]>('domainAllow', []),
              domainDeny: memoryGuarded<string[]>('domainDeny', []),
              redactPreset: memoryGuarded('redactPreset', 'default' as const),
              redactCustom: memoryGuarded<string[]>('redactCustom', []),
            },
          }),
        ),
      }),
    );
  });
  afterEach(() => {
    while (offs.length) offs.pop()?.();
  });

  const pageCaptureFrom = (runtime: RuntimeLike, context: 'content-script' | 'sidepanel' = 'content-script') =>
    pageCaptureService.get({ bus: callerBus(context, runtime), timeoutMs: 200 });

  it('is guarded by the content-scripts policy', () => {
    expect(CONTENT_SCRIPTS_ONLY).toBe('content-scripts');
  });

  it('stages for the sender: its tab and document URL, as the browser stamped them', async () => {
    await expect(pageCaptureFrom(rt.contentScript()).stageSelection(DRAFT)).resolves.toEqual({ captureId: 'c1' });
    expect(staged).toEqual([{ from: { tabId: 3, url: `${PAGE}#intro` }, draft: DRAFT }]);
  });

  it('serves a Firefox content script, which carries a URL and no origin', async () => {
    await pageCaptureFrom(rt.firefoxContentScript()).stageSelection(DRAFT);
    expect(staged.map((s) => s.from)).toEqual([{ tabId: 3, url: PAGE }]);
  });

  it('ignores a tabId and url spoofed into the message', async () => {
    const spoofed = { ...DRAFT, tabId: 99, url: 'https://bank.example/account', tab: { id: 99 } } as SelectionDraft;
    await pageCaptureFrom(rt.contentScript(7, 'https://news.example/a')).stageSelection(spoofed);
    expect(staged).toHaveLength(1);
    expect(staged[0].from).toEqual({ tabId: 7, url: 'https://news.example/a' });
    // The worker drops the draft's unknown fields (capture.test.ts).
  });

  it('a refusal reaches the card as itself, by name, and nothing is staged', async () => {
    refuse = new CaptureRefused('incognito');
    const err = await pageCaptureFrom(rt.contentScript()).stageSelection(DRAFT).catch((e: unknown) => e);
    expect(err).toMatchObject({ name: 'CaptureRefused', message: 'Private windows are not captured.' });
    expect(staged).toEqual([]);
  });

  it.each([
    ['a content script in a child frame', 'childFrame'],
    ['a content script in an about:blank frame', 'blankFrame'],
  ] as const)('refuses %s: the card lives in the top frame; nothing staged', async (_, who) => {
    const err = await pageCaptureFrom(rt[who]()).stageSelection(DRAFT).catch((e: unknown) => e);
    expect(err).toMatchObject({ name: 'CaptureRefused' });
    expect(staged).toEqual([]);
  });

  it.each([
    ['the side panel', 'sidePanel', 'sidepanel'],
    ['another extension', 'otherExtension', 'content-script'],
  ] as const)('refuses %s: extension pages stage through the capture service', async (_, who, ctx) => {
    await expect(pageCaptureFrom(rt[who](), ctx).stageSelection(DRAFT)).rejects.toBeInstanceOf(SenderNotAllowed);
    expect(staged).toEqual([]);
  });

  it('defaults: the highlight stance, owner, stance style, profile name and captured-before time only, for the sender', async () => {
    const d = await pageCaptureFrom(rt.contentScript()).defaults();
    expect(d).toStrictEqual({
      stance: 'lean-agree',
      owner: true,
      stanceStyle: 'face',
      profile: 'research',
      capturedAt: '2026-03-02T10:00:00Z',
    });
    expect(asked).toEqual([{ tabId: 3, url: `${PAGE}#intro` }]);
  });

  describe("defaults for a gesture's card: the worker's open request, claimed once", () => {
    it('a card for a gesture the worker holds for this tab opens; the worker sees the claim', async () => {
      const g = gestures.issue(3);
      await expect(pageCaptureFrom(rt.contentScript()).defaults({ gesture: g })).resolves.toStrictEqual({
        stance: 'lean-agree',
        owner: true,
        stanceStyle: 'face',
        profile: 'research',
        capturedAt: '2026-03-02T10:00:00Z',
      });
      expect(gestures.settle(g)).toBe(true);
    });

    it('a gesture the worker gave up on (its fallback ran): refused by name, no defaults', async () => {
      const g = gestures.issue(3);
      expect(gestures.settle(g)).toBe(false);
      const err = await pageCaptureFrom(rt.contentScript()).defaults({ gesture: g }).catch((e: unknown) => e);
      expect(err).toMatchObject({ name: 'CardTooLate' });
      expect(err).not.toHaveProperty('stance');
    });

    it("another tab's gesture, or one never issued, is refused", async () => {
      const g = gestures.issue(5);
      for (const gesture of [g, 'never-issued']) {
        const err = await pageCaptureFrom(rt.contentScript()).defaults({ gesture }).catch((e: unknown) => e);
        expect(err).toMatchObject({ name: 'CardTooLate' });
      }
      // Tab 5 can still claim its own.
      await expect(pageCaptureFrom(rt.contentScript(5)).defaults({ gesture: g })).resolves.toMatchObject({ stance: 'lean-agree' });
    });

    it('a gesture claims once: a second card for it is refused', async () => {
      const g = gestures.issue(3);
      await pageCaptureFrom(rt.contentScript()).defaults({ gesture: g });
      const err = await pageCaptureFrom(rt.contentScript()).defaults({ gesture: g }).catch((e: unknown) => e);
      expect(err).toMatchObject({ name: 'CardTooLate' });
    });

    it.each<[string, unknown]>([
      ['a gesture that is not text', { gesture: 7 }],
      ['an over-long gesture', { gesture: 'g'.repeat(200) }],
      ['a request that is not an object', 'g-1'],
    ])('%s: TypeError, nothing answered', async (_, request) => {
      const err = await pageCaptureFrom(rt.contentScript())
        .defaults(request as { gesture?: string })
        .catch((e: unknown) => e);
      expect(err).toMatchObject({ name: 'TypeError' });
    });

    it('a refused page does not use up the gesture', async () => {
      const g = gestures.issue(3);
      refuse = new CaptureRefused('incognito');
      await expect(pageCaptureFrom(rt.contentScript()).defaults({ gesture: g })).rejects.toMatchObject({ name: 'CaptureRefused' });
      expect(gestures.settle(g)).toBe(false);
    });
  });

  it('defaults: a refused page gets the refusal by name, not the defaults', async () => {
    refuse = new CaptureRefused('incognito');
    const err = await pageCaptureFrom(rt.contentScript()).defaults().catch((e: unknown) => e);
    expect(err).toMatchObject({ name: 'CaptureRefused', message: 'Private windows are not captured.' });
    expect(err).not.toHaveProperty('stance');
  });

  it.each([
    ['a content script in a child frame', 'childFrame'],
    ['a content script in an about:blank frame', 'blankFrame'],
  ] as const)('defaults: refuses %s and asks nothing', async (_, who) => {
    const err = await pageCaptureFrom(rt[who]()).defaults().catch((e: unknown) => e);
    expect(err).toMatchObject({ name: 'CaptureRefused' });
    expect(asked).toEqual([]);
  });

  it.each([
    ['the side panel', 'sidePanel', 'sidepanel'],
    ['another extension', 'otherExtension', 'content-script'],
  ] as const)('defaults: refuses %s; nothing answered', async (_, who, ctx) => {
    await expect(pageCaptureFrom(rt[who](), ctx).defaults()).rejects.toBeInstanceOf(SenderNotAllowed);
    expect(asked).toEqual([]);
  });

  describe('capture-mode staging: Pick element, Whole page, Note, Pick items; the preview\'s include anyway', () => {
    const CALLS: [string, (p: ReturnType<typeof pageCaptureFrom>) => Promise<unknown>, object][] = [
      ['stageElement', (p) => p.stageElement({ selector: 'main > table', stance: 'agree' }), { selector: 'main > table', stance: 'agree' }],
      ['stagePage', (p) => p.stagePage({ stance: null, note: 'n' }), { stance: null, note: 'n' }],
      ['stageNote', (p) => p.stageNote({ text: 'remember', stance: 'neutral' }), { text: 'remember', stance: 'neutral' }],
      ['include', (p) => p.include({ selector: 'div.ad-slot' }), { selector: 'div.ad-slot' }],
      [
        'stageItems',
        (p) => p.stageItems({ items: [{ content: 'An item', fields: { title: 'An item' } }], stance: null }),
        { items: [{ content: 'An item', fields: { title: 'An item' } }], stance: null },
      ],
      ['unstageItems', (p) => p.unstageItems({ captureIds: ['c9'] }), { captureIds: ['c9'] }],
    ];

    it.each(CALLS)('%s stages for the sender: its tab and document URL', async (_, call, draft) => {
      await expect(call(pageCaptureFrom(rt.contentScript()))).resolves.toBeTruthy();
      expect(staged).toEqual([{ from: { tabId: 3, url: `${PAGE}#intro` }, draft }]);
    });

    it.each(CALLS)('%s ignores a tabId and url spoofed into the message', async (name) => {
      const p = pageCaptureFrom(rt.contentScript(7, 'https://news.example/a')) as unknown as Record<string, (d: object) => Promise<unknown>>;
      await p[name]({ ...CALLS.find((c) => c[0] === name)![2], tabId: 99, url: 'https://bank.example/' });
      expect(staged[0].from).toEqual({ tabId: 7, url: 'https://news.example/a' });
    });

    it.each(CALLS.flatMap(([name, call]) => [
      [name, 'a child frame', 'childFrame', call] as const,
      [name, 'an about:blank frame', 'blankFrame', call] as const,
    ]))('%s refuses %s: capture mode lives in the top frame; nothing staged', async (_, _who, who, call) => {
      await expect(call(pageCaptureFrom(rt[who]()))).rejects.toMatchObject({ name: 'CaptureRefused' });
      expect(staged).toEqual([]);
    });

    it.each(CALLS.flatMap(([name, call]) => [
      [name, 'the side panel', 'sidePanel', 'sidepanel', call] as const,
      [name, 'another extension', 'otherExtension', 'content-script', call] as const,
    ]))('%s refuses %s', async (_, _who, who, ctx, call) => {
      await expect(call(pageCaptureFrom(rt[who](), ctx))).rejects.toBeInstanceOf(SenderNotAllowed);
      expect(staged).toEqual([]);
    });

    it.each(CALLS)('%s: a refusal reaches the page by name', async (_, call) => {
      refuse = new CaptureRefused('server');
      await expect(call(pageCaptureFrom(rt.contentScript()))).rejects.toMatchObject({ name: 'CaptureRefused' });
      expect(staged).toEqual([]);
    });
  });

  it('has eight methods: anything else is refused like a missing one', async () => {
    const proxy = pageCaptureFrom(rt.contentScript()) as unknown as Record<string, (...a: unknown[]) => Promise<unknown>>;
    const others = ['list', 'retry', 'submit', 'request', 'stage', 'selectionDefaults', 'settings', 'includeTarget', 'unmark', 'discard'];
    for (const m of [...others, 'unstage', 'stageItemsAll', 'constructor']) {
      await expect(proxy[m]()).rejects.toBeTruthy();
    }
    expect(staged).toEqual([]);
    expect(asked).toEqual([]);
  });

  const OTHER: [string, string, (bus: MessageBus) => Record<string, (...a: unknown[]) => Promise<unknown>>][] = [
    ['capture', 'list', (bus) => captureService.get({ bus, timeoutMs: 200 }) as never],
    ['capture', 'retry', (bus) => captureService.get({ bus, timeoutMs: 200 }) as never],
    ['capture', 'submit', (bus) => captureService.get({ bus, timeoutMs: 200 }) as never],
    ['capture', 'request', (bus) => captureService.get({ bus, timeoutMs: 200 }) as never],
    ['lookup', 'forUrl', (bus) => lookupService.get({ bus, timeoutMs: 200 }) as never],
    ['knowledge', 'search', (bus) => knowledgeService.get({ bus, timeoutMs: 200 }) as never],
    ['navigate', 'navigate', (bus) => navigateService.get({ bus, timeoutMs: 200 }) as never],
    ['inbox', 'send', (bus) => inboxService.get({ bus, timeoutMs: 200 }) as never],
    ['session', 'get', (bus) => sessionService.get({ bus, timeoutMs: 200 }) as never],
    ['session', 'setActiveProfile', (bus) => sessionService.get({ bus, timeoutMs: 200 }) as never],
    ['pending', 'forTab', (bus) => pendingService.get({ bus, timeoutMs: 200 }) as never],
    ['pending', 'capture', (bus) => pendingService.get({ bus, timeoutMs: 200 }) as never],
    ['pending', 'discardAll', (bus) => pendingService.get({ bus, timeoutMs: 200 }) as never],
    ['pending', 'remove', (bus) => pendingService.get({ bus, timeoutMs: 200 }) as never],
    ['pending', 'selectAllItems', (bus) => pendingService.get({ bus, timeoutMs: 200 }) as never],
    ['settings', 'get', (bus) => settingsService.get({ bus, timeoutMs: 200 }) as never],
    ['settings', 'update', (bus) => settingsService.get({ bus, timeoutMs: 200 }) as never],
    ['api', 'tags', (bus) => apiService.get({ bus, timeoutMs: 200 }) as never],
    ['page', 'captures', (bus) => pageService.get({ bus, timeoutMs: 200 }) as never],
    ['page', 'stanceSpread', (bus) => pageService.get({ bus, timeoutMs: 200 }) as never],
  ];

  it.each(OTHER)('a content script cannot call %s.%s', async (_, method, get) => {
    const proxy = get(callerBus('content-script', rt.contentScript()));
    await expect(proxy[method]({ token: 'attacker' })).rejects.toBeInstanceOf(SenderNotAllowed);
    expect(reached).toEqual([]);
  });
});
