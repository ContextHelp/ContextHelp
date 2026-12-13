import type { Lookup } from '../services/contracts';
import { BADGE_BACKGROUND, BADGE_TEXT } from '../ui/badge-colors';
import { BADGE_DEBOUNCE_MS, BadgeController, type BadgeDeps } from './badge';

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
    action: {
      setBadgeText: jest.fn(async (_: { tabId?: number; text: string }) => undefined),
      setBadgeBackgroundColor: jest.fn(async (_: { tabId?: number; color: string }) => undefined),
      setBadgeTextColor: jest.fn(async (_: { tabId?: number; color: string }) => undefined),
    },
    tabs: {
      get: jest.fn(async (id: number) => ({ id, url: PAGE, incognito: false })),
      query: jest.fn(async (_: object): Promise<Array<{ id?: number }>> => [{ id: 1 }, { id: 2 }, {}]),
    },
  } satisfies BadgeDeps;
  const badge = new BadgeController(deps);
  const texts = () => deps.action.setBadgeText.mock.calls.map(([a]) => a);
  return {
    deps,
    badge,
    forUrl,
    texts,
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
  it('shows the count for a known page, in the theme colours', async () => {
    const w = world();
    w.badge.onUpdated(7, { status: 'complete' }, { id: 7, url: PAGE });
    await settle();
    expect(w.texts()).toEqual([{ tabId: 7, text: '3' }]);
    expect(w.deps.action.setBadgeBackgroundColor).toHaveBeenCalledWith({ tabId: 7, color: BADGE_BACKGROUND });
    expect(w.deps.action.setBadgeTextColor).toHaveBeenCalledWith({ tabId: 7, color: BADGE_TEXT });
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

  it('clears every badge when lookups go off, and drops an answer still in flight', async () => {
    const w = world();
    w.holdLookups();
    w.badge.onUpdated(7, { status: 'complete' }, { id: 7, url: PAGE });
    await settle();

    w.deps.lookups.active.mockResolvedValue(false);
    await w.badge.refresh();
    expect(w.texts()).toEqual([
      { tabId: 1, text: '' },
      { tabId: 2, text: '' },
    ]);

    w.releaseLookup();
    await settle(0);
    expect(w.texts()).toHaveLength(2);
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
