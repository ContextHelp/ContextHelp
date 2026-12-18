/**
 * The sender check, end to end over the real @exo/messaging extension
 * transport. A minimal chrome.runtime / chrome.tabs fake stamps platform
 * senders the way Chrome does; the transport derives `trusted` and `tabId`
 * from them, and serveContent decides.
 */
import { defineMessages } from '@exo/messaging';
import type { PlatformSenderLike, RuntimeLike, TabsLike } from '@exo/messaging';
import {
  CONTENT_EXTRACT,
  CONTENT_ITEMS,
  CONTENT_NAMESPACE,
  CONTENT_SELECTION,
  CONTENT_UNMARK,
  MAX_SELECTION_PREVIEW,
  serveContent,
  serveItems,
  serveSelection,
  serveUnmark,
  UntrustedSender,
} from './protocol';
import type { ContentProtocol } from './protocol';

declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, enc: 'utf8'): string };
const { join } = require('node:path') as { join(...parts: string[]): string };

const EXT_ID = 'abcdefghijklmnopabcdefghijklmnop';
const EXT_ORIGIN = `chrome-extension://${EXT_ID}`;
const PAGE_TAB = 3;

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

/** First listener that answers wins, as with Chrome's one-shot messaging. */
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
 * Chrome's routing: runtime.sendMessage reaches extension contexts (worker,
 * pages), never content scripts; tabs.sendMessage reaches one tab's content
 * scripts and only exists in extension contexts. The receiver sees the
 * sender Chrome stamps, never one the caller chose.
 */
function fakeChrome() {
  const extension = new Event<Listener>();
  const tabListeners = new Map<number, Event<Listener>>();
  const inTab = (tabId: number) => {
    let ev = tabListeners.get(tabId);
    if (!ev) tabListeners.set(tabId, (ev = new Event<Listener>()));
    return ev;
  };
  const extensionContext = (sender: PlatformSenderLike, id = EXT_ID): { runtime: RuntimeLike; tabs: TabsLike } => ({
    runtime: { id, onMessage: extension, sendMessage: (m) => deliver(extension, m, sender) },
    tabs: { sendMessage: (tabId, m) => deliver(inTab(tabId), m, sender) },
  });
  return {
    /** A content script in `tabId`: runtime only, no chrome.tabs. */
    contentScript: (tabId: number): RuntimeLike => ({
      id: EXT_ID,
      onMessage: inTab(tabId),
      sendMessage: (m) =>
        deliver(extension, m, { id: EXT_ID, tab: { id: tabId }, url: `https://tab-${tabId}.test/`, frameId: 0 }),
    }),
    worker: () => extensionContext({ id: EXT_ID, url: `${EXT_ORIGIN}/background.js`, origin: EXT_ORIGIN }),
    /** Side panel, popup: an extension page outside any tab. */
    pageOutsideTab: () => extensionContext({ id: EXT_ID, url: `${EXT_ORIGIN}/sidepanel.html`, origin: EXT_ORIGIN }),
    /** Options page opened in a tab: Chrome stamps sender.tab. */
    pageInTab: (tabId: number) =>
      extensionContext({ id: EXT_ID, url: `${EXT_ORIGIN}/options.html`, origin: EXT_ORIGIN, tab: { id: tabId } }),
    /** Another extension holding chrome.tabs. */
    otherExtension: () =>
      extensionContext({ id: 'zyxwvutsrqponmlkzyxwvutsrqponmlk', url: 'chrome-extension://other/bg.js' }),
    /** Raw delivery into a tab with a given platform sender. */
    deliverToTab: (tabId: number, m: unknown, sender: PlatformSenderLike) => deliver(inTab(tabId), m, sender),
  };
}

const bus = (opts: { context: 'background' | 'content-script' | 'sidepanel'; runtime: RuntimeLike; tabs?: TabsLike }) =>
  defineMessages<ContentProtocol>({
    ...opts,
    namespace: CONTENT_NAMESPACE,
    streams: false,
    defaultTimeoutMs: 500,
    defaultMaxReplays: 0,
  });

