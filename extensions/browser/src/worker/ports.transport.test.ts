/**
 * @jest-environment node
 */
/**
 * The event-stream port (ADR rule 7): the worker accepts it from extension
 * pages of this extension only; any other opener is disconnected before a
 * single message. A runtime.onConnect fake hands out ports carrying the
 * sender the browser stamps (Chrome: id, url, origin; Firefox: id, url),
 * and the real @exo/messaging worker bus listens on the same onConnect, as
 * in the built worker.
 */
import { defineMessages } from '@exo/messaging';
import type { PlatformSenderLike, PortLike, RuntimeLike } from '@exo/messaging';
import { EVENT_STREAM_PORT, acceptPagePorts } from './sender';

const EXT_ID = 'abcdefghijklmnopabcdefghijklmnop';
const CHROME_ORIGIN = `chrome-extension://${EXT_ID}`;
const FIREFOX_ORIGIN = 'moz-extension://2f6c2a4e-6f0b-4c7e-9a51-0d3b8c1e5a77';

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
      p.posted.push(m);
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
  lookalike: { id: EXT_ID, tab: { id: 3 }, url: `https://evil.test/${CHROME_ORIGIN}/sidepanel.html` },
  otherExtension: {
    id: 'zyxwvutsrqponmlkzyxwvutsrqponmlk',
    url: 'chrome-extension://zyxwvutsrqponmlkzyxwvutsrqponmlk/bg.js',
  },
} satisfies Record<string, PlatformSenderLike>;

function worker(base: string) {
  const onConnect = new Event<(p: PortLike) => void>();
  const runtime: RuntimeLike = {
    id: EXT_ID,
    onMessage: new Event(),
    onConnect,
    sendMessage: () => Promise.resolve(undefined),
  };
  // The worker's own bus listens on the same onConnect for its ports.
  const bus = defineMessages({ context: 'background', runtime });
  const accepted: PortLike[] = [];
  const off = acceptPagePorts(onConnect, { runtimeId: EXT_ID, extensionBase: base }, (p) => accepted.push(p));
  const open = (name: string, sender: PlatformSenderLike) => {
    const p = port(name, sender);
    for (const fn of onConnect.fns) fn(p);
    return p;
  };
  return { open, accepted, off, onConnect, bus };
}

describe('event-stream port on Chrome', () => {
  it.each([
    ['the side panel', SENDERS.chromeSidePanel],
    ['options opened in a tab', SENDERS.chromeOptionsInTab],
  ])('accepts %s', (_, sender) => {
    const w = worker(`${CHROME_ORIGIN}/`);
    const p = w.open(EVENT_STREAM_PORT, sender);
    expect(w.accepted).toEqual([p]);
    expect(p.disconnected).toBe(false);
  });

  it.each([
    ['a content script', SENDERS.chromeContentScript],
    ['a content script in a blank frame', SENDERS.blankFrame],
    ['a page whose URL only mentions our origin', SENDERS.lookalike],
    ['another extension', SENDERS.otherExtension],
  ])('disconnects %s unanswered', (_, sender) => {
    const w = worker(`${CHROME_ORIGIN}/`);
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
    const w = worker(`${FIREFOX_ORIGIN}/`);
    const p = w.open(EVENT_STREAM_PORT, sender);
    expect(w.accepted).toEqual([p]);
    expect(p.disconnected).toBe(false);
  });

  it('disconnects a content script unanswered', () => {
    const w = worker(`${FIREFOX_ORIGIN}/`);
    const p = w.open(EVENT_STREAM_PORT, SENDERS.firefoxContentScript);
    expect(p.disconnected).toBe(true);
    expect(p.posted).toEqual([]);
    expect(w.accepted).toEqual([]);
  });

  it('disconnects a Chrome page of the same id: the origin is the check, not the id', () => {
    const w = worker(`${FIREFOX_ORIGIN}/`);
    const p = w.open(EVENT_STREAM_PORT, SENDERS.chromeSidePanel);
    expect(p.disconnected).toBe(true);
  });
});

describe('acceptPagePorts', () => {
  it("leaves other ports to their owners, the worker bus's own included", () => {
    const w = worker(`${CHROME_ORIGIN}/`);
    const exo = w.open('exo-events:abc', SENDERS.chromeContentScript);
    const other = w.open('something-else', SENDERS.chromeContentScript);
    expect([exo.disconnected, other.disconnected]).toEqual([false, false]);
    expect(w.accepted).toEqual([]);
  });

  it('stops listening once removed', () => {
    const w = worker(`${CHROME_ORIGIN}/`);
    w.off();
    const p = w.open(EVENT_STREAM_PORT, SENDERS.chromeSidePanel);
    expect(w.accepted).toEqual([]);
    expect(p.disconnected).toBe(false);
  });
});
