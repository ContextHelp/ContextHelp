/**
 * @jest-environment node
 */
/**
 * Ports into the worker (ADR rule 7). A runtime.onConnect fake hands out
 * ports carrying the sender the browser stamps (Chrome: id, url, origin;
 * Firefox: id, url). Two kinds of port reach the worker:
 *
 * - the app's event-stream and ingest-preview ports: accepted from
 *   extension pages only, any other opener disconnected before a single
 *   message;
 * - the worker bus's own event ports (exo-events:*), gated by the
 *   transport's allowPeers: a refused peer gets one terminal refusal, is
 *   closed, is never fanned out to, and what it publishes is dropped. The
 *   content script's own bus, opening that port as the app builds it, takes
 *   the refusal as final: no reconnect, no open port left on either end.
 */
import { defineMessages } from '@exo/messaging';
import type { PlatformSenderLike, PortLike, RuntimeLike } from '@exo/messaging';
import type { MessageBus } from '@exo/types';
import { CONTENT_NAMESPACE } from '../content/protocol';
import type { ContentProtocol } from '../content/protocol';
import { EVENT_STREAM_PORT, PREVIEW_PORT, acceptPagePorts } from './ports';
import { workerBus } from './serve';

const EXT_ID = 'abcdefghijklmnopabcdefghijklmnop';
const CHROME_ORIGIN = `chrome-extension://${EXT_ID}`;
const FIREFOX_ORIGIN = 'moz-extension://2f6c2a4e-6f0b-4c7e-9a51-0d3b8c1e5a77';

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

interface FakePort extends PortLike {
  readonly posted: unknown[];
  readonly onMessage: Event<(m: unknown) => void>;
  disconnected: boolean;
}

function port(name: string, sender: PlatformSenderLike): FakePort {
  const p: FakePort = {
    name,
    sender,
    posted: [],
    disconnected: false,
    postMessage: (m: unknown) => {
      if (p.disconnected) throw new Error('Attempting to use a disconnected port object');
      p.posted.push(JSON.parse(JSON.stringify(m)));
    },
    disconnect: () => {
      p.disconnected = true;
    },
    onMessage: new Event<(m: unknown) => void>(),
    onDisconnect: new Event<(port?: PortLike) => void>(),
  };
  return p;
}

const SENDERS = {
  chromeSidePanel: { id: EXT_ID, url: `${CHROME_ORIGIN}/sidepanel.html`, origin: CHROME_ORIGIN },
  chromeOptionsInTab: { id: EXT_ID, url: `${CHROME_ORIGIN}/options.html`, origin: CHROME_ORIGIN, tab: { id: 4 } },
  /** Firefox stamps the URL, without `origin`. */
  firefoxSidebar: { id: EXT_ID, url: `${FIREFOX_ORIGIN}/sidepanel.html` },
  firefoxOptionsInTab: { id: EXT_ID, url: `${FIREFOX_ORIGIN}/options.html`, tab: { id: 4 } },
  chromeContentScript: {
    id: EXT_ID,
    tab: { id: 3 },
    url: 'https://example.com/a',
    origin: 'https://example.com',
    frameId: 0,
  },
  firefoxContentScript: { id: EXT_ID, tab: { id: 3 }, url: 'https://example.com/a', frameId: 0 },
  blankFrame: { id: EXT_ID, tab: { id: 3 }, url: 'about:blank', frameId: 2 },
  srcdocFrame: { id: EXT_ID, tab: { id: 3 }, url: 'about:srcdoc', origin: 'null', frameId: 5 },
  lookalike: { id: EXT_ID, tab: { id: 3 }, url: `https://evil.test/${CHROME_ORIGIN}/sidepanel.html` },
  otherExtension: {
    id: 'zyxwvutsrqponmlkzyxwvutsrqponmlk',
    url: 'chrome-extension://zyxwvutsrqponmlkzyxwvutsrqponmlk/bg.js',
  },
} satisfies Record<string, PlatformSenderLike>;

