import type { Lookup } from '../services/contracts';
import { BADGE_COUNT, BADGE_ERROR, BADGE_OFF, BADGE_QUEUED } from '../ui/badge-colors';
import { BADGE_DEBOUNCE_MS, BadgeController, type BadgeDeps } from './badge';
import { BADGE_TITLE, LOOKUPS_OFF_TEXT, NO_STATUS, type BadgeStatus } from './state';

const PAGE = 'https://example.com/a';

function world(answer: (url: string) => Lookup | null = (url) => ({ url, total: 3 })) {
  let release: (() => void) | null = null;
  let hold = false;
  const forUrl = jest.fn(async (url: string) => {
    if (hold) await new Promise<void>((r) => (release = r));
    return answer(url);
  });
  const deps = {
    lookups: { forUrl, active: jest.fn(async (): Promise<boolean> => true) },
    tabsGranted: jest.fn(async (): Promise<boolean> => true),
    status: jest.fn(async (): Promise<BadgeStatus> => NO_STATUS),
    action: {
      setBadgeText: jest.fn(async (_: { tabId?: number; text: string }) => undefined),
      setBadgeBackgroundColor: jest.fn(async (_: { tabId?: number; color: string }) => undefined),
      setBadgeTextColor: jest.fn(async (_: { tabId?: number; color: string }) => undefined),
      setTitle: jest.fn(async (_: { tabId?: number; title: string }) => undefined),
    },
    tabs: {
      get: jest.fn(async (id: number) => ({ id, url: PAGE, incognito: false })),
      query: jest.fn(async (_: object): Promise<Array<{ id?: number; url?: string }>> => [{ id: 1 }, { id: 2 }, {}]),
    },
  } satisfies BadgeDeps;
  const badge = new BadgeController(deps);
  // Tab badges only: the global one (no tabId) is read with shown(undefined).
  const texts = () => deps.action.setBadgeText.mock.calls.map(([a]) => a).filter((a) => a.tabId !== undefined);
  /** The latest text, fill, text colour and title painted on `tabId` (undefined: the global badge). */
  const shown = (tabId?: number) => {
    const last = <T extends { tabId?: number }>(calls: Array<[T]>) =>
      calls.map(([a]) => a).filter((a) => a.tabId === tabId).at(-1);
    return {
      text: last(deps.action.setBadgeText.mock.calls)?.text,
      background: last(deps.action.setBadgeBackgroundColor.mock.calls)?.color,
      color: last(deps.action.setBadgeTextColor.mock.calls)?.color,
      title: last(deps.action.setTitle.mock.calls)?.title,
    };
  };
  return {
    deps,
    badge,
    forUrl,
    texts,
    shown,
    holdLookups: () => (hold = true),
    releaseLookup: () => release?.(),
  };
}

/** Let the debounce elapse and every queued promise settle. */
async function settle(ms = BADGE_DEBOUNCE_MS) {
  await jest.advanceTimersByTimeAsync(ms);
}

beforeEach(() => jest.useFakeTimers());
afterEach(() => jest.useRealTimers());

