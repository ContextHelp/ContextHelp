/** @jest-environment node */
import { SERVER_CHANGED, type Capture } from '../models/captures';
import { createAutoResend } from './auto-resend';
import { memoryGuarded } from './testing/storage';

/** Held at `updatedAt` 10 unless given: after the worker started (clock 0). */
const held = (id: string, over: Partial<Capture> = {}) =>
  ({ id, state: 'held', error: SERVER_CHANGED, serverOrigin: 'https://old.example', updatedAt: 10, ...over }) as Capture;

function setup(list: Capture[], review: boolean | undefined, clock = { t: 0 }) {
  const reviewQueued = memoryGuarded<boolean>('reviewQueued', review);
  const sent: string[] = [];
  const refuse = new Set<string>();
  const resend = jest.fn(async (id: string) => {
    if (refuse.has(id)) throw new Error('refused');
    sent.push(id);
    const c = list.find((x) => x.id === id)!;
    c.state = 'queued';
  });
  const auto = createAutoResend({ reviewQueued, captures: { list: async () => list }, resend, now: () => clock.t });
  return { auto, sent, refuse, resend, reviewQueued, clock };
}

describe('queued captures after a server change', () => {
  it('review on (the default): nothing is resent', async () => {
    const { auto, resend } = setup([held('a')], true);
    await auto.run();
    expect(resend).not.toHaveBeenCalled();
  });

  it('review setting unreadable: treated as on, nothing is resent', async () => {
    const { auto, resend, reviewQueued } = setup([held('a')], true);
    reviewQueued.cause = 'unreadable';
    await auto.run();
    expect(resend).not.toHaveBeenCalled();
  });

  it('review off: every capture held for the server change is resent to the server now saved', async () => {
    const { auto, sent } = setup([held('a'), held('b')], false);
    await auto.run();
    expect(sent).toEqual(['a', 'b']);
  });

  it('review off: leaves captures held for another reason, and every other state', async () => {
    const list = [
      held('unreadable', { error: 'Server setting unreadable, re-save in options.' }),
      held('queued', { state: 'queued' }),
      held('failed', { state: 'failed' }),
      held('unauthorized', { state: 'unauthorized' }),
    ];
    const { auto, resend } = setup(list, false);
    await auto.run();
    expect(resend).not.toHaveBeenCalled();
  });

  it('review turned on during a pass: the captures not yet resent stay held', async () => {
    const { auto, sent, resend, reviewQueued } = setup([held('a'), held('b'), held('c')], false);
    resend.mockImplementationOnce(async (id: string) => {
      sent.push(id);
      reviewQueued.value = true;
    });
    await auto.run();
    expect(sent).toEqual(['a']);
  });

  it('a refused resend keeps the capture held and is not tried again until the server changes', async () => {
    const { auto, sent, refuse, resend } = setup([held('a'), held('b')], false);
    refuse.add('a');
    await auto.run();
    expect(sent).toEqual(['b']);
    await auto.run();
    expect(resend.mock.calls.map(([id]) => id)).toEqual(['a', 'b']);
    refuse.clear();
    auto.serverChanged();
    await auto.run();
    expect(sent).toEqual(['b', 'a']);
  });

  it('runs once at a time; a run asked for meanwhile follows it', async () => {
    const list = [held('a')];
    const { auto, resend } = setup(list, false);
    const first = auto.run();
    const second = auto.run();
    list.push(held('b'));
    await Promise.all([first, second]);
    expect(resend.mock.calls.map(([id]) => id)).toEqual(['a', 'b']);
  });

  it('review turned off: captures held before stay held for the user; one held after is resent', async () => {
    const list = [held('before', { updatedAt: 10 })];
    const { auto, sent, reviewQueued, clock } = setup(list, true);
    await auto.run();
    clock.t = 20;
    reviewQueued.value = false;
    await auto.run();
    expect(sent).toEqual([]);
    list.push(held('after', { updatedAt: 30 }));
    clock.t = 30;
    await auto.run();
    expect(sent).toEqual(['after']);
    expect(list[0].state).toBe('held');
  });

  it('review turned off before any pass ran: captures held while it was on stay held', async () => {
    const { auto, sent, reviewQueued, clock } = setup([held('before', { updatedAt: 10 })], true);
    clock.t = 20;
    reviewQueued.value = false;
    await auto.run();
    expect(sent).toEqual([]);
  });

  it('review off when the worker starts: captures held before it started stay held', async () => {
    const { auto, sent } = setup([held('old', { updatedAt: 10 }), held('new', { updatedAt: 200 })], false, { t: 100 });
    await auto.run();
    expect(sent).toEqual(['new']);
  });
});