/** The worker as built: its bus and the event-stream guard share one onConnect. */
function worker(base: string) {
  const onConnect = new Event<(p: PortLike) => void>();
  const onMessage = new Event<Listener>();
  const runtime: RuntimeLike & { onConnect: Event<(p: PortLike) => void> } = {
    id: EXT_ID,
    getURL: (p: string) => `${base}/${p}`,
    onMessage,
    onConnect,
    sendMessage: () => Promise.resolve(undefined),
  };
  const bus = workerBus(runtime);
  const accepted: PortLike[] = [];
  const off = acceptPagePorts(runtime, EVENT_STREAM_PORT, (p) => accepted.push(p));
  const previewAccepted: PortLike[] = [];
  acceptPagePorts(runtime, PREVIEW_PORT, (p) => previewAccepted.push(p));
  const open = (name: string, sender: PlatformSenderLike) => {
    const p = port(name, sender);
    for (const fn of onConnect.fns) fn(p);
    return p;
  };
  /** A one-shot from another context, stamped with `sender`. */
  const oneShotFrom = (sender: PlatformSenderLike): RuntimeLike => ({
    id: EXT_ID,
    onMessage: new Event<Listener>(),
    sendMessage: async (m) => {
      const wire = JSON.parse(JSON.stringify(m)) as unknown;
      for (const fn of onMessage.fns) fn(wire, sender);
      return undefined;
    },
  });
  /**
   * A context's runtime whose connect() opens a port pair into the worker,
   * stamped with `sender`. Delivery is async, as in the browser; a side's
   * disconnect() fires onDisconnect on the other side only.
   */
  const connectFrom = (sender: PlatformSenderLike) => {
    const ends: { client: FakePort; server: FakePort }[] = [];
    const runtime: RuntimeLike = {
      id: EXT_ID,
      onMessage: new Event<Listener>(),
      sendMessage: () => Promise.resolve(undefined),
      connect: ({ name } = {}) => {
        const client = port(name ?? '', {});
        const server = port(name ?? '', sender);
        const link = (from: FakePort, to: FakePort) => {
          from.postMessage = (m: unknown) => {
            if (from.disconnected) throw new Error('Attempting to use a disconnected port object');
            from.posted.push(JSON.parse(JSON.stringify(m)));
            const wire = JSON.parse(JSON.stringify(m)) as unknown;
            void Promise.resolve().then(() => {
              if (!to.disconnected) for (const fn of to.onMessage.fns) fn(wire);
            });
          };
          from.disconnect = () => {
            if (from.disconnected) return;
            from.disconnected = true;
            void Promise.resolve().then(() => {
              if (to.disconnected) return;
              to.disconnected = true;
              for (const fn of (to.onDisconnect as Event<(p?: PortLike) => void>).fns) fn(to);
            });
          };
        };
        link(client, server);
        link(server, client);
        ends.push({ client, server });
        for (const fn of onConnect.fns) fn(server);
        return client;
      },
    };
    return { runtime, ends };
  };
  return { open, accepted, previewAccepted, off, bus, oneShotFrom, connectFrom };
}

/** Let async port deliveries settle. */
async function settle(): Promise<void> {
  for (let i = 0; i < 10; i++) await Promise.resolve();
}

describe('event-stream port on Chrome', () => {
  it.each([
    ['the side panel', SENDERS.chromeSidePanel],
    ['options opened in a tab', SENDERS.chromeOptionsInTab],
  ])('accepts %s', (_, sender) => {
    const w = worker(CHROME_ORIGIN);
    const p = w.open(EVENT_STREAM_PORT, sender);
    expect(w.accepted).toEqual([p]);
    expect(p.disconnected).toBe(false);
  });

  it.each([
    ['a content script', SENDERS.chromeContentScript],
    ['a content script in an about:blank frame', SENDERS.blankFrame],
    ['a content script in an about:srcdoc frame', SENDERS.srcdocFrame],
    ['a page whose URL only mentions our origin', SENDERS.lookalike],
    ['another extension', SENDERS.otherExtension],
  ])('disconnects %s unanswered', (_, sender) => {
    const w = worker(CHROME_ORIGIN);
    const p = w.open(EVENT_STREAM_PORT, sender);
    expect(p.disconnected).toBe(true);
    expect(p.posted).toEqual([]);
    expect(w.accepted).toEqual([]);
  });
});