describe('known-page badge', () => {
  it('shows the count for a known page, green, with its tooltip', async () => {
    const w = world();
    w.badge.onUpdated(7, { status: 'complete' }, { id: 7, url: PAGE });
    await settle();
    expect(w.texts()).toEqual([{ tabId: 7, text: '3' }]);
    expect(w.shown(7)).toEqual({ text: '3', ...BADGE_COUNT, title: 'Captured 3 times' });
  });

  it('shows nothing for an unknown page (total 0) or a page not looked up', async () => {
    const zero = world((url) => ({ url, total: 0 }));
    zero.badge.onUpdated(7, { status: 'complete' }, { id: 7, url: PAGE });
    await settle();
    expect(zero.texts()).toEqual([{ tabId: 7, text: '' }]);

    const none = world(() => null);
    none.badge.onUpdated(7, { status: 'complete' }, { id: 7, url: PAGE });
    await settle();
    expect(none.texts()).toEqual([{ tabId: 7, text: '' }]);
  });

  it('waits for the page to finish loading', async () => {
    const w = world();
    w.badge.onUpdated(7, { status: 'loading' }, { id: 7, url: PAGE });
    await settle();
    expect(w.forUrl).not.toHaveBeenCalled();
  });

  it('looks up once for two rapid updates of a tab (500 ms debounce)', async () => {
    const w = world();
    w.badge.onUpdated(7, { status: 'complete' }, { id: 7, url: 'https://example.com/old' });
    await settle(BADGE_DEBOUNCE_MS - 100);
    w.badge.onUpdated(7, { status: 'complete' }, { id: 7, url: PAGE });
    await settle(BADGE_DEBOUNCE_MS - 1);
    expect(w.forUrl).not.toHaveBeenCalled();
    await settle(1);
    expect(w.forUrl.mock.calls).toEqual([[PAGE]]);
    expect(BADGE_DEBOUNCE_MS).toBe(500);
  });

  it('keeps one lookup in flight per tab; the latest page wins after it', async () => {
    const w = world();
    w.holdLookups();
    w.badge.onUpdated(7, { status: 'complete' }, { id: 7, url: PAGE });
    await settle();
    expect(w.forUrl).toHaveBeenCalledTimes(1);

    w.badge.onUpdated(7, { status: 'complete' }, { id: 7, url: 'https://example.com/b' });
    w.badge.onUpdated(7, { status: 'complete' }, { id: 7, url: 'https://example.com/c' });
    await settle(BADGE_DEBOUNCE_MS * 3);
    expect(w.forUrl).toHaveBeenCalledTimes(1);

    w.releaseLookup();
    await settle(0);
    expect(w.forUrl.mock.calls.map(([u]) => u)).toEqual([PAGE, 'https://example.com/c']);
    w.releaseLookup();
    await settle(0);
    // The stale answer for the first page never lands on the tab.
    expect(w.texts()).toEqual([{ tabId: 7, text: '3' }]);
    expect(w.texts().length).toBe(1);
  });

  it('looks the tab up when it is activated', async () => {
    const w = world();
    w.badge.onActivated({ tabId: 4 });
    await settle();
    expect(w.deps.tabs.get).toHaveBeenCalledWith(4);
    expect(w.texts()).toEqual([{ tabId: 4, text: '3' }]);
  });

  it('does nothing without the tabs grant', async () => {
    const w = world();
    w.deps.tabsGranted.mockResolvedValue(false);
    w.badge.onUpdated(7, { status: 'complete' }, { id: 7, url: PAGE });
    w.badge.onActivated({ tabId: 4 });
    await settle();
    expect(w.forUrl).not.toHaveBeenCalled();
    expect(w.deps.tabs.get).not.toHaveBeenCalled();
  });

  it('skips incognito tabs', async () => {
    const w = world();
    w.badge.onUpdated(7, { status: 'complete' }, { id: 7, url: PAGE, incognito: true });
    await settle();
    expect(w.forUrl).not.toHaveBeenCalled();
  });

  it('shows the grey dash on every tab when lookups go off, and drops an answer still in flight', async () => {
    const w = world();
    w.holdLookups();
    w.badge.onUpdated(7, { status: 'complete' }, { id: 7, url: PAGE });
    await settle();

    w.deps.lookups.active.mockResolvedValue(false);
    await w.badge.refresh();
    const dash = { text: LOOKUPS_OFF_TEXT, ...BADGE_OFF, title: BADGE_TITLE };
    expect(w.texts()).toEqual([
      { tabId: 1, text: LOOKUPS_OFF_TEXT },
      { tabId: 2, text: LOOKUPS_OFF_TEXT },
    ]);
    expect(w.shown(1)).toEqual(dash);
    // A tab never painted (a new one) shows the global badge.
    expect(w.shown()).toEqual(dash);

    w.releaseLookup();
    await settle(0);
    expect(w.texts()).toHaveLength(2);
  });

  it('shows the grey dash without the tabs grant', async () => {
    const w = world();
    w.deps.tabsGranted.mockResolvedValue(false);
    await w.badge.refresh();
    expect(w.shown().text).toBe(LOOKUPS_OFF_TEXT);
    expect(w.forUrl).not.toHaveBeenCalled();
  });

  it('refreshes the active tabs when lookups are on', async () => {
    const w = world();
    w.deps.tabs.query.mockResolvedValue([{ id: 5 }]);
    await w.badge.refresh();
    await settle();
    expect(w.deps.tabs.query).toHaveBeenCalledWith({ active: true });
    // Cleared first (another server or profile may have painted it), then looked up.
    expect(w.texts()).toEqual([
      { tabId: 5, text: '' },
      { tabId: 5, text: '3' },
    ]);
  });
});