describe('serveContent over the extension transport', () => {
  const g = globalThis as { structuredClone?: (v: unknown) => unknown };
  const had = g.structuredClone;
  let served = 0;
  let chrome: ReturnType<typeof fakeChrome>;
  let off: () => void;

  beforeAll(() => {
    g.structuredClone ??= (v) => JSON.parse(JSON.stringify(v));
  });
  afterAll(() => {
    g.structuredClone = had;
  });

  beforeEach(() => {
    document.documentElement.innerHTML = readFileSync(join(__dirname, '../../tests/fixtures/article.html'), 'utf8');
    served = 0;
    chrome = fakeChrome();
    const loc = {
      get href() {
        served += 1;
        return 'https://example.com/posts/tide-pools';
      },
    };
    off = serveContent(bus({ context: 'content-script', runtime: chrome.contentScript(PAGE_TAB) }), loc);
  });
  afterEach(() => off());

  it('accepts the worker', async () => {
    const worker = bus({ context: 'background', ...chrome.worker() });
    const r = await worker.send(CONTENT_EXTRACT, { kind: 'page' }, { target: { tabId: PAGE_TAB } });
    expect(r.content).toContain('Tide pools reward');
    expect(served).toBe(1);
  });

  it('refuses an extension page that lives in a tab', async () => {
    const page = bus({ context: 'sidepanel', ...chrome.pageInTab(9) });
    await expect(page.send(CONTENT_EXTRACT, { kind: 'page' }, { target: { tabId: PAGE_TAB } })).rejects.toThrow(
      /extension worker only/,
    );
    expect(served).toBe(0);
  });

  it('refuses another extension', async () => {
    const other = bus({ context: 'background', ...chrome.otherExtension() });
    await expect(other.send(CONTENT_EXTRACT, { kind: 'page' }, { target: { tabId: PAGE_TAB } })).rejects.toThrow(
      /extension worker only/,
    );
    expect(served).toBe(0);
  });

  it("another tab's content script cannot reach this tab", async () => {
    const other = bus({ context: 'content-script', runtime: chrome.contentScript(7) });
    // No chrome.tabs in a content script: tab targeting is unavailable.
    await expect(other.send(CONTENT_EXTRACT, { kind: 'page' }, { target: { tabId: PAGE_TAB } })).rejects.toThrow(
      /tabs API/,
    );
    // runtime.sendMessage reaches extension contexts only, not tab 3.
    await expect(other.send(CONTENT_EXTRACT, { kind: 'page' })).rejects.toThrow();
    expect(served).toBe(0);
  });

  it('refuses a request stamped with a content-script sender', async () => {
    // Were a content script's request ever relayed into this tab, Chrome
    // would stamp its tab: the tabId alone refuses it.
    const envelope = await captureEnvelope();
    const answer = (await chrome.deliverToTab(PAGE_TAB, envelope, {
      id: EXT_ID,
      tab: { id: 7 },
      url: 'https://tab-7.test/',
      frameId: 0,
    })) as { ok: boolean; err?: { message: string } };
    expect(answer.ok).toBe(false);
    expect(answer.err?.message).toMatch(/extension worker only/);
    expect(served).toBe(0);
  });

  it('ignores page postMessage carrying a wire envelope', async () => {
    const envelope = await captureEnvelope();
    window.postMessage(envelope, '*');
    await new Promise((r) => setTimeout(r, 20));
    expect(served).toBe(0);
  });

  /** A genuine request envelope, as the worker's bus puts it on the wire. */
  async function captureEnvelope(): Promise<unknown> {
    let seen: unknown;
    const tap = bus({
      context: 'background',
      runtime: { id: EXT_ID, onMessage: new Event<Listener>(), sendMessage: async () => undefined },
      tabs: {
        sendMessage: async (_tab, m) => {
          seen = m;
          throw new Error('captured');
        },
      },
    });
    await tap.send(CONTENT_EXTRACT, { kind: 'page' }, { target: { tabId: PAGE_TAB } }).catch(() => undefined);
    return seen;
  }
});

