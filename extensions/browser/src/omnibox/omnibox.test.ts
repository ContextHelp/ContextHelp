import { createPanel, type PanelTarget } from '@exo/cli/panel';
import type { KnowledgeObject } from '../api/types';
import { SidepanelWorker } from '../worker/page';
import { sidebarNavigator } from '../worker/testing/navigator';
import {
  DEBOUNCE_MS,
  MAX_DESCRIPTION,
  Omnibox,
  SUGGESTIONS,
  describeObject,
  registerOmnibox,
  type FocusedWindow,
  type OmniboxLike,
  type Suggestion,
} from './omnibox';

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

let search: jest.Mock<Promise<KnowledgeObject[] | null>, [string, number]>;
let focused: jest.Mock<Promise<FocusedWindow | undefined>, []>;
let navigate: jest.Mock;
let showSearch: jest.Mock;
let routes: ReturnType<typeof sidebarNavigator>['store']['writes'];
let omnibox: Omnibox;

function setup() {
  const { navigator, store } = sidebarNavigator(panel);
  routes = store.writes;
  const sidepanel = new SidepanelWorker(navigator);
  navigate = jest.fn((t, at) => navigator.navigate(t, at));
  showSearch = jest.fn((q, at) => sidepanel.showSearch(q, at));
  omnibox = new Omnibox({
    suggest: (q, limit) => search(q, limit),
    navigate,
    sidepanel: { showSearch },
    currentWindow: () => focused(),
  });
}

const NORMAL: FocusedWindow = { windowId: 7, incognito: false };

