/** @jest-environment node */
import type { Capture } from '../../../models/captures';
import { GRANT_DENIED } from '../../../models/captures';
import type { CaptureRequest } from '../../../services/contracts';
import { NothingToSend, Refused, send, type Draft, type Senders } from './send';

const draft = (d: Partial<Draft> = {}): Draft => ({
  kind: 'page',
  tabId: 5,
  hint: '',
  note: '',
  stance: null,
  ...d,
});

function senders(list: Partial<Capture>[] = []) {
  const calls: string[] = [];
  const requests: CaptureRequest[] = [];
  let submitError: unknown;
  const s: Senders = {
    capture: {
      request: async (r) => {
        calls.push(`request ${r.kind}`);
        requests.push(r);
        return { captureId: 'c1' };
      },
      submit: async (ids) => {
        calls.push(`submit ${ids.join(',')}`);
        if (submitError) throw submitError;
      },
      list: async () => list as Capture[],
    },
  };
  return { s, calls, requests, failSubmit: (e: unknown) => (submitError = e) };
}

const invalidTransition = { name: 'InvalidTransition', message: 'capture: invalid transition sent -> queued' };

describe('send: one user action', () => {
  it.each(['page', 'selection'] as const)('%s: requests that kind for the tab, then submits exactly that capture', async (kind) => {
    const w = senders();
    await send(draft({ kind }), w.s);
    expect(w.calls).toEqual([`request ${kind}`, 'submit c1']);
    expect(w.requests[0]).toEqual({ kind, tabId: 5, meta: {} });
  });

  it('element: names the picked elements in order, so the worker reads them instead of starting the picker', async () => {
    const w = senders();
    await send(draft({ kind: 'element', selectors: ['main > table', 'figure'], note: 'n' }), w.s);
    expect(w.calls).toEqual(['request element', 'submit c1']);
    expect(w.requests[0]).toEqual({ kind: 'element', tabId: 5, selectors: ['main > table', 'figure'], meta: { note: 'n' } });
  });

  it('element with none picked: NothingToSend, nothing requested', async () => {
    const w = senders();
    await expect(send(draft({ kind: 'element', selectors: [] }), w.s)).rejects.toBeInstanceOf(NothingToSend);
    expect(w.requests).toEqual([]);
  });

  it('carries hints, mentions, note and the picked stance; never a profile (the worker stamps it)', async () => {
    const w = senders();
    await send(draft({ hint: '#go @project.ctxt plain \\@lit', note: ' why ', stance: 'agree' }), w.s);
    expect(w.requests[0].meta).toEqual({
      hints: ['go', 'plain', '@lit'],
      mentions: ['@project.ctxt'],
      note: 'why',
      stance: 'agree',
    });
  });

  it.each(['page', 'selection', 'element'] as const)('%s: no profile in what is sent', async (kind) => {
    const w = senders();
    await send(draft({ kind, selectors: ['main'], ...({ profile: 'work' } as object) }), w.s);
    expect(JSON.stringify(w.requests)).not.toContain('profile');
  });

  it('no stance field when none is picked', async () => {
    const w = senders();
    await send(draft({ stance: null }), w.s);
    expect(w.requests[0].meta).not.toHaveProperty('stance');
  });

  it('a capture without a tab sends nothing', async () => {
    const w = senders();
    await expect(send(draft({ tabId: undefined }), w.s)).rejects.toBeInstanceOf(NothingToSend);
    expect(w.calls).toEqual([]);
  });

  it('a re-clip answered with an already submitted capture counts as sent', async () => {
    const w = senders([{ id: 'c1', state: 'sent' }]);
    w.failSubmit(invalidTransition);
    await expect(send(draft(), w.s)).resolves.toBeUndefined();
  });

  it('a re-clip answered with a capture refused for site access throws its reason', async () => {
    const w = senders([{ id: 'c1', state: 'rejected', error: GRANT_DENIED }]);
    w.failSubmit(invalidTransition);
    const err = await send(draft(), w.s).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(Refused);
    expect((err as Error).message).toBe(GRANT_DENIED);
  });

  it("the worker's refusals pass through", async () => {
    const w = senders();
    const limit = { name: 'LimitReached', refusal: { left: 0, limit: 500 } };
    w.failSubmit(limit);
    await expect(send(draft(), w.s)).rejects.toBe(limit);
  });
});
