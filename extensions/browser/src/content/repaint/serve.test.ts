/**
 * The worker's paint and unpaint requests, as the content script answers
 * them: only the worker may ask, the request is checked before the page is
 * touched, and highlights meant for another page are refused.
 */
import { createBus, createMemoryHub, createMemoryTransport } from '@exo/messaging';
import { CONTENT_PAINT, CONTENT_UNPAINT, UntrustedSender, type ContentProtocol } from '../protocol';
import type { PaintRequest } from './request';
import { PageMismatch, servePainter } from './serve';

const g = globalThis as { structuredClone?: (v: unknown) => unknown };
const had = g.structuredClone;
beforeAll(() => {
  g.structuredClone ??= (v) => JSON.parse(JSON.stringify(v));
});
afterAll(() => {
  g.structuredClone = had;
});

const REQ: PaintRequest = {
  url: 'https://example.com/a',
  highlights: [
    { id: 'o1', anchor: { exact: 'quote', prefix: '', suffix: '' }, stance: 'agree', note: '', capturedAt: '2026-11-03T09:01:00Z' },
  ],
};

function fakePainter() {
  return {
    paint: jest.fn((req: PaintRequest) => ({ painted: req.highlights.map((h) => h.id), missing: [] })),
    unpaint: jest.fn(),
  };
}

function handlersOf(painter: ReturnType<typeof fakePainter>, href = 'https://Example.com/a#frag') {
  const handlers = new Map<string, (m: unknown) => unknown>();
  const bus = { onMessage: (t: string, h: (m: unknown) => unknown) => (handlers.set(t, h), () => {}) };
  servePainter(bus as never, painter, { href });
  const worker = { context: 'background', trusted: true };
  return {
    paint: (data: unknown, sender: object = worker) => handlers.get(CONTENT_PAINT)!({ data, sender }),
    unpaint: (sender: object = worker) => handlers.get(CONTENT_UNPAINT)!({ data: {}, sender }),
  };
}

describe('servePainter', () => {
  it('paints and unpaints at the worker’s request, over the bus', async () => {
    const hub = createMemoryHub();
    const content = createBus<ContentProtocol>({ transport: createMemoryTransport({ hub }), context: 'content-script' });
    const background = createBus<ContentProtocol>({ transport: createMemoryTransport({ hub }), context: 'background' });
    const painter = fakePainter();
    const off = servePainter(content, painter, { href: 'https://example.com/a' });
    await expect(background.send(CONTENT_PAINT, REQ)).resolves.toEqual({ painted: ['o1'], missing: [] });
    await expect(background.send(CONTENT_UNPAINT, {})).resolves.toEqual({ ok: true });
    expect(painter.unpaint).toHaveBeenCalledTimes(1);
    off();
  });

  it('refuses senders that are not the worker; nothing painted or cleared', async () => {
    const painter = fakePainter();
    const h = handlersOf(painter);
    await expect(h.paint(REQ, { context: 'content-script', trusted: true, tabId: 3 })).rejects.toBeInstanceOf(UntrustedSender);
    await expect(h.paint(REQ, { context: 'background', trusted: false })).rejects.toBeInstanceOf(UntrustedSender);
    await expect(h.unpaint({ context: 'content-script', trusted: true, tabId: 3 })).rejects.toBeInstanceOf(UntrustedSender);
    expect(painter.paint).not.toHaveBeenCalled();
    expect(painter.unpaint).not.toHaveBeenCalled();
  });

  it('highlights for another page are refused: the page is compared canonical to canonical', async () => {
    const painter = fakePainter();
    const h = handlersOf(painter);
    await expect(h.paint(REQ)).resolves.toEqual({ painted: ['o1'], missing: [] });
    await expect(h.paint({ ...REQ, url: 'https://example.com/b' })).rejects.toBeInstanceOf(PageMismatch);
    expect(painter.paint).toHaveBeenCalledTimes(1);
  });

  it('a malformed or oversized request is refused before the page is touched', async () => {
    const painter = fakePainter();
    const h = handlersOf(painter);
    await expect(h.paint({ ...REQ, highlights: [{ id: 'o1' }] })).rejects.toBeInstanceOf(TypeError);
    expect(painter.paint).not.toHaveBeenCalled();
  });
});