describe('content.unmark over the extension transport: extension contexts only, never a content script or a web page', () => {
  const g = globalThis as { structuredClone?: (v: unknown) => unknown };
  const had = g.structuredClone;
  let chrome: ReturnType<typeof fakeChrome>;
  let marked: Set<string>;
  let off: () => void;

  beforeAll(() => {
    g.structuredClone ??= (v) => JSON.parse(JSON.stringify(v));
  });
  afterAll(() => {
    g.structuredClone = had;
  });

  beforeEach(() => {
    chrome = fakeChrome();
    marked = new Set(['c1', 'c2', 'c3']);
    off = serveUnmark(bus({ context: 'content-script', runtime: chrome.contentScript(PAGE_TAB) }), {
      remove: (id) => marked.delete(id),
    });
  });
  afterEach(() => off());

  it('the worker clears the marks of exactly the given captures and learns how many went', async () => {
    const worker = bus({ context: 'background', ...chrome.worker() });
    const r = await worker.send(CONTENT_UNMARK, { captureIds: ['c1', 'c3', 'gone'] }, { target: { tabId: PAGE_TAB } });
    expect(r).toEqual({ removed: 2 });
    expect([...marked]).toEqual(['c2']);
  });

  it('an extension page outside a tab (the side panel) is the extension too: accepted', async () => {
    const panel = bus({ context: 'sidepanel', ...chrome.pageOutsideTab() });
    await expect(panel.send(CONTENT_UNMARK, { captureIds: ['c2'] }, { target: { tabId: PAGE_TAB } })).resolves.toEqual({
      removed: 1,
    });
    expect([...marked]).toEqual(['c1', 'c3']);
  });

  it.each([
    ['an extension page in a tab', () => bus({ context: 'sidepanel', ...chrome.pageInTab(9) })],
    ['another extension', () => bus({ context: 'background', ...chrome.otherExtension() })],
  ])('refuses %s; no mark is cleared', async (_, caller) => {
    await expect(caller().send(CONTENT_UNMARK, { captureIds: ['c1'] }, { target: { tabId: PAGE_TAB } })).rejects.toThrow();
    expect(marked.size).toBe(3);
  });

  it("another tab's content script cannot reach this tab: no tabs API, and runtime messages reach extension contexts only", async () => {
    const other = bus({ context: 'content-script', runtime: chrome.contentScript(7) });
    await expect(other.send(CONTENT_UNMARK, { captureIds: ['c1'] }, { target: { tabId: PAGE_TAB } })).rejects.toThrow(
      /tabs API/,
    );
    await expect(other.send(CONTENT_UNMARK, { captureIds: ['c1'] })).rejects.toThrow();
    expect(marked.size).toBe(3);
  });

  it("refuses a content script's request, as stamped by the browser", async () => {
    const answer = (await chrome.deliverToTab(PAGE_TAB, await unmarkEnvelope(), {
      id: EXT_ID,
      tab: { id: 7 },
      url: 'https://tab-7.test/',
      frameId: 0,
    })) as { ok: boolean; err?: { message: string } };
    expect(answer.ok).toBe(false);
    expect(answer.err?.message).toMatch(/extension worker only/);
    expect(marked.size).toBe(3);
  });

  it("ignores a web page's postMessage carrying a genuine unmark envelope", async () => {
    window.postMessage(await unmarkEnvelope(), '*');
    await new Promise((r) => setTimeout(r, 20));
    expect(marked.size).toBe(3);
  });

  /** A genuine unmark envelope, as the worker's bus puts it on the wire. */
  async function unmarkEnvelope(): Promise<unknown> {
    let seen: unknown;
    const tap = bus({
      context: 'background',
      runtime: { id: EXT_ID, onMessage: new Event<Listener>(), sendMessage: async () => undefined },
      tabs: {
        sendMessage: async (_tab, m) => {
          seen = m;
          throw new Error('captured');
        },
      },
    });
    await tap.send(CONTENT_UNMARK, { captureIds: ['c1'] }, { target: { tabId: PAGE_TAB } }).catch(() => undefined);
    return seen;
  }

  it('a request that is not a list of ids clears nothing', async () => {
    const worker = bus({ context: 'background', ...chrome.worker() });
    for (const data of [{ captureIds: 'c1' }, { captureIds: [1, 2] }, {}]) {
      await expect(worker.send(CONTENT_UNMARK, data as never, { target: { tabId: PAGE_TAB } })).resolves.toEqual({ removed: 0 });
    }
    expect(marked.size).toBe(3);
  });
});

