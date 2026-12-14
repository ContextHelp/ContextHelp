import { createPanel, type PanelTarget } from '@exo/cli/panel';
import type { KnowledgeObject } from '../api/types';
import type { SearchPage, SearchParams } from '../data/source';
import { SidepanelWorker } from '../worker/page';
import { sidebarNavigator } from '../worker/testing/navigator';
import { DEBOUNCE_MS, MAX_DESCRIPTION, Omnibox, SUGGESTIONS, describeObject, registerOmnibox, type OmniboxLike, type Suggestion } from './omnibox';

const obj = (id: string, extra: Partial<KnowledgeObject> = {}): KnowledgeObject => ({
  id,
  type: 'article',
  created_at: '2026-12-01T00:00:00Z',
  updated_at: '2026-12-02T00:00:00Z',
  ...extra,
});

function deferred<T>() {
  let resolve!: (v: T) => void;
  let reject!: (e: unknown) => void;
  const promise = new Promise<T>((res, rej) => ((resolve = res), (reject = rej)));
  return { promise, resolve, reject };
}

// A real Navigator over a Chrome-shaped panel: sidePanel.open needs a window.
const sideOpen = jest.fn<Promise<void>, [PanelTarget]>();
const panel = createPanel({ sidePanel: { open: sideOpen, setPanelBehavior: jest.fn() } });

let search: jest.Mock<Promise<SearchPage>, [string, SearchParams]>;
let windowId: jest.Mock<Promise<number | undefined>, []>;
let routes: ReturnType<typeof sidebarNavigator>['store']['writes'];
let omnibox: Omnibox;

function setup() {
  const { navigator, store } = sidebarNavigator(panel);
  routes = store.writes;
  omnibox = new Omnibox({
    search: (q, p) => search(q, p),
    navigate: (t, at) => navigator.navigate(t, at),
    sidepanel: new SidepanelWorker(navigator),
    currentWindowId: () => windowId(),
  });
}

beforeEach(() => {
  jest.useFakeTimers();
  sideOpen.mockReset().mockResolvedValue(undefined);
  search = jest.fn().mockResolvedValue({ items: [obj('o1', { summaries: ['Rust book\nmore'] }), obj('o2', { source: 'https://e.test/x' })] });
  windowId = jest.fn().mockResolvedValue(7);
  setup();
});

afterEach(() => {
  jest.useRealTimers();
});

/** Let resolved promises run. */
const flush = async () => {
  for (let i = 0; i < 5; i++) await Promise.resolve();
};

describe('omnibox suggestions', () => {
  it('asks the knowledge search for five rows after the debounce and suggests them', async () => {
    const suggest = jest.fn<void, [Suggestion[]]>();
    omnibox.changed('  rust ', suggest);
    jest.advanceTimersByTime(DEBOUNCE_MS - 1);
    expect(search).not.toHaveBeenCalled();
    jest.advanceTimersByTime(1);
    expect(search).toHaveBeenCalledTimes(1);
    expect(search).toHaveBeenCalledWith('rust', { limit: SUGGESTIONS, profile: null });
    expect(SUGGESTIONS).toBe(5);
    await flush();
    expect(suggest).toHaveBeenCalledWith([
      { content: 'o1', description: 'Rust book' },
      { content: 'o2', description: 'https://e.test/x' },
    ]);
  });

  it('sends one request for a burst of keystrokes: the last text', async () => {
    const suggest = jest.fn();
    omnibox.changed('r', suggest);
    jest.advanceTimersByTime(100);
    omnibox.changed('ru', suggest);
    jest.advanceTimersByTime(100);
    omnibox.changed('rus', suggest);
    jest.advanceTimersByTime(DEBOUNCE_MS);
    expect(search).toHaveBeenCalledTimes(1);
    expect(search.mock.calls[0][0]).toBe('rus');
  });

  it('drops a response that arrives after a newer request', async () => {
    const first = deferred<SearchPage>();
    const second = deferred<SearchPage>();
    search.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    const oldSuggest = jest.fn();
    const newSuggest = jest.fn();
    omnibox.changed('old', oldSuggest);
    jest.advanceTimersByTime(DEBOUNCE_MS);
    omnibox.changed('new', newSuggest);
    jest.advanceTimersByTime(DEBOUNCE_MS);
    second.resolve({ items: [obj('n1', { summaries: ['New'] })] });
    await flush();
    first.resolve({ items: [obj('x1', { summaries: ['Old'] })] });
    await flush();
    expect(oldSuggest).not.toHaveBeenCalled();
    expect(newSuggest).toHaveBeenCalledTimes(1);
    expect(newSuggest).toHaveBeenCalledWith([{ content: 'n1', description: 'New' }]);
  });

  it('suggests nothing once the input was entered or cancelled', async () => {
    const pending = deferred<SearchPage>();
    search.mockReturnValueOnce(pending.promise);
    const suggest = jest.fn();
    omnibox.changed('rust', suggest);
    jest.advanceTimersByTime(DEBOUNCE_MS);
    omnibox.cancelled();
    pending.resolve({ items: [obj('o1')] });
    await flush();
    expect(suggest).not.toHaveBeenCalled();

    omnibox.changed('rust', suggest);
    omnibox.cancelled();
    jest.advanceTimersByTime(DEBOUNCE_MS);
    expect(search).toHaveBeenCalledTimes(1);
  });

  it('sends nothing for blank or over-long text', async () => {
    const suggest = jest.fn();
    omnibox.changed('   ', suggest);
    omnibox.changed('x'.repeat(513), suggest);
    jest.advanceTimersByTime(DEBOUNCE_MS);
    await flush();
    expect(search).not.toHaveBeenCalled();
    expect(suggest).toHaveBeenLastCalledWith([]);
  });

  it('suggests nothing when the search fails, and logs no query', async () => {
    const warn = jest.spyOn(console, 'warn').mockImplementation(() => {});
    search.mockRejectedValueOnce(Object.assign(new Error('secret query text'), { name: 'Unauthorized' }));
    const suggest = jest.fn();
    omnibox.changed('secret query text', suggest);
    jest.advanceTimersByTime(DEBOUNCE_MS);
    await flush();
    expect(suggest).not.toHaveBeenCalled();
    expect(JSON.stringify(warn.mock.calls)).not.toContain('secret');
    warn.mockRestore();
  });
});