beforeEach(() => {
  jest.useFakeTimers();
  sideOpen.mockReset().mockResolvedValue(undefined);
  search = jest.fn().mockResolvedValue([obj('o1', { summaries: ['Rust book\nmore'] }), obj('o2', { source: 'https://e.test/x' })]);
  focused = jest.fn().mockResolvedValue(NORMAL);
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
  it('asks the gated search for five rows after the debounce and suggests them', async () => {
    const suggest = jest.fn<void, [Suggestion[]]>();
    omnibox.changed('  rust ', suggest);
    jest.advanceTimersByTime(DEBOUNCE_MS - 1);
    await flush();
    expect(search).not.toHaveBeenCalled();
    jest.advanceTimersByTime(1);
    await flush();
    expect(search).toHaveBeenCalledTimes(1);
    expect(search).toHaveBeenCalledWith('rust', SUGGESTIONS);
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
    await flush();
    expect(search).toHaveBeenCalledTimes(1);
    expect(search.mock.calls[0][0]).toBe('rus');
  });

  it('drops a response that arrives after a newer request', async () => {
    const first = deferred<KnowledgeObject[] | null>();
    const second = deferred<KnowledgeObject[] | null>();
    search.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    const oldSuggest = jest.fn();
    const newSuggest = jest.fn();
    omnibox.changed('old', oldSuggest);
    jest.advanceTimersByTime(DEBOUNCE_MS);
    await flush();
    omnibox.changed('new', newSuggest);
    jest.advanceTimersByTime(DEBOUNCE_MS);
    await flush();
    second.resolve([obj('n1', { summaries: ['New'] })]);
    await flush();
    first.resolve([obj('x1', { summaries: ['Old'] })]);
    await flush();
    expect(oldSuggest).not.toHaveBeenCalled();
    expect(newSuggest).toHaveBeenCalledTimes(1);
    expect(newSuggest).toHaveBeenCalledWith([{ content: 'n1', description: 'New' }]);
  });

  it('suggests nothing once the input was entered or cancelled', async () => {
    const pending = deferred<KnowledgeObject[] | null>();
    search.mockReturnValueOnce(pending.promise);
    const suggest = jest.fn();
    omnibox.changed('rust', suggest);
    jest.advanceTimersByTime(DEBOUNCE_MS);
    await flush();
    omnibox.cancelled();
    pending.resolve([obj('o1')]);
    await flush();
    expect(suggest).not.toHaveBeenCalled();

    omnibox.changed('rust', suggest);
    omnibox.cancelled();
    jest.advanceTimersByTime(DEBOUNCE_MS);
    await flush();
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

  it('suggests no rows when the lookup gate refuses', async () => {
    search.mockResolvedValueOnce(null);
    const suggest = jest.fn();
    omnibox.changed('rust', suggest);
    jest.advanceTimersByTime(DEBOUNCE_MS);
    await flush();
    expect(suggest).toHaveBeenCalledWith([]);
    await omnibox.entered('o1', 'currentTab');
    expect(navigate).not.toHaveBeenCalled();
    expect(routes).toEqual([{ path: '/browse?q=o1', windowId: 7 }]);
  });
});

describe('omnibox in a private or unknown window', () => {
  it.each<[string, () => Promise<FocusedWindow | undefined>]>([
    ['private', async () => ({ windowId: 7, incognito: true })],
    ['unknown: no incognito field', async () => ({ windowId: 7 })],
    ['unknown: no focused tab', async () => undefined],
    ['unknown: the read failed', async () => Promise.reject(new Error('no window'))],
  ])('%s: typing and Enter send nothing', async (_, read) => {
    focused.mockImplementation(read);
    const suggest = jest.fn();
    omnibox.started();
    omnibox.changed('rust', suggest);
    jest.advanceTimersByTime(DEBOUNCE_MS);
    await flush();
    expect(search).not.toHaveBeenCalled();
    expect(suggest).toHaveBeenCalledWith([]);
    await omnibox.entered('rust', 'currentTab');
    await omnibox.entered('o1', 'currentTab');
    expect(navigate).not.toHaveBeenCalled();
    expect(showSearch).not.toHaveBeenCalled();
    expect(sideOpen).not.toHaveBeenCalled();
    expect(routes).toEqual([]);
  });

  it('a search waits for the window read: none goes when it shows a private window', async () => {
    const read = deferred<FocusedWindow | undefined>();
    focused.mockReturnValue(read.promise);
    const suggest = jest.fn();
    omnibox.changed('rust', suggest);
    jest.advanceTimersByTime(DEBOUNCE_MS);
    await flush();
    expect(search).not.toHaveBeenCalled();
    read.resolve({ windowId: 7, incognito: true });
    await flush();
    expect(search).not.toHaveBeenCalled();
  });

  it('the latest read decides: a window that turned private sends nothing', async () => {
    omnibox.started();
    await flush();
    focused.mockResolvedValue({ windowId: 8, incognito: true });
    const suggest = jest.fn();
    omnibox.changed('rust', suggest);
    jest.advanceTimersByTime(DEBOUNCE_MS);
    await flush();
    await omnibox.entered('rust', 'currentTab');
    expect(search).not.toHaveBeenCalled();
    expect(showSearch).not.toHaveBeenCalled();
    expect(sideOpen).not.toHaveBeenCalled();
  });

  it('Enter before the latest read is in sends nothing, even after a normal read earlier', async () => {
    omnibox.started();
    await flush();
    const read = deferred<FocusedWindow | undefined>();
    focused.mockReturnValue(read.promise);
    omnibox.changed('rust', jest.fn());
    await omnibox.entered('rust', 'currentTab');
    read.resolve(NORMAL);
    await flush();
    jest.advanceTimersByTime(DEBOUNCE_MS);
    await flush();
    expect(search).not.toHaveBeenCalled();
    expect(showSearch).not.toHaveBeenCalled();
    expect(sideOpen).not.toHaveBeenCalled();
    expect(routes).toEqual([]);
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
    focused.mockResolvedValue({ windowId: 9, incognito: false });
    omnibox.changed('r', jest.fn());
    await flush();
    await omnibox.entered('r', 'currentTab');
    expect(sideOpen).toHaveBeenCalledWith({ windowId: 9 });
  });

  it('opens nothing for blank or over-long text', async () => {
    omnibox.started();
    await flush();
    await omnibox.entered('   ', 'currentTab');
    await omnibox.entered('x'.repeat(513), 'currentTab');
    expect(sideOpen).not.toHaveBeenCalled();
    expect(routes).toEqual([]);
  });

  it('opens a hand-typed object id as a search unless it was suggested', async () => {
    omnibox.started();
    await flush();
    await omnibox.entered('o1', 'currentTab');
    expect(navigate).not.toHaveBeenCalled();
    expect(routes).toEqual([{ path: '/browse?q=o1', windowId: 7 }]);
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
    // The rejection passes the panel's fallback attempt first: two rounds.
    await flush();
    await flush();
    expect(sideOpen).toHaveBeenCalledWith({ windowId: 7 });
    expect(error).toHaveBeenCalled();
    expect(JSON.stringify(error.mock.calls)).not.toContain('private words');
    error.mockRestore();
  });
});
