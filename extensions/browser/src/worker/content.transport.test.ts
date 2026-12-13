/**
 * The worker's content client over the real @exo/messaging extension
 * transport, against the real content script protocol in a tab.
 */
import { defineMessages } from '@exo/messaging';
import type { PlatformSenderLike, RuntimeLike, TabsLike } from '@exo/messaging';
import { CONTENT_NAMESPACE, serveCardOpener, serveContent, type ContentProtocol } from '../content/protocol';
import { CardGestures } from './card-gestures';
import { contentClient } from './content';
import { contentBus } from './serve';

const EXT_ID = 'abcdefghijklmnopabcdefghijklmnop';
const ORIGIN = `chrome-extension://${EXT_ID}`;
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

describe('contentClient over the extension transport', () => {
  const g = globalThis as { structuredClone?: (v: unknown) => unknown };
  const had = g.structuredClone;
  beforeAll(() => {
    g.structuredClone ??= (v) => JSON.parse(JSON.stringify(v));
  });
  afterAll(() => {
    g.structuredClone = had;
  });

  it('extracts the page in the named tab', async () => {
    document.title = 'Tide pools';
    document.body.innerHTML = '<main><article><h1>Tide pools</h1><p>Tide pools reward patience.</p></article></main>';
    const extension = new Event<Listener>();
    const tab = new Event<Listener>();
    const worker: PlatformSenderLike = { id: EXT_ID, url: `${ORIGIN}/background.js`, origin: ORIGIN };
    const runtime: RuntimeLike = { id: EXT_ID, onMessage: extension, sendMessage: (m) => deliver(extension, m, worker) };
    const tabs: TabsLike = { sendMessage: (tabId, m) => (tabId === 9 ? deliver(tab, m, worker) : Promise.reject(new Error('no tab'))) };
    const inTab: RuntimeLike = {
      id: EXT_ID,
      onMessage: tab,
      sendMessage: (m) => deliver(extension, m, { id: EXT_ID, tab: { id: 9 }, url: 'https://example.com/', frameId: 0 }),
    };
    const off = serveContent(
      defineMessages<ContentProtocol>({ context: 'content-script', runtime: inTab, namespace: CONTENT_NAMESPACE, streams: false }),
      { href: 'https://example.com/tide#top' },
    );
    try {
      const r = await contentClient(contentBus(runtime, tabs), new CardGestures()).extract(9, 'page');
      expect(r).toMatchObject({ kind: 'page', url: 'https://example.com/tide', title: 'Tide pools' });
      expect(r.content).toContain('Tide pools reward patience.');
    } finally {
      off();
    }
  });

  describe('openCard: the gesture asks the tab to open the card for its selection', () => {
    const worker: PlatformSenderLike = { id: EXT_ID, url: `${ORIGIN}/background.js`, origin: ORIGIN };

    /** `open` gets the gesture the request carried and the worker's gestures, to claim it as the card does. */
    function world(open: (gesture: string | undefined, gestures: CardGestures) => Promise<boolean>, timeoutMs = 2_000) {
      const gestures = new CardGestures();
      const extension = new Event<Listener>();
      const tab = new Event<Listener>();
      const sent: { tabId: number; frameId?: number; message: unknown }[] = [];
      const runtime: RuntimeLike = { id: EXT_ID, onMessage: extension, sendMessage: (m) => deliver(extension, m, worker) };
      const tabs: TabsLike = {
        sendMessage: (tabId, m, o) => {
          sent.push({ tabId, frameId: o?.frameId, message: m });
          return tabId === 9 ? deliver(tab, m, worker) : Promise.reject(new Error('no tab'));
        },
      };
      const inTab: RuntimeLike = {
        id: EXT_ID,
        onMessage: tab,
        sendMessage: (m) => deliver(extension, m, { id: EXT_ID, tab: { id: 9 }, url: 'https://example.com/', frameId: 0 }),
      };
      const off = serveCardOpener(
        defineMessages<ContentProtocol>({ context: 'content-script', runtime: inTab, namespace: CONTENT_NAMESPACE, streams: false }),
        { open: (o) => open(o?.gesture, gestures) },
      );
      return { client: contentClient(contentBus(runtime, tabs), gestures, { openCardTimeoutMs: timeoutMs }), sent, gestures, off };
    }

    /** The card as the content script runs it: it opens only once its gesture is claimed. */
    const claiming = (opened: boolean) => async (g: string | undefined, gestures: CardGestures) =>
      opened && g !== undefined && gestures.claim(g, 9);

    it.each([true, false])("answers whether the tab's card opened (%s), from its top frame only", async (opened) => {
      const open = jest.fn(claiming(opened));
      const w = world(open);
      try {
        await expect(w.client.openCard(9)).resolves.toBe(opened);
        expect(open).toHaveBeenCalledTimes(1);
        expect(w.sent.map(({ tabId, frameId }) => ({ tabId, frameId }))).toEqual([{ tabId: 9, frameId: 0 }]);
      } finally {
        w.off();
      }
    });

    it('carries no page data from the worker, only a fresh gesture id', async () => {
      const seen: (string | undefined)[] = [];
      const w = world(async (g, gestures) => (seen.push(g), g !== undefined && gestures.claim(g, 9)));
      try {
        await w.client.openCard(9);
        await w.client.openCard(9);
        expect(JSON.stringify(w.sent[0].message)).not.toMatch(/selection|stance|url|note/i);
        expect(seen).toHaveLength(2);
        expect(typeof seen[0]).toBe('string');
        expect(seen[0]).not.toBe(seen[1]);
      } finally {
        w.off();
      }
    });

    it('card in time: true, so the gesture runs no fallback', async () => {
      const w = world(claiming(true), 50);
      try {
        await expect(w.client.openCard(9)).resolves.toBe(true);
      } finally {
        w.off();
      }
    });

    it('fallback ran (no card in time): false, and the late card is refused its gesture, so it never opens', async () => {
      let late: Promise<boolean> | undefined;
      const w = world(
        (g, gestures) =>
          new Promise<boolean>((resolve) => {
            late = new Promise<boolean>((r) => setTimeout(() => r(gestures.claim(g!, 9)), 80));
            void late.then(resolve);
          }),
        30,
      );
      try {
        await expect(w.client.openCard(9)).resolves.toBe(false);
        await expect(late).resolves.toBe(false);
      } finally {
        w.off();
      }
    });

    it('a card that claimed its gesture in time but answered late still counts: no fallback, no second stage', async () => {
      const w = world(
        (g, gestures) =>
          new Promise<boolean>((resolve) => {
            gestures.claim(g!, 9);
            setTimeout(() => resolve(true), 80);
          }),
        30,
      );
      try {
        await expect(w.client.openCard(9)).resolves.toBe(true);
      } finally {
        w.off();
      }
    });

    it('a card that says it opened without claiming its gesture did not open', async () => {
      const w = world(async () => true);
      try {
        await expect(w.client.openCard(9)).resolves.toBe(false);
      } finally {
        w.off();
      }
    });

    it('a tab with no content script is no card: false, never a rejection', async () => {
      const w = world(claiming(true));
      try {
        await expect(w.client.openCard(5)).resolves.toBe(false);
      } finally {
        w.off();
      }
    });
  });
});