describe('describeObject', () => {
  it('uses the row title the sidebar shows', () => {
    expect(describeObject(obj('o1', { summaries: ['', ' First line \nsecond'] }))).toBe('First line');
    expect(describeObject(obj('o1', { source: 'https://e.test/' }))).toBe('https://e.test/');
    expect(describeObject(obj('o9'))).toBe('o9');
  });

  it('keeps out what Chrome would read as markup, the same text on every browser', () => {
    expect(describeObject(obj('o1', { summaries: ['R&D <b>bold</b> "q" \'a\''] }))).toBe('R＆D ‹b>bold‹/b> "q" \'a\'');
  });

  it('drops control characters and bounds the length', () => {
    expect(describeObject(obj('o1', { summaries: ['a\u0000b\u001fc\u007f'] }))).toBe('abc');
    const long = describeObject(obj('o1', { summaries: ['y'.repeat(500)] }));
    expect(Array.from(long)).toHaveLength(MAX_DESCRIPTION);
    expect(long.endsWith('…')).toBe(true);
  });
});

describe('omnibox enter', () => {
  it('opens the side panel on the current window with the typed query as a search', async () => {
    omnibox.started();
    await flush();
    await omnibox.entered('  rust book ', 'currentTab');
    expect(sideOpen).toHaveBeenCalledWith({ windowId: 7 });
    expect(routes).toEqual([{ path: '/browse?q=rust%20book', windowId: 7 }]);
  });

  it('opens the panel before anything is awaited (the gesture must still hold)', () => {
    omnibox.started();
    return flush().then(() => {
      void omnibox.entered('rust', 'currentTab');
      expect(sideOpen).toHaveBeenCalledTimes(1);
    });
  });

  it('opens a picked suggestion as its object, not as a search', async () => {
    omnibox.started();
    const suggest = jest.fn();
    omnibox.changed('rust', suggest);
    jest.advanceTimersByTime(DEBOUNCE_MS);
    await flush();
    await omnibox.entered('o1', 'currentTab');
    expect(routes).toEqual([{ path: '/objects/o1', windowId: 7 }]);
    expect(search).toHaveBeenCalledTimes(1);
  });

  it('reads the window again as the user types', async () => {
    omnibox.started();
    await flush();
    windowId.mockResolvedValue(9);
    omnibox.changed('r', jest.fn());
    await flush();
    await omnibox.entered('r', 'currentTab');
    expect(sideOpen).toHaveBeenCalledWith({ windowId: 9 });
  });

  it('with no known window still hands the search to an open sidebar', async () => {
    windowId.mockResolvedValue(undefined);
    sideOpen.mockRejectedValue(new Error('No window'));
    omnibox.started();
    await flush();
    await expect(omnibox.entered('rust', 'currentTab')).rejects.toThrow();
    expect(routes).toEqual([{ path: '/browse?q=rust', windowId: undefined }]);
  });
});

describe('registerOmnibox', () => {
  it('wires the four omnibox events and logs failures without the query', async () => {
    const error = jest.spyOn(console, 'error').mockImplementation(() => {});
    const listeners: Record<string, (...a: never[]) => unknown> = {};
    const event = (name: string) => ({ addListener: (fn: (...a: never[]) => unknown) => void (listeners[name] = fn) });
    const api = {
      onInputStarted: event('started'),
      onInputChanged: event('changed'),
      onInputEntered: event('entered'),
      onInputCancelled: event('cancelled'),
    } as unknown as OmniboxLike;
    sideOpen.mockRejectedValue(new Error('boom'));
    registerOmnibox(api, omnibox);
    expect(Object.keys(listeners).sort()).toEqual(['cancelled', 'changed', 'entered', 'started']);
    (listeners.started as () => void)();
    await flush();
    (listeners.entered as unknown as (t: string, d: string) => void)('private words', 'currentTab');
    await flush();
    expect(sideOpen).toHaveBeenCalledWith({ windowId: 7 });
    expect(error).toHaveBeenCalled();
    expect(JSON.stringify(error.mock.calls)).not.toContain('private words');
    error.mockRestore();
  });
});
