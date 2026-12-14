/**
 * The worker's preview request, as the content script answers it: labels
 * and selectors in, whether a preview is shown out, never page content.
 * Only the worker may ask; a page (another content script) is refused.
 */
import { createBus, createMemoryHub, createMemoryTransport } from '@exo/messaging';
import {
  CONTENT_PREVIEW,
  MAX_PREVIEW_INCLUDE,
  MAX_PREVIEW_LABEL,
  MAX_PREVIEW_PIPELINE,
  MAX_PREVIEW_SELECTOR,
  UntrustedSender,
  type ContentProtocol,
} from '../protocol';
import type { PreviewSource } from './overlay';
import { servePreview, type Previewer } from './serve';

// jsdom has no structuredClone; the bus probes payloads with it.
const g = globalThis as { structuredClone?: (v: unknown) => unknown };
const had = g.structuredClone;
beforeAll(() => {
  g.structuredClone ??= (v) => JSON.parse(JSON.stringify(v));
});
afterAll(() => {
  g.structuredClone = had;
});

const WORKER = { context: 'background', trusted: true };

function fake() {
  const shown: PreviewSource[] = [];
  let removed = 0;
  const previewer: Previewer = {
    show: (s) => void shown.push(s),
    remove: () => void (removed += 1),
  };
  return { previewer, shown, removed: () => removed };
}

function handlerOf(previewer: Previewer) {
  const handlers: Array<(m: unknown) => unknown> = [];
  const bus = { onMessage: (_t: string, h: (m: unknown) => unknown) => (handlers.push(h), () => {}) };
  servePreview(bus as never, previewer);
  return (data: unknown, sender: unknown = WORKER) => handlers[0]({ data, sender });
}

describe('servePreview', () => {
  it('over the bus: the page preview is drawn and the answer is only whether it is shown', async () => {
    const hub = createMemoryHub();
    const content = createBus<ContentProtocol>({ transport: createMemoryTransport({ hub }), context: 'content-script' });
    const background = createBus<ContentProtocol>({ transport: createMemoryTransport({ hub }), context: 'background' });
    const f = fake();
    const off = servePreview(content, f.previewer);
    await expect(background.send(CONTENT_PREVIEW, { show: 'page', pipeline: 'text.long' })).resolves.toStrictEqual({ shown: true });
    expect(f.shown).toEqual([{ kind: 'page', pipeline: 'text.long', include: [] }]);
    off();
  });

  it('a page preview: the pipeline and include selectors are passed on, nothing else', async () => {
    const f = fake();
    const answer = await handlerOf(f.previewer)({
      show: 'page',
      pipeline: 'text.long',
      include: ['div.ad-slot'],
      content: 'planted',
      markdown: 'planted',
    });
    expect(answer).toStrictEqual({ shown: true });
    expect(f.shown).toStrictEqual([{ kind: 'page', pipeline: 'text.long', include: ['div.ad-slot'] }]);
  });

  it('a page a pending capture holds: includable is passed on; anything but a boolean is refused', async () => {
    const f = fake();
    const ask = handlerOf(f.previewer);
    await expect(ask({ show: 'page', include: ['div.ad-slot'], includable: true })).resolves.toEqual({ shown: true });
    expect(f.shown).toStrictEqual([{ kind: 'page', include: ['div.ad-slot'], includable: true }]);
    await expect(ask({ show: 'page', includable: 'yes' })).rejects.toBeInstanceOf(TypeError);
    await expect(ask({ show: 'page', includable: false })).resolves.toEqual({ shown: true });
    expect(f.shown.at(-1)).toStrictEqual({ kind: 'page', include: [] });
  });

  it('no pipeline: the label says the default', async () => {
    const f = fake();
    await handlerOf(f.previewer)({ show: 'page' });
    expect(f.shown).toStrictEqual([{ kind: 'page', include: [] }]);
  });

  it('a server-fetched pipeline: the label alone (S-17), no outline', async () => {
    const f = fake();
    await expect(handlerOf(f.previewer)({ show: 'server', label: 'Will be ingested · url.repo' })).resolves.toStrictEqual({
      shown: true,
    });
    expect(f.shown).toStrictEqual([{ kind: 'server', label: 'Will be ingested · url.repo' }]);
  });

  it('none: the preview comes off the page', async () => {
    const f = fake();
    await expect(handlerOf(f.previewer)({ show: 'none' })).resolves.toStrictEqual({ shown: false });
    expect(f.removed()).toBe(1);
    expect(f.shown).toEqual([]);
  });

  it.each<[string, unknown]>([
    ['no request', undefined],
    ['an unknown show', { show: 'everything' }],
    ['a pipeline that is not text', { show: 'page', pipeline: 5 }],
    ['an over-long pipeline', { show: 'page', pipeline: 'p'.repeat(MAX_PREVIEW_PIPELINE + 1) }],
    ['include that is not a list', { show: 'page', include: 'div' }],
    ['too many include selectors', { show: 'page', include: Array.from({ length: MAX_PREVIEW_INCLUDE + 1 }, (_, i) => `#b${i}`) }],
    ['an over-long include selector', { show: 'page', include: ['d'.repeat(MAX_PREVIEW_SELECTOR + 1)] }],
    ['an empty include selector', { show: 'page', include: [''] }],
    ['a server label that is not text', { show: 'server', label: { text: 'x' } }],
    ['an empty server label', { show: 'server', label: '' }],
    ['an over-long server label', { show: 'server', label: 'l'.repeat(MAX_PREVIEW_LABEL + 1) }],
  ])('%s: refused, nothing drawn', async (_, data) => {
    const f = fake();
    await expect(handlerOf(f.previewer)(data)).rejects.toThrow(TypeError);
    expect(f.shown).toEqual([]);
    expect(f.removed()).toBe(0);
  });

  it.each<[string, unknown]>([
    ['another tab (a page)', { context: 'content-script', trusted: true, tabId: 3 }],
    ['an untrusted sender', { context: 'background', trusted: false }],
  ])('refuses %s: nothing drawn or removed', async (_, sender) => {
    const f = fake();
    const ask = handlerOf(f.previewer);
    await expect(ask({ show: 'page' }, sender)).rejects.toThrow(UntrustedSender);
    await expect(ask({ show: 'none' }, sender)).rejects.toThrow(UntrustedSender);
    expect(f.shown).toEqual([]);
    expect(f.removed()).toBe(0);
  });

  it('a preview that fails to draw answers not shown', async () => {
    const ask = handlerOf({
      show: () => {
        throw new Error('no body');
      },
      remove: () => undefined,
    });
    await expect(ask({ show: 'page' })).resolves.toStrictEqual({ shown: false });
  });
});