describe('event-stream port on Firefox', () => {
  it.each([
    ['the sidebar', SENDERS.firefoxSidebar],
    ['options opened in a tab', SENDERS.firefoxOptionsInTab],
  ])('accepts %s, which carries only a moz-extension URL', (_, sender) => {
    const w = worker(FIREFOX_ORIGIN);
    const p = w.open(EVENT_STREAM_PORT, sender);
    expect(w.accepted).toEqual([p]);
    expect(p.disconnected).toBe(false);
  });

  it.each([
    ['a content script', SENDERS.firefoxContentScript],
    ['a content script in an about:blank frame', SENDERS.blankFrame],
  ])('disconnects %s unanswered', (_, sender) => {
    const w = worker(FIREFOX_ORIGIN);
    const p = w.open(EVENT_STREAM_PORT, sender);
    expect(p.disconnected).toBe(true);
    expect(p.posted).toEqual([]);
    expect(w.accepted).toEqual([]);
  });

  it('disconnects a Chrome page of the same id: the origin is the check, not the id', () => {
    const w = worker(FIREFOX_ORIGIN);
    const p = w.open(EVENT_STREAM_PORT, SENDERS.chromeSidePanel);
    expect(p.disconnected).toBe(true);
  });
});

describe('ingest-preview port', () => {
  it.each([
    ['the Chrome side panel', CHROME_ORIGIN, SENDERS.chromeSidePanel],
    ['the Firefox sidebar', FIREFOX_ORIGIN, SENDERS.firefoxSidebar],
  ])('accepts %s, apart from the event stream', (_, base, sender) => {
    const w = worker(base);
    const p = w.open(PREVIEW_PORT, sender);
    expect(w.previewAccepted).toEqual([p]);
    expect(w.accepted).toEqual([]);
    expect(p.disconnected).toBe(false);
  });

  it.each([
    ['a content script', CHROME_ORIGIN, SENDERS.chromeContentScript],
    ['a Firefox content script', FIREFOX_ORIGIN, SENDERS.firefoxContentScript],
    ['a content script in an about:srcdoc frame', CHROME_ORIGIN, SENDERS.srcdocFrame],
    ['a page whose URL only mentions our origin', CHROME_ORIGIN, SENDERS.lookalike],
    ['another extension', CHROME_ORIGIN, SENDERS.otherExtension],
  ])('disconnects %s unanswered: a page cannot hold or release a preview', (_, base, sender) => {
    const w = worker(base);
    const p = w.open(PREVIEW_PORT, sender);
    expect(p.disconnected).toBe(true);
    expect(p.posted).toEqual([]);
    expect(w.previewAccepted).toEqual([]);
  });
});

describe('acceptPagePorts', () => {
  it("leaves other ports to their owners, the worker bus's own included", () => {
    const w = worker(CHROME_ORIGIN);
    const exo = w.open('exo-events:abc', SENDERS.chromeSidePanel);
    const other = w.open('something-else', SENDERS.chromeContentScript);
    expect([exo.disconnected, other.disconnected]).toEqual([false, false]);
    expect(w.accepted).toEqual([]);
  });

  it('stops listening once removed', () => {
    const w = worker(CHROME_ORIGIN);
    w.off();
    const p = w.open(EVENT_STREAM_PORT, SENDERS.chromeSidePanel);
    expect(w.accepted).toEqual([]);
    expect(p.disconnected).toBe(false);
  });
});

type Events = Record<string, (data: { n: number }) => void>;

/** Event names on the wire envelopes a port received. */
const names = (p: FakePort) => p.posted.map((m) => (m as { type?: string }).type);

/** The one message the bus sends a refused peer before closing its port. */
const REFUSED = { proto: 'exo-msg/1', type: 'exo:refused', reason: 'sender-not-allowed' };