describe('badge precedence across tabs', () => {
  it('queued captures show on every tab over its count, amber, and the count comes back once sent', async () => {
    const w = world();
    w.badge.onUpdated(7, { status: 'complete' }, { id: 7, url: PAGE });
    await settle();
    w.deps.tabs.query.mockResolvedValue([{ id: 7 }, { id: 8 }]);

    w.deps.status.mockResolvedValue({ queued: { 'http://localhost:8080': 2 }, error: false });
    await w.badge.statusChanged();
    const queued = { text: '2', ...BADGE_QUEUED, title: '2 captures queued' };
    expect(w.shown(7)).toEqual(queued);
    expect(w.shown(7)).toMatchObject({ background: '#e6a100', color: '#2b1b00' });
    expect(w.shown(8)).toEqual(queued);
    expect(w.shown()).toEqual(queued);

    w.deps.status.mockResolvedValue(NO_STATUS);
    await w.badge.statusChanged();
    expect(w.shown(7)).toEqual({ text: '3', ...BADGE_COUNT, title: 'Captured 3 times' });
    expect(w.shown(8).text).toBe('');
    expect(w.shown().text).toBe('');
  });

  it('an error shows over queued captures and counts, red "!"', async () => {
    const w = world();
    w.badge.onUpdated(7, { status: 'complete' }, { id: 7, url: PAGE });
    await settle();
    w.deps.tabs.query.mockResolvedValue([{ id: 7 }]);
    w.deps.status.mockResolvedValue({ queued: { a: 2 }, error: true });
    await w.badge.statusChanged();
    expect(w.shown(7)).toEqual({ text: '!', ...BADGE_ERROR, title: BADGE_TITLE });
  });

  it('a lookup answered while captures are queued keeps the queued badge', async () => {
    const w = world();
    w.deps.status.mockResolvedValue({ queued: { a: 1 }, error: false });
    await w.badge.refresh();
    w.badge.onUpdated(7, { status: 'complete' }, { id: 7, url: PAGE });
    await settle();
    expect(w.shown(7).text).toBe('1');
    expect(w.shown(7).title).toBe('1 capture queued');
  });
});

describe('a settled capture refreshes its page', () => {
  it('looks up again the tabs showing the page, fragment and all', async () => {
    const w = world();
    w.deps.tabs.query.mockResolvedValue([
      { id: 7, url: `${PAGE}#part` },
      { id: 8, url: 'https://example.com/other' },
    ]);
    w.badge.pageChanged(PAGE);
    await settle();
    expect(w.deps.tabs.query).toHaveBeenCalledWith({});
    expect(w.forUrl.mock.calls).toEqual([[`${PAGE}#part`]]);
    expect(w.texts()).toEqual([{ tabId: 7, text: '3' }]);
  });

  it('does nothing while lookups are off', async () => {
    const w = world();
    w.deps.lookups.active.mockResolvedValue(false);
    w.deps.tabs.query.mockResolvedValue([{ id: 7, url: PAGE }]);
    w.badge.pageChanged(PAGE);
    await settle();
    expect(w.forUrl).not.toHaveBeenCalled();
  });
});

describe('worker start', () => {
  it('paints the global badge and leaves the counts the tabs still show; nothing is looked up', async () => {
    const w = world();
    w.deps.tabs.query.mockResolvedValue([{ id: 7, active: true } as { id: number }]);
    await w.badge.start();
    await settle();
    expect(w.shown()).toEqual({ text: '', background: undefined, color: undefined, title: BADGE_TITLE });
    expect(w.texts()).toEqual([]);
    expect(w.forUrl).not.toHaveBeenCalled();
  });

  it('covers every tab when captures are queued', async () => {
    const w = world();
    w.deps.status.mockResolvedValue({ queued: { a: 3 }, error: false });
    w.deps.tabs.query.mockResolvedValue([{ id: 7 }]);
    await w.badge.start();
    expect(w.shown(7).text).toBe('3');
    expect(w.shown().text).toBe('3');
  });

  it('covers every tab with the dash while lookups are off', async () => {
    const w = world();
    w.deps.lookups.active.mockResolvedValue(false);
    w.deps.tabs.query.mockResolvedValue([{ id: 7 }]);
    await w.badge.start();
    expect(w.shown(7).text).toBe(LOOKUPS_OFF_TEXT);
  });

  it('once the queue is empty, the active tab whose count is not known is looked up again', async () => {
    const w = world();
    w.deps.status.mockResolvedValue({ queued: { a: 1 }, error: false });
    w.deps.tabs.query.mockResolvedValue([{ id: 7, active: true }, { id: 8 }] as Array<{ id: number }>);
    await w.badge.start();
    w.deps.status.mockResolvedValue(NO_STATUS);
    await w.badge.statusChanged();
    await settle();
    expect(w.deps.tabs.get).toHaveBeenCalledWith(7);
    expect(w.deps.tabs.get).not.toHaveBeenCalledWith(8);
    expect(w.shown(7).text).toBe('3');
    expect(w.shown(8).text).toBe('');
  });
});

