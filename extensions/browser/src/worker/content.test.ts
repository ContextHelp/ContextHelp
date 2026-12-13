/** @jest-environment node */
import type { MessageBus } from '@exo/types';
import { CONTENT_EXTRACT, type ContentProtocol, type ExtractResult } from '../content/protocol';
import { CardGestures } from './card-gestures';
import { PICK_TIMEOUT_MS, contentClient } from './content';

function fakeBus(answer: ExtractResult) {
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

  it('refuses an answer for another kind than asked', async () => {
    const { bus } = fakeBus(PAGE);
    await expect(contentClient(bus, new CardGestures()).extract(4, 'selection')).rejects.toThrow('content: asked for selection, got page');
  });
});
