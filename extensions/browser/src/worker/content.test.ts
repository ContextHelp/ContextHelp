/** @jest-environment node */
import type { MessageBus } from '@exo/types';
import {
  CONTENT_EXTRACT,
  CONTENT_ITEMS,
  CONTENT_PAINT,
  CONTENT_PICK_STOP,
  CONTENT_PREVIEW,
  CONTENT_SELECTION,
  CONTENT_UNMARK,
  CONTENT_UNPAINT,
  MAX_SELECTION_PREVIEW,
  type ContentProtocol,
  type ExtractResult,
} from '../content/protocol';
import { CardGestures } from './card-gestures';
import {
  ITEMS_ALL_TIMEOUT_MS,
  ITEMS_SCOPE_TIMEOUT_MS,
  MAX_ITEMS_COUNT,
  PICK_TIMEOUT_MS,
  PREVIEW_TIMEOUT_MS,
  SELECTION_TIMEOUT_MS,
  contentClient,
} from './content';

function fakeBus(answer: unknown) {
  const sent: { type: string; data: unknown; options: unknown }[] = [];
  const bus = {
    send: async (type: string, data: unknown, options: unknown) => {
      sent.push({ type, data, options });
      return answer;
    },
  } as unknown as MessageBus<ContentProtocol>;
  return { bus, sent };
}

describe('contentClient', () => {
  const PAGE: ExtractResult = { kind: 'page', url: 'https://a.test/', title: 'A', content: '# A' };

  it('asks the content script of the named tab, once, never replayed', async () => {
    const { bus, sent } = fakeBus(PAGE);
    await expect(contentClient(bus, new CardGestures()).extract(4, 'page')).resolves.toEqual(PAGE);
    expect(sent).toEqual([{ type: CONTENT_EXTRACT, data: { kind: 'page' }, options: { target: { tabId: 4 }, maxReplays: 0 } }]);
  });

  it('waits for the user to pick an element', async () => {
    const { bus, sent } = fakeBus({ ...PAGE, kind: 'element', selector: 'main' });
    await contentClient(bus, new CardGestures()).extract(4, 'element');
    expect(sent[0].options).toEqual({ target: { tabId: 4 }, maxReplays: 0, timeoutMs: PICK_TIMEOUT_MS });
  });

  it("the side panel's pick: the staged list to the top frame, waiting for the user", async () => {
    const { bus, sent } = fakeBus({ ...PAGE, kind: 'element', selector: 'main' });
    await contentClient(bus, new CardGestures()).extract(4, 'element', { staged: ['figure', 'table'], frameId: 0 });
    expect(sent).toEqual([
      {
        type: CONTENT_EXTRACT,
        data: { kind: 'element', staged: ['figure', 'table'] },
        options: { target: { tabId: 4, frameId: 0 }, maxReplays: 0, timeoutMs: PICK_TIMEOUT_MS },
      },
    ]);
  });

  it("stopPick: the panel's Done picking to the tab's top frame; no answer is no error", async () => {
    const { bus, sent } = fakeBus({ ok: true });
    await contentClient(bus, new CardGestures()).stopPick(4);
    expect(sent).toEqual([{ type: CONTENT_PICK_STOP, data: {}, options: { target: { tabId: 4, frameId: 0 }, maxReplays: 0 } }]);
    const failing = { send: async () => Promise.reject(new Error('no content script')) } as unknown as MessageBus<ContentProtocol>;
    await expect(contentClient(failing, new CardGestures()).stopPick(4)).resolves.toBeUndefined();
  });

  it('capture mode: an element by selector, in the top frame, with no pick wait', async () => {
    const { bus, sent } = fakeBus({ ...PAGE, kind: 'element', selector: 'main' });
    await contentClient(bus, new CardGestures()).extract(4, 'element', { selector: 'main', frameId: 0 });
    expect(sent).toEqual([
      { type: CONTENT_EXTRACT, data: { kind: 'element', selector: 'main' }, options: { target: { tabId: 4, frameId: 0 }, maxReplays: 0 } },
    ]);
  });

  it('include anyway: a dropped block by selector, in the top frame', async () => {
    const { bus, sent } = fakeBus({ ...PAGE, kind: 'element', selector: 'div.ad' });
    await contentClient(bus, new CardGestures()).extract(4, 'element', { selector: 'div.ad', frameId: 0, dropped: true });
    expect(sent).toEqual([
      {
        type: CONTENT_EXTRACT,
        data: { kind: 'element', selector: 'div.ad', dropped: true },
        options: { target: { tabId: 4, frameId: 0 }, maxReplays: 0 },
      },
    ]);
  });

  it('capture mode: the page, in the top frame', async () => {
    const { bus, sent } = fakeBus(PAGE);
    await contentClient(bus, new CardGestures()).extract(4, 'page', { frameId: 0 });
    expect(sent[0]).toEqual({ type: CONTENT_EXTRACT, data: { kind: 'page' }, options: { target: { tabId: 4, frameId: 0 }, maxReplays: 0 } });
  });

  it('unmark: asks the top frame of the tab to clear the marks of exactly those captures', async () => {
    const { bus, sent } = fakeBus({ removed: 2 });
    await expect(contentClient(bus, new CardGestures()).unmark(4, ['c1', 'c2'])).resolves.toBe(2);
    expect(sent).toEqual([
      { type: CONTENT_UNMARK, data: { captureIds: ['c1', 'c2'] }, options: { target: { tabId: 4, frameId: 0 }, maxReplays: 0, timeoutMs: expect.any(Number) } },
    ]);
  });

  it('unmark: no content script in the tab (closed, navigated) is 0, not an error', async () => {
    const bus = { send: async () => Promise.reject(new Error('Receiving end does not exist.')) } as unknown as MessageBus<ContentProtocol>;
    await expect(contentClient(bus, new CardGestures()).unmark(4, ['c1'])).resolves.toBe(0);
  });

  it('refuses an answer for another kind than asked', async () => {
    const { bus } = fakeBus(PAGE);
    await expect(contentClient(bus, new CardGestures()).extract(4, 'selection')).rejects.toThrow('content: asked for selection, got page');
  });
});