describe('repaints', () => {
  /** Every action call made on `tabId`. */
  const calls = (w: ReturnType<typeof world>, tabId: number) =>
    Object.values(w.deps.action)
      .flatMap((fn) => fn.mock.calls.map(([a]: [{ tabId?: number }]) => a))
      .filter((a) => a.tabId === tabId);

  it('a burst of capture writes reads the capture store at most twice', async () => {
    const w = world();
    w.deps.tabs.query.mockResolvedValue([{ id: 7 }, { id: 8 }]);
    let queued = 0;
    w.deps.status.mockImplementation(async () => ({ queued: { a: ++queued }, error: false }));
    await Promise.all(Array.from({ length: 40 }, () => w.badge.statusChanged()));
    expect(w.deps.status.mock.calls.length).toBeLessThanOrEqual(2);
    // The last write is painted.
    expect(w.shown(7).text).toBe(String(queued));
  });

  it('a write after the burst is painted', async () => {
    const w = world();
    w.deps.tabs.query.mockResolvedValue([{ id: 7 }]);
    const first = w.badge.statusChanged();
    w.deps.status.mockResolvedValue({ queued: { a: 1 }, error: false });
    void w.badge.statusChanged();
    await first;
    await settle(0);
    w.deps.status.mockResolvedValue({ queued: { a: 2 }, error: false });
    await w.badge.statusChanged();
    expect(w.shown(7).text).toBe('2');
  });

  it('a tab whose badge would not change gets no action call', async () => {
    const w = world();
    w.deps.tabs.query.mockResolvedValue([{ id: 7 }, { id: 8 }]);
    w.deps.status.mockResolvedValue({ queued: { a: 2 }, error: false });
    await w.badge.statusChanged();
    const before = [calls(w, 7).length, calls(w, 8).length];
    w.deps.status.mockResolvedValue({ queued: { a: 1, b: 1 }, error: false });
    await w.badge.statusChanged();
    expect([calls(w, 7).length, calls(w, 8).length]).toEqual(before);
  });
});

describe('worker restart, then a capture write', () => {
  it('keeps the counts the background tabs show, and looks nothing up', async () => {
    const w = world();
    w.deps.tabs.query.mockResolvedValue([{ id: 7, active: true }, { id: 8 }] as Array<{ id: number }>);
    await w.badge.start();
    await w.badge.statusChanged();
    await settle();
    expect(w.texts()).toEqual([]);
    expect(w.forUrl).not.toHaveBeenCalled();
  });

  it('a kept tab looked up shows its count from then on', async () => {
    const w = world();
    w.deps.tabs.query.mockResolvedValue([{ id: 7, active: true }, { id: 8 }] as Array<{ id: number }>);
    await w.badge.start();
    w.badge.onActivated({ tabId: 8 });
    await settle();
    w.deps.status.mockResolvedValue({ queued: { a: 1 }, error: false });
    await w.badge.statusChanged();
    w.deps.status.mockResolvedValue(NO_STATUS);
    await w.badge.statusChanged();
    expect(w.shown(8).text).toBe('3');
  });
});

describe('start and refresh racing', () => {
  it('a slow start does not undo a newer refresh', async () => {
    const w = world();
    let answer!: (on: boolean) => void;
    w.deps.lookups.active.mockImplementationOnce(() => new Promise<boolean>((r) => (answer = r)));
    w.deps.lookups.active.mockResolvedValue(false);
    w.deps.tabs.query.mockResolvedValue([{ id: 7 }]);
    const started = w.badge.start();
    await w.badge.refresh();
    expect(w.shown(7).text).toBe(LOOKUPS_OFF_TEXT);
    answer(true);
    await started;
    await settle();
    expect(w.shown(7).text).toBe(LOOKUPS_OFF_TEXT);
    expect(w.shown().text).toBe(LOOKUPS_OFF_TEXT);
  });
});

describe('navigation', () => {
  it('a tab loading another page loses the previous count at once', async () => {
    const w = world();
    w.badge.onUpdated(7, { status: 'complete' }, { id: 7, url: PAGE });
    await settle();
    w.holdLookups();
    w.badge.onUpdated(7, { status: 'loading', url: 'https://example.com/b' } as { status: string }, {
      id: 7,
      url: 'https://example.com/b',
    });
    await settle(0);
    expect(w.shown(7).text).toBe('');
  });

  it('a reload or an in-page jump of the same page keeps the count', async () => {
    const w = world();
    w.badge.onUpdated(7, { status: 'complete' }, { id: 7, url: PAGE });
    await settle();
    w.badge.onUpdated(7, { status: 'loading' }, { id: 7, url: `${PAGE}#part` });
    await settle(0);
    expect(w.shown(7).text).toBe('3');
  });
});
