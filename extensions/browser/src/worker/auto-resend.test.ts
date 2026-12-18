/** @jest-environment node */
import { SERVER_CHANGED, type Capture } from '../models/captures';
import { createMemoryStorageAdapter } from '@exo/testing';
import { REVIEW_OFF_KEY, createAutoResend, storedCutoff } from './auto-resend';
import { memoryGuarded } from './testing/storage';

/** Held at `updatedAt` 10 unless given: after the worker started (clock 0). */
const held = (id: string, over: Partial<Capture> = {}) =>
  ({ id, state: 'held', error: SERVER_CHANGED, serverOrigin: 'https://old.example', updatedAt: 10, ...over }) as Capture;

/** Where the time review was turned off is kept: shared by the workers of one test, as storage is across restarts. */
function memoryCutoff() {
  const box: { at?: number; failWrites?: boolean } = {};
  return {
    box,
    read: async () => box.at,
    write: async (at: number | undefined) => {
      if (box.failWrites) throw new Error('storage write failed');
      box.at = at;
    },
  };
}

function setup(list: Capture[], review: boolean | undefined, clock = { t: 0 }, cutoff = memoryCutoff()) {
  const reviewQueued = memoryGuarded<boolean>('reviewQueued', review);
  const sent: string[] = [];
  const refuse = new Set<string>();
  const resend = jest.fn(async (id: string) => {
    if (refuse.has(id)) throw new Error('refused');
    sent.push(id);
    const c = list.find((x) => x.id === id)!;
    c.state = 'queued';
  });
  const auto = createAutoResend({ reviewQueued, captures: { list: async () => list }, resend, cutoff, now: () => clock.t });
  /** The worker started again (memory gone), with review as stored now. */
  const restart = () =>
    createAutoResend({ reviewQueued, captures: { list: async () => list }, resend, cutoff, now: () => clock.t });
  return { auto, sent, refuse, resend, reviewQueued, clock, cutoff, restart };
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

  describe('the time review was turned off is kept across a worker restart', () => {
    it('a capture held after review was turned off is resent by a restarted worker; one held before stays held', async () => {
      const list = [held('before', { updatedAt: 10 })];
      const { auto, sent, reviewQueued, clock, restart } = setup(list, true);
      await auto.run();
      clock.t = 20;
      reviewQueued.value = false;
      await auto.run();
      list.push(held('after', { updatedAt: 50 }));
      clock.t = 100;
      await restart().run();
      expect(sent).toEqual(['after']);
    });

    it('review off when no time was kept: the first start is the cutoff, and it is kept', async () => {
      const list = [held('before', { updatedAt: 10 })];
      const { sent, clock, cutoff, restart } = setup(list, false, { t: 20 });
      await restart().run();
      expect(cutoff.box.at).toBe(20);
      list.push(held('after', { updatedAt: 50 }));
      clock.t = 100;
      await restart().run();
      expect(sent).toEqual(['after']);
    });

    it('review on: the kept time is cleared, so turning it off again starts a new cutoff', async () => {
      const list: Capture[] = [];
      const { reviewQueued, clock, cutoff, restart, sent } = setup(list, false, { t: 20 });
      await restart().run();
      reviewQueued.value = true;
      clock.t = 30;
      await restart().run();
      list.push(held('while-on', { updatedAt: 40 }));
      expect(cutoff.box.at).toBeUndefined();
      expect(sent).toEqual([]);
      reviewQueued.value = false;
      clock.t = 60;
      await restart().run();
      expect(sent).toEqual([]);
      expect(cutoff.box.at).toBe(60);
    });
  });

  describe('a failing write of the kept time', () => {
    it('clearing it fails while review is on: a capture held under review stays held when review is turned off again', async () => {
      const list: Capture[] = [];
      const { auto, sent, reviewQueued, clock, cutoff } = setup(list, false, { t: 20 });
      await auto.run();
      expect(cutoff.box.at).toBe(20);
      cutoff.box.failWrites = true;
      reviewQueued.value = true;
      clock.t = 30;
      await auto.run();
      expect(cutoff.box.at).toBe(20);
      list.push(held('while-on', { updatedAt: 40 }));
      cutoff.box.failWrites = false;
      reviewQueued.value = false;
      clock.t = 60;
      await auto.run();
      expect(sent).toEqual([]);
      expect(cutoff.box.at).toBe(60);
      list.push(held('after', { updatedAt: 70 }));
      clock.t = 70;
      await auto.run();
      expect(sent).toEqual(['after']);
    });

    it('writing it fails when review is seen off: nothing is resent until the cutoff is written', async () => {
      const list = [held('a', { updatedAt: 40 })];
      const { auto, sent, reviewQueued, clock, cutoff } = setup(list, true, { t: 20 });
      await auto.run();
      cutoff.box.failWrites = true;
      reviewQueued.value = false;
      clock.t = 30;
      await expect(auto.run()).resolves.toBeUndefined();
      expect(sent).toEqual([]);
      expect(cutoff.box.at).toBeUndefined();
      cutoff.box.failWrites = false;
      clock.t = 50;
      await auto.run();
      expect(cutoff.box.at).toBe(50);
      expect(sent).toEqual([]);
      list.push(held('b', { updatedAt: 60 }));
      await auto.run();
      expect(sent).toEqual(['b']);
    });
  });

  it('the kept time lives in the settings database; anything but a number reads as none', async () => {
    const adapter = createMemoryStorageAdapter();
    const cutoff = storedCutoff(adapter);
    await cutoff.write(20);
    expect(await adapter.get(REVIEW_OFF_KEY)).toBe(20);
    expect(await cutoff.read()).toBe(20);
    await adapter.set(REVIEW_OFF_KEY, 'soon');
    expect(await cutoff.read()).toBeUndefined();
    await cutoff.write(undefined);
    expect(await adapter.get(REVIEW_OFF_KEY)).toBeUndefined();
  });
});
