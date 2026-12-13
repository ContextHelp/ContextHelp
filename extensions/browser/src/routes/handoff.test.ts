import { followHandoff, type PendingRoute, type RouteStore } from './handoff';

function memoryStore(initial: PendingRoute | null = null): RouteStore & { value(): PendingRoute | null } {
  let value = initial;
  const subs = new Set<(v: PendingRoute | null) => void>();
  return {
    value: () => value,
    ready: Promise.resolve(),
    get: () => value,
    set: async (v) => {
      value = v;
      subs.forEach((s) => s(v));
    },
    subscribe: (fn) => (subs.add(fn), () => void subs.delete(fn)),
  };
}

const tick = () => new Promise((r) => setTimeout(r, 0));

describe('sidebar route handoff', () => {
  it('opens a route left before the sidebar loaded, then clears it', async () => {
    const store = memoryStore({ path: '/objects/o1', windowId: 3 });
    const open = jest.fn();
    followHandoff(store, 3, open);
    await tick();
    expect(open).toHaveBeenCalledWith('/objects/o1');
    expect(store.value()).toBeNull();
  });

  it('follows routes handed over while open', async () => {
    const store = memoryStore();
    const open = jest.fn();
    followHandoff(store, 3, open);
    await tick();
    await store.set({ path: '/entities/people.ada' });
    expect(open).toHaveBeenCalledWith('/entities/people.ada');
  });

  it("leaves another window's route for that window's sidebar", async () => {
    const store = memoryStore({ path: '/objects/o1', windowId: 9 });
    const open = jest.fn();
    followHandoff(store, 3, open);
    await tick();
    expect(open).not.toHaveBeenCalled();
    expect(store.value()).not.toBeNull();
  });

  it('ignores a path that names no route', async () => {
    const store = memoryStore({ path: '/objects/../settings' });
    const open = jest.fn();
    followHandoff(store, 3, open);
    await tick();
    expect(open).not.toHaveBeenCalled();
  });

  it('stops following once unsubscribed', async () => {
    const store = memoryStore();
    const open = jest.fn();
    const off = followHandoff(store, undefined, open);
    off();
    await store.set({ path: '/page' });
    expect(open).not.toHaveBeenCalled();
  });
});