describe('contentClient.items', () => {
  it('scope: asks the top frame for the picker counts, briefly', async () => {
    const { bus, sent } = fakeBus({ selected: 2, onPage: 12 });
    await expect(contentClient(bus, new CardGestures()).items(4, 'scope')).resolves.toEqual({ selected: 2, onPage: 12 });
    expect(sent).toEqual([
      { type: CONTENT_ITEMS, data: { op: 'scope' }, options: { target: { tabId: 4, frameId: 0 }, maxReplays: 0, timeoutMs: ITEMS_SCOPE_TIMEOUT_MS } },
    ]);
  });

  it('all: waits longer, the page stages every candidate', async () => {
    const { bus, sent } = fakeBus({ selected: 12, onPage: 12 });
    await expect(contentClient(bus, new CardGestures()).items(4, 'all')).resolves.toEqual({ selected: 12, onPage: 12 });
    expect(sent[0].options).toMatchObject({ timeoutMs: ITEMS_ALL_TIMEOUT_MS });
  });

  it('all with the sidebar\'s yes: the picker is told, and only for all', async () => {
    const { bus, sent } = fakeBus({ selected: 51, onPage: 51 });
    const client = contentClient(bus, new CardGestures());
    await client.items(4, 'all', { confirmed: true });
    await client.items(4, 'scope', { confirmed: true });
    await client.items(4, 'all', { confirmed: false });
    expect(sent.map((m) => m.data)).toEqual([{ op: 'all', confirmed: true }, { op: 'scope' }, { op: 'all' }]);
  });

  it.each<[string, unknown]>([
    ['no answer', undefined],
    ['text counts', { selected: '2', onPage: 3 }],
    ['a fraction', { selected: 1.5, onPage: 3 }],
    ['more selected than on the page', { selected: 4, onPage: 3 }],
    ['a count past the limit', { selected: 0, onPage: MAX_ITEMS_COUNT + 1 }],
    ['page text', { selected: 1, onPage: 3, title: 'secret' }],
  ])('an answer with %s is not believed past its counts', async (name, answer) => {
    const { bus } = fakeBus(answer);
    const r = await contentClient(bus, new CardGestures()).items(4, 'scope');
    if (name === 'page text') expect(r).toEqual({ selected: 1, onPage: 3 });
    else expect(r).toBeNull();
  });

  it('no content script: null, not an error', async () => {
    const bus = { send: async () => Promise.reject(new Error('Receiving end does not exist.')) } as unknown as MessageBus<ContentProtocol>;
    await expect(contentClient(bus, new CardGestures()).items(4, 'all')).resolves.toBeNull();
  });
});

