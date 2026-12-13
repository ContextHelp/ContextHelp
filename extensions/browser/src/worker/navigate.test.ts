import { createPanel, type PanelSeam } from '@exo/cli/panel';
import type { PendingRoute, RouteStore } from '../routes/handoff';
import { HOME, type Target } from '../routes/targets';
import { Navigator, sidebarSurface, type Surface } from './navigate';

/** A route store in memory, recording writes. */
function memoryStore(): RouteStore & { writes: Array<PendingRoute | null> } {
  let value: PendingRoute | null = null;
  const subs = new Set<(v: PendingRoute | null) => void>();
  const writes: Array<PendingRoute | null> = [];
  return {
    writes,
    ready: Promise.resolve(),
    get: () => value,
    set: async (v) => {
      value = v;
      writes.push(v);
      subs.forEach((s) => s(v));
    },
    subscribe: (fn) => (subs.add(fn), () => void subs.delete(fn)),
  };
}

function chromePanel() {
  const order: string[] = [];
  const open = jest.fn(async (_t: object) => void order.push('open'));
  const seam: PanelSeam = { sidePanel: { open, setPanelBehavior: jest.fn(async () => undefined) } };
  return { panel: createPanel(seam), open, order };
}

function firefoxPanel() {
  const order: string[] = [];
  const open = jest.fn(async () => void order.push('open'));
  const seam: PanelSeam = {
    sidebarAction: { open, close: jest.fn(), toggle: jest.fn() },
    action: { onClicked: { addListener: jest.fn(), removeListener: jest.fn() } },
  };
  return { panel: createPanel(seam), open, order };
}

const OBJECT: Target = { kind: 'object', id: 'o1' };

describe.each([
  ['chrome', chromePanel],
  ['firefox', firefoxPanel],
])('navigate() to the sidebar (%s)', (browser, make) => {
  it('opens the panel synchronously, inside the gesture, then hands the route over', async () => {
    const p = make();
    const store = memoryStore();
    const nav = new Navigator(sidebarSurface(p.panel, store));
    const done = nav.navigate(OBJECT, { tabId: 7, windowId: 3 });
    // Before any await: the platform open has already run.
    expect(p.open).toHaveBeenCalledTimes(1);
    if (browser === 'chrome') expect(p.open).toHaveBeenCalledWith({ tabId: 7, windowId: 3 });
    await done;
    expect(store.writes).toEqual([{ path: '/objects/o1', windowId: 3 }]);
  });

  it('home opens the panel on its start view', async () => {
    const p = make();
    const store = memoryStore();
    await new Navigator(sidebarSurface(p.panel, store)).navigate(HOME, { windowId: 1 });
    expect(store.writes).toEqual([{ path: '/', windowId: 1 }]);
  });

  it('refuses a malformed target before opening anything', async () => {
    const p = make();
    const store = memoryStore();
    const nav = new Navigator(sidebarSurface(p.panel, store));
    await expect(nav.navigate({ kind: 'object', id: '' }, { windowId: 1 })).rejects.toThrow();
    await expect(nav.navigate({ kind: 'settings' } as unknown as Target, { windowId: 1 })).rejects.toThrow();
    expect(p.open).not.toHaveBeenCalled();
    expect(store.writes).toEqual([]);
  });
});

describe('navigate() surfaces', () => {
  function fakeSurface(): Surface & { got: Array<[Target, string]> } {
    const got: Array<[Target, string]> = [];
    return { got, open: async (t, path) => void got.push([t, path]) };
  }

  it('a registered surface receives the targets it claims; the rest still open in the sidebar', async () => {
    const p = chromePanel();
    const store = memoryStore();
    const nav = new Navigator(sidebarSurface(p.panel, store));
    const dashboard = fakeSurface();
    nav.register(dashboard, (t) => t.kind === 'list');
    await nav.navigate({ kind: 'list', id: 'l1' }, { windowId: 1 });
    await nav.navigate(OBJECT, { windowId: 1 });
    expect(dashboard.got).toEqual([[{ kind: 'list', id: 'l1' }, '/lists/l1']]);
    expect(store.writes).toEqual([{ path: '/objects/o1', windowId: 1 }]);
  });

  it('the latest registration wins; unregistering hands targets back', async () => {
    const nav = new Navigator(fakeSurface());
    const a = fakeSurface();
    const b = fakeSurface();
    nav.register(a, () => true);
    const off = nav.register(b, () => true);
    await nav.navigate(OBJECT);
    off();
    await nav.navigate(OBJECT);
    expect(b.got).toHaveLength(1);
    expect(a.got).toHaveLength(1);
  });

  it('a matcher that throws claims nothing', async () => {
    const fallback = fakeSurface();
    const nav = new Navigator(fallback);
    nav.register(fakeSurface(), () => {
      throw new Error('boom');
    });
    await nav.navigate(OBJECT);
    expect(fallback.got).toHaveLength(1);
  });
});
