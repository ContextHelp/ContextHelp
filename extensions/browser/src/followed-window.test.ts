import { WINDOW_ID_NONE, followWindow, type BrowserWindow, type WindowApis } from './followed-window';

type Listener<A extends unknown[]> = (...a: A) => void;

/** The browser as the sidebar page sees it: windows by id, which one was focused last. */
function browser(opts: { inTab: boolean; own: number; windows: BrowserWindow[]; lastFocusedNormal?: number }) {
  const byId = new Map(opts.windows.map((w) => [w.id!, w]));
  const on = { focus: new Set<Listener<[number]>>(), removed: new Set<Listener<[number]>>() };
  const ev = <F>(set: Set<F>) => ({ addListener: (f: F) => void set.add(f), removeListener: (f: F) => void set.delete(f) });
  let lastNormal = opts.lastFocusedNormal;
  /** windows.get answers held back until released, to order them by hand. */
  const held: Array<() => void> = [];
  let hold = false;
  const apis: WindowApis = {
    windows: {
      getCurrent: async () => byId.get(opts.own) ?? {},
      getLastFocused: async (q) => {
        expect(q).toEqual({ windowTypes: ['normal'] });
        return lastNormal === undefined ? Promise.reject(new Error('no window')) : byId.get(lastNormal)!;
      },
      get: (id) =>
        new Promise((resolve, reject) => {
          const answer = () => (byId.has(id) ? resolve(byId.get(id)!) : reject(new Error('no window')));
          if (hold) held.push(answer);
          else answer();
        }),
      onFocusChanged: ev(on.focus),
      onRemoved: ev(on.removed),
    },
    tabs: { getCurrent: async () => (opts.inTab ? { id: 99 } : undefined) },
  };
  const settle = () => new Promise((r) => setTimeout(r, 0));
  return {
    apis,
    focus: async (id: number) => {
      if (byId.get(id)?.type === 'normal' && !byId.get(id)?.incognito) lastNormal = id;
      on.focus.forEach((f) => f(id));
      await settle();
    },
    close: async (id: number, nextNormal?: number) => {
      byId.delete(id);
      lastNormal = nextNormal;
      on.removed.forEach((f) => f(id));
      await settle();
    },
    holdGets: () => (hold = true),
    release: async (i: number) => {
      held[i]();
      await settle();
    },
    listeners: () => on.focus.size + on.removed.size,
  };
}

const normal = (id: number, incognito = false): BrowserWindow => ({ id, type: 'normal', incognito });
const popup = (id: number): BrowserWindow => ({ id, type: 'popup', incognito: false });

describe('followWindow: side panel', () => {
  it('acts on its own window and does not follow focus', async () => {
    const b = browser({ inTab: false, own: 1, windows: [normal(1), normal(2)], lastFocusedNormal: 1 });
    const w = await followWindow(b.apis);
    const seen: Array<number | undefined> = [];
    w.subscribe(() => seen.push(w.get()));
    expect(w.get()).toBe(1);
    await b.focus(2);
    expect(w.get()).toBe(1);
    expect(seen).toEqual([]);
    expect(b.listeners()).toBe(0);
  });

  it('its own window unknown: undefined', async () => {
    const b = browser({ inTab: false, own: 404, windows: [normal(1)] });
    expect((await followWindow(b.apis)).get()).toBeUndefined();
  });
});

describe('followWindow: popup window or tab', () => {
  it('starts on the last focused normal window, not its own', async () => {
    const b = browser({ inTab: true, own: 9, windows: [normal(1), normal(2), popup(9)], lastFocusedNormal: 2 });
    expect((await followWindow(b.apis)).get()).toBe(2);
  });

  it('follows focus to another normal window and tells subscribers', async () => {
    const b = browser({ inTab: true, own: 9, windows: [normal(1), normal(2), popup(9)], lastFocusedNormal: 1 });
    const w = await followWindow(b.apis);
    const seen: Array<number | undefined> = [];
    const off = w.subscribe(() => seen.push(w.get()));
    await b.focus(2);
    await b.focus(1);
    expect(seen).toEqual([2, 1]);
    off();
    await b.focus(2);
    expect(seen).toEqual([2, 1]);
  });

  it.each([
    ['its own popup', 9],
    ['another popup', 8],
    ['a private window', 3],
    ['no window (the browser lost focus)', WINDOW_ID_NONE],
  ])('focus on %s keeps the window it follows', async (_, id) => {
    const b = browser({ inTab: true, own: 9, windows: [normal(1), normal(3, true), popup(8), popup(9)], lastFocusedNormal: 1 });
    const w = await followWindow(b.apis);
    const seen: Array<number | undefined> = [];
    w.subscribe(() => seen.push(w.get()));
    await b.focus(id);
    expect(w.get()).toBe(1);
    expect(seen).toEqual([]);
  });

  it('the same window focused again tells no one', async () => {
    const b = browser({ inTab: true, own: 9, windows: [normal(1), popup(9)], lastFocusedNormal: 1 });
    const w = await followWindow(b.apis);
    const seen: number[] = [];
    w.subscribe(() => seen.push(1));
    await b.focus(1);
    expect(seen).toEqual([]);
  });

  it('two quick focus changes: the later one wins, whatever order the browser answers in', async () => {
    const b = browser({ inTab: true, own: 9, windows: [normal(1), normal(2), normal(3), popup(9)], lastFocusedNormal: 1 });
    const w = await followWindow(b.apis);
    b.holdGets();
    await b.focus(2);
    await b.focus(3);
    await b.release(1);
    await b.release(0);
    expect(w.get()).toBe(3);
  });

  it('a popup focused while a normal window is read back does not cancel it', async () => {
    const b = browser({ inTab: true, own: 9, windows: [normal(1), normal(2), popup(8), popup(9)], lastFocusedNormal: 1 });
    const w = await followWindow(b.apis);
    b.holdGets();
    await b.focus(2);
    await b.focus(8);
    await b.release(1);
    await b.release(0);
    expect(w.get()).toBe(2);
  });

  it('the followed window closes: the last focused normal window is followed', async () => {
    const b = browser({ inTab: true, own: 9, windows: [normal(1), normal(2), popup(9)], lastFocusedNormal: 2 });
    const w = await followWindow(b.apis);
    await b.close(2, 1);
    expect(w.get()).toBe(1);
  });

  it('the last normal window closes: none followed', async () => {
    const b = browser({ inTab: true, own: 9, windows: [normal(1), popup(9)], lastFocusedNormal: 1 });
    const w = await followWindow(b.apis);
    await b.close(1);
    expect(w.get()).toBeUndefined();
  });

  it('a private window last focused at start: none followed until a normal one is', async () => {
    const b = browser({ inTab: true, own: 9, windows: [normal(1), normal(3, true), popup(9)], lastFocusedNormal: 3 });
    const w = await followWindow(b.apis);
    expect(w.get()).toBeUndefined();
    await b.focus(1);
    expect(w.get()).toBe(1);
  });
});
