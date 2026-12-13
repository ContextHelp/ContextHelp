/**
 * The worker's "open the card" request, as the content script answers it:
 * no data comes with it; the script opens the card for its own selection.
 * Only the worker may ask.
 */
import { createBus, createMemoryHub, createMemoryTransport } from '@exo/messaging';
import { CONTENT_OPEN_CARD, UntrustedSender, serveCardOpener, type ContentProtocol } from './protocol';

// jsdom has no structuredClone; the bus probes payloads with it.
const g = globalThis as { structuredClone?: (v: unknown) => unknown };
const had = g.structuredClone;
beforeAll(() => {
  g.structuredClone ??= (v) => JSON.parse(JSON.stringify(v));
});
afterAll(() => {
  g.structuredClone = had;
});

describe('serveCardOpener', () => {
  it.each([true, false])('opens the card and answers whether it opened (%s)', async (opened) => {
    const hub = createMemoryHub();
    const content = createBus<ContentProtocol>({ transport: createMemoryTransport({ hub }), context: 'content-script' });
    const background = createBus<ContentProtocol>({ transport: createMemoryTransport({ hub }), context: 'background' });
    const open = jest.fn(async () => opened);
    const off = serveCardOpener(content, { open });
    await expect(background.send(CONTENT_OPEN_CARD, { gesture: 'g-1' })).resolves.toEqual({ opened });
    expect(open).toHaveBeenCalledTimes(1);
    expect(open).toHaveBeenCalledWith({ gesture: 'g-1' });
    off();
  });

  it('only the gesture id is passed on: the card reads its own selection', async () => {
    const handlers: Array<(m: unknown) => unknown> = [];
    const bus = { onMessage: (_t: string, h: (m: unknown) => unknown) => (handlers.push(h), () => {}) };
    const open = jest.fn(async () => true);
    serveCardOpener(bus as never, { open });
    await handlers[0]({
      data: { gesture: 'g-2', selection: 'planted', stance: 'agree' },
      sender: { context: 'background', trusted: true },
    });
    expect(open).toHaveBeenCalledWith({ gesture: 'g-2' });
  });

  it.each<[string, unknown]>([
    ['no gesture', {}],
    ['a gesture that is not text', { gesture: 5 }],
    ['an over-long gesture', { gesture: 'g'.repeat(200) }],
  ])('%s: no card, answered false', async (_, data) => {
    const handlers: Array<(m: unknown) => unknown> = [];
    const bus = { onMessage: (_t: string, h: (m: unknown) => unknown) => (handlers.push(h), () => {}) };
    const open = jest.fn(async () => true);
    serveCardOpener(bus as never, { open });
    await expect(handlers[0]({ data, sender: { context: 'background', trusted: true } })).resolves.toEqual({ opened: false });
    expect(open).not.toHaveBeenCalled();
  });

  it('refuses senders that are not the worker; the card stays shut', async () => {
    const handlers: Array<(m: unknown) => unknown> = [];
    const bus = { onMessage: (_t: string, h: (m: unknown) => unknown) => (handlers.push(h), () => {}) };
    const open = jest.fn(async () => true);
    serveCardOpener(bus as never, { open });
    const call = (sender: object) => handlers[0]({ data: { gesture: 'g-3' }, sender });
    await expect(call({ context: 'content-script', trusted: true, tabId: 4 })).rejects.toBeInstanceOf(UntrustedSender);
    await expect(call({ context: 'background', trusted: false })).rejects.toBeInstanceOf(UntrustedSender);
    expect(open).not.toHaveBeenCalled();
    await expect(call({ context: 'background', trusted: true })).resolves.toEqual({ opened: true });
  });

  it('a card that fails to open answers false, never the error', async () => {
    const handlers: Array<(m: unknown) => unknown> = [];
    const bus = { onMessage: (_t: string, h: (m: unknown) => unknown) => (handlers.push(h), () => {}) };
    serveCardOpener(bus as never, { open: async () => Promise.reject(new Error('boom')) });
    await expect(handlers[0]({ data: { gesture: 'g-4' }, sender: { context: 'background', trusted: true } })).resolves.toEqual({
      opened: false,
    });
  });
});