describe('content.items over the extension transport: the sidebar\'s yes reaches the picker', () => {
  const g = globalThis as { structuredClone?: (v: unknown) => unknown };
  const had = g.structuredClone;
  let chrome: ReturnType<typeof fakeChrome>;
  let asked: unknown[];
  let off: () => void;

  beforeAll(() => {
    g.structuredClone ??= (v) => JSON.parse(JSON.stringify(v));
  });
  afterAll(() => {
    g.structuredClone = had;
  });

  beforeEach(() => {
    chrome = fakeChrome();
    asked = [];
    off = serveItems(bus({ context: 'content-script', runtime: chrome.contentScript(PAGE_TAB) }), {
      scope: () => ({ selected: 1, onPage: 51 }),
      selectAll: async (opts) => {
        asked.push(opts);
        return { selected: 51, onPage: 51 };
      },
    });
  });
  afterEach(() => off());

  it.each<[string, unknown, boolean]>([
    ['confirmed', { op: 'all', confirmed: true }, true],
    ['not confirmed', { op: 'all' }, false],
    ['a confirmed flag that is not true', { op: 'all', confirmed: 'yes' }, false],
  ])('all, %s: the picker is told whether the user already said yes', async (_, request, confirmed) => {
    const worker = bus({ context: 'background', ...chrome.worker() });
    await expect(worker.send(CONTENT_ITEMS, request as never, { target: { tabId: PAGE_TAB } })).resolves.toEqual({ selected: 51, onPage: 51 });
    expect(asked).toEqual([{ confirmed }]);
  });
});


describe('content.selection over the extension transport: a bounded preview of the selection, to the worker only', () => {
  const g = globalThis as { structuredClone?: (v: unknown) => unknown };
  const had = g.structuredClone;
  let chrome: ReturnType<typeof fakeChrome>;
  let selected: string;
  let off: () => void;

  beforeAll(() => {
    g.structuredClone ??= (v) => JSON.parse(JSON.stringify(v));
  });
  afterAll(() => {
    g.structuredClone = had;
  });
  beforeEach(() => {
    chrome = fakeChrome();
    selected = '';
    off = serveSelection(bus({ context: 'content-script', runtime: chrome.contentScript(PAGE_TAB) }), () => selected);
  });
  afterEach(() => off());

  it('answers the selected text and its length', async () => {
    selected = 'Reading slowly is a habit.';
    const worker = bus({ context: 'background', ...chrome.worker() });
    await expect(worker.send(CONTENT_SELECTION, {}, { target: { tabId: PAGE_TAB } })).resolves.toEqual({
      text: 'Reading slowly is a habit.',
      length: 26,
    });
  });

  it('answers nothing selected as empty text', async () => {
    const worker = bus({ context: 'background', ...chrome.worker() });
    await expect(worker.send(CONTENT_SELECTION, {}, { target: { tabId: PAGE_TAB } })).resolves.toEqual({ text: '', length: 0 });
  });

  it('a long selection: the preview stops at the limit, the length counts every character', async () => {
    selected = '😀'.repeat(MAX_SELECTION_PREVIEW + 10);
    const worker = bus({ context: 'background', ...chrome.worker() });
    const answer = (await worker.send(CONTENT_SELECTION, {}, { target: { tabId: PAGE_TAB } })) as { text: string; length: number };
    expect(Array.from(answer.text)).toHaveLength(MAX_SELECTION_PREVIEW);
    expect(answer.text).toBe('😀'.repeat(MAX_SELECTION_PREVIEW));
    expect(answer.length).toBe(MAX_SELECTION_PREVIEW + 10);
  });

  it('only the worker is answered: a content-script or untrusted sender is refused', async () => {
    selected = 'private';
    const handlers: Array<(m: unknown) => Promise<unknown>> = [];
    const fake = { onMessage: (_t: string, h: (m: unknown) => Promise<unknown>) => (handlers.push(h), () => {}) };
    serveSelection(fake as never, () => selected);
    const call = (sender: object) => handlers[0]({ data: {}, sender });
    await expect(call({ context: 'content-script', trusted: true, tabId: 7 })).rejects.toBeInstanceOf(UntrustedSender);
    await expect(call({ context: 'background', trusted: false })).rejects.toBeInstanceOf(UntrustedSender);
    await expect(call({ context: 'background', trusted: true })).resolves.toEqual({ text: 'private', length: 7 });
  });
});