describe('worker bus event ports (exo-events:*)', () => {
  const bus = (b: MessageBus) => b as unknown as MessageBus<Events>;

  it.each([
    ['Chrome', CHROME_ORIGIN, SENDERS.chromeSidePanel, SENDERS.chromeContentScript],
    ['Firefox', FIREFOX_ORIGIN, SENDERS.firefoxSidebar, SENDERS.firefoxContentScript],
  ])('%s: fans worker broadcasts out to pages, never to content scripts', async (_, base, page, cs) => {
    const w = worker(base);
    const pagePort = w.open('exo-events:page', page);
    const csPorts = [cs, SENDERS.blankFrame, SENDERS.srcdocFrame].map((s, i) => w.open(`exo-events:cs${i}`, s));
    await bus(w.bus).broadcast('server-event', { n: 1 });
    expect(names(pagePort)).toEqual([expect.stringContaining('server-event')]);
    expect(pagePort.disconnected).toBe(false);
    for (const p of csPorts) {
      expect(p.posted).toEqual([REFUSED]);
      expect(p.disconnected).toBe(true);
    }
  });

  it('drops what a content script publishes over its port: no worker subscriber, no relay to pages', async () => {
    const w = worker(CHROME_ORIGIN);
    const seen: unknown[] = [];
    bus(w.bus).subscribe('forged', (m) => seen.push(m.data));
    const pagePort = w.open('exo-events:page', SENDERS.chromeSidePanel);
    const csPort = w.open('exo-events:cs', SENDERS.chromeContentScript);

    // Capture a genuine envelope from a page bus, then replay it from the content script's port.
    const pageBus = defineMessages({
      context: 'sidepanel',
      runtime: w.oneShotFrom(SENDERS.chromeSidePanel),
      streams: false,
    }) as unknown as MessageBus<Events>;
    const envelopes: unknown[] = [];
    const tap = defineMessages({
      context: 'sidepanel',
      runtime: { id: EXT_ID, onMessage: new Event<Listener>(), sendMessage: async (m) => void envelopes.push(m) },
      streams: false,
    }) as unknown as MessageBus<Events>;
    await tap.broadcast('forged', { n: 7 });
    for (const env of envelopes) for (const fn of csPort.onMessage.fns) fn(JSON.parse(JSON.stringify(env)));

    expect(seen).toEqual([]);
    expect(pagePort.posted).toEqual([]);

    // Control: the same event from a page reaches the worker.
    await pageBus.broadcast('forged', { n: 8 });
    expect(seen).toEqual([{ n: 8 }]);
  });

  it('drops a one-shot event a content script sends the worker', async () => {
    const w = worker(CHROME_ORIGIN);
    const seen: unknown[] = [];
    bus(w.bus).subscribe('forged', (m) => seen.push(m.data));
    const pagePort = w.open('exo-events:page', SENDERS.chromeSidePanel);
    const cs = defineMessages({
      context: 'content-script',
      runtime: w.oneShotFrom(SENDERS.chromeContentScript),
      streams: false,
    }) as unknown as MessageBus<Events>;
    await cs.broadcast('forged', { n: 1 });
    expect(seen).toEqual([]);
    expect(pagePort.posted).toEqual([]);
  });
});

describe("the content script's own bus port", () => {
  beforeEach(() => jest.useFakeTimers());
  afterEach(() => jest.useRealTimers());

  /** The content script's bus as src/entrypoints/content.ts builds it, on `runtime`. */
  const contentBus = (runtime: RuntimeLike) =>
    defineMessages<ContentProtocol>({ context: 'content-script', namespace: CONTENT_NAMESPACE, runtime });

  it.each([
    ['Chrome', CHROME_ORIGIN, SENDERS.chromeContentScript],
    ['Firefox', FIREFOX_ORIGIN, SENDERS.firefoxContentScript],
  ])('%s: is refused once, closed on both ends, and never reopened', async (_, base, sender) => {
    const w = worker(base);
    const cs = w.connectFrom(sender);
    contentBus(cs.runtime);
    await settle();
    expect(cs.ends).toHaveLength(1);
    const [{ client, server }] = cs.ends;
    expect(server.posted).toEqual([REFUSED]);
    expect([server.disconnected, client.disconnected]).toEqual([true, true]);

    // Well past every reconnect backoff, the quiet one included.
    jest.advanceTimersByTime(30 * 60_000);
    await settle();
    expect(cs.ends).toHaveLength(1);

    // Nothing the worker broadcasts reaches the closed port.
    await (w.bus as unknown as MessageBus<Events>).broadcast('server-event', { n: 1 });
    await settle();
    expect(server.posted).toEqual([REFUSED]);
  });

  it('control: a page bus opened the same way keeps its port and gets broadcasts', async () => {
    const w = worker(CHROME_ORIGIN);
    const page = w.connectFrom(SENDERS.chromeSidePanel);
    defineMessages({ context: 'sidepanel', runtime: page.runtime });
    await settle();
    await (w.bus as unknown as MessageBus<Events>).broadcast('server-event', { n: 1 });
    await settle();
    jest.advanceTimersByTime(30 * 60_000);
    await settle();
    expect(page.ends).toHaveLength(1);
    const [{ client, server }] = page.ends;
    expect([server.disconnected, client.disconnected]).toEqual([false, false]);
    expect(names(server)).toEqual([expect.stringContaining('server-event')]);
  });
});
