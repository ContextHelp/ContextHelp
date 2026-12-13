/**
 * The worker's content client over the real @exo/messaging extension
 * transport, against the real content script protocol in a tab.
 */
import { defineMessages } from '@exo/messaging';
import type { PlatformSenderLike, RuntimeLike, TabsLike } from '@exo/messaging';
import { CONTENT_NAMESPACE, serveContent, type ContentProtocol } from '../content/protocol';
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
      const r = await contentClient(contentBus(runtime, tabs)).extract(9, 'page');
      expect(r).toMatchObject({ kind: 'page', url: 'https://example.com/tide', title: 'Tide pools' });
      expect(r.content).toContain('Tide pools reward patience.');
    } finally {
      off();
    }
  });
});