describe('contentClient.selection', () => {
  it('asks the top frame for the selection, briefly, never replayed', async () => {
    const { bus, sent } = fakeBus({ text: 'Apples grow on trees.', length: 21 });
    await expect(contentClient(bus, new CardGestures()).selection(4)).resolves.toEqual({ text: 'Apples grow on trees.', length: 21 });
    expect(sent).toEqual([
      { type: CONTENT_SELECTION, data: {}, options: { target: { tabId: 4, frameId: 0 }, maxReplays: 0, timeoutMs: SELECTION_TIMEOUT_MS } },
    ]);
  });

  it('nothing selected comes back as empty text', async () => {
    const { bus } = fakeBus({ text: '', length: 0 });
    await expect(contentClient(bus, new CardGestures()).selection(4)).resolves.toEqual({ text: '', length: 0 });
  });

  it.each<[string, unknown]>([
    ['no answer', undefined],
    ['text that is not a string', { text: 7, length: 1 }],
    ['a preview over the limit', { text: 'a'.repeat(MAX_SELECTION_PREVIEW + 1), length: MAX_SELECTION_PREVIEW + 1 }],
    ['a length shorter than the preview', { text: 'abc', length: 2 }],
    ['a fractional length', { text: 'abc', length: 3.5 }],
    ['text but no length', { text: 'abc' }],
  ])('an answer with %s is not believed', async (_, answer) => {
    const { bus } = fakeBus(answer);
    await expect(contentClient(bus, new CardGestures()).selection(4)).resolves.toBeNull();
  });

  it('keeps only the text and the length', async () => {
    const { bus } = fakeBus({ text: 'abc', length: 3, url: 'https://a.test/secret' });
    await expect(contentClient(bus, new CardGestures()).selection(4)).resolves.toEqual({ text: 'abc', length: 3 });
  });

  it('no content script: null, not an error', async () => {
    const bus = { send: async () => Promise.reject(new Error('Receiving end does not exist.')) } as unknown as MessageBus<ContentProtocol>;
    await expect(contentClient(bus, new CardGestures()).selection(4)).resolves.toBeNull();
  });
});

describe('contentClient.preview', () => {
  function bus(answer: unknown) {
    const sent: { type: string; data: unknown; options: unknown }[] = [];
    const b = {
      send: async (type: string, data: unknown, options: unknown) => {
        sent.push({ type, data, options });
        if (answer instanceof Error) throw answer;
        return answer;
      },
    } as unknown as MessageBus<ContentProtocol>;
    return { bus: b, sent };
  }

  it('asks the top frame of the tab, once, never replayed', async () => {
    const { bus: b, sent } = bus({ shown: true });
    await expect(contentClient(b, new CardGestures()).preview(4, { show: 'page', pipeline: 'text.long' })).resolves.toBe(true);
    expect(sent).toEqual([
      {
        type: CONTENT_PREVIEW,
        data: { show: 'page', pipeline: 'text.long' },
        options: { target: { tabId: 4, frameId: 0 }, maxReplays: 0, timeoutMs: PREVIEW_TIMEOUT_MS },
      },
    ]);
  });

  it('the answer is reduced to whether the preview is shown: anything else the script adds is dropped', async () => {
    const { bus: b } = bus({ shown: true, markdown: '# planted', content: 'planted' });
    const shown = await contentClient(b, new CardGestures()).preview(4, { show: 'page' });
    expect(shown).toBe(true);
  });

  it.each<[string, unknown]>([
    ['not shown', { shown: false }],
    ['a malformed answer', { shown: 'yes' }],
    ['no answer', undefined],
    ['no content script in the tab', new Error('no receiver')],
  ])('%s: false', async (_, answer) => {
    const { bus: b } = bus(answer);
    await expect(contentClient(b, new CardGestures()).preview(4, { show: 'none' })).resolves.toBe(false);
  });
});

describe('contentClient paint', () => {
  const REQ = {
    url: 'https://a.test/',
    highlights: [
      { id: 'o1', anchor: { exact: 'q', prefix: '', suffix: '' }, stance: null, note: '', capturedAt: '2026-11-03T09:01:00Z' },
    ],
  };

  it('sends paint and unpaint to the top frame of the tab, never replayed', async () => {
    const sent: { type: string; data: unknown; options: unknown }[] = [];
    const bus = {
      send: async (type: string, data: unknown, options: unknown) => {
        sent.push({ type, data, options });
        return type === CONTENT_PAINT ? { painted: ['o1'], missing: [] } : { ok: true };
      },
    } as unknown as MessageBus<ContentProtocol>;
    const client = contentClient(bus, new CardGestures());
    await expect(client.paint(4, REQ)).resolves.toEqual({ painted: ['o1'], missing: [] });
    await client.unpaint(4);
    expect(sent).toEqual([
      { type: CONTENT_PAINT, data: REQ, options: { target: { tabId: 4, frameId: 0 }, maxReplays: 0 } },
      { type: CONTENT_UNPAINT, data: {}, options: { target: { tabId: 4, frameId: 0 }, maxReplays: 0 } },
    ]);
  });
});
