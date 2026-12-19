/** @jest-environment node */
import { SERVER_CHANGED, type Capture } from '../models/captures';
import { SETTINGS_DEFAULTS } from '../models/settings';
import { createAutoResend } from './auto-resend';
import { createSettingsStores, isReviewRecord, seedSettings } from './settings-store';
import { controllableAdapter, memoryReview } from './testing/storage';

/** Held at `updatedAt` 10 unless given. */
const held = (id: string, over: Partial<Capture> = {}) =>
  ({ id, state: 'held', error: SERVER_CHANGED, serverOrigin: 'https://old.example', updatedAt: 10, ...over }) as Capture;

function setup(list: Capture[], review: boolean | undefined, clock = { t: 0 }) {
  const reviewQueued = memoryReview(review, () => clock.t);
  const sent: string[] = [];
  const refuse = new Set<string>();
  const resend = jest.fn(async (id: string) => {
    if (refuse.has(id)) throw new Error('refused');
    sent.push(id);
    const c = list.find((x) => x.id === id)!;
    c.state = 'queued';
  });
  const auto = createAutoResend({ review: reviewQueued, captures: { list: async () => list }, resend });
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
      await reviewQueued.set(true);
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
    await reviewQueued.set(false);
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
    await reviewQueued.set(false);
    await auto.run();
    expect(sent).toEqual([]);
  });

  it('review read off with the time it was turned off: captures held before that time stay held', async () => {
    const { auto, sent } = setup([held('old', { updatedAt: 10 }), held('new', { updatedAt: 200 })], false, { t: 100 });
    await auto.run();
    expect(sent).toEqual(['new']);
  });
});

/** The settings database across worker restarts: each worker opens its stores afresh over the same storage. */
async function storedWorld() {
  const { adapter: base, ctl } = controllableAdapter();
  // A failed write fails a removal too.
  const adapter = {
    ...base,
    remove: async (key: string) => {
      if (ctl.failSet) throw new Error(`remove failed: ${key}`);
      return base.remove(key);
    },
  };
  const clock = { t: 0 };
  const list: Capture[] = [];
  const sent: string[] = [];
  const start = () => {
    const set = createSettingsStores({ adapter, now: () => clock.t });
    const auto = createAutoResend({
      review: set.stores.reviewQueued,
      captures: { list: async () => list },
      resend: async (id) => void sent.push(id),
    });
    return { review: set.stores.reviewQueued, auto, set };
  };
  const first = start();
  await seedSettings(first.set, { ...SETTINGS_DEFAULTS, instanceName: 'default', serverUrl: 'https://a.example' });
  return { ctl, clock, list, sent, first, start };
}

describe('the time review was turned off is stored with the setting', () => {
  it('a failed write while review is on, then a worker restart: nothing held under review is sent when review is turned off again', async () => {
    const w = await storedWorld();
    w.clock.t = 20;
    await w.first.review.set(false);
    await w.first.auto.run();
    w.clock.t = 30;
    await w.first.review.set(true);
    w.ctl.failSet = true;
    await w.first.auto.run();
    w.ctl.failSet = false;
    w.list.push(held('while-on', { updatedAt: 40 }));
    const second = w.start();
    w.clock.t = 60;
    await second.review.set(false);
    await second.auto.run();
    expect(w.sent).toEqual([]);
    w.list.push(held('after', { updatedAt: 70 }));
    await second.auto.run();
    expect(w.sent).toEqual(['after']);
  });

  it('turning review on fails to write: review stays off as stored, with the time it was turned off', async () => {
    const w = await storedWorld();
    w.clock.t = 20;
    await w.first.review.set(false);
    w.ctl.failSet = true;
    await expect(w.first.review.set(true)).rejects.toThrow();
    w.ctl.failSet = false;
    w.list.push(held('before', { updatedAt: 10 }), held('after', { updatedAt: 30 }));
    await w.start().auto.run();
    expect(w.sent).toEqual(['after']);
  });

  it('turning review off fails to write: review stays on, nothing is sent', async () => {
    const w = await storedWorld();
    w.list.push(held('a', { updatedAt: 40 }));
    w.clock.t = 20;
    w.ctl.failSet = true;
    await expect(w.first.review.set(false)).rejects.toThrow();
    w.ctl.failSet = false;
    await w.start().auto.run();
    expect(w.sent).toEqual([]);
  });

  it('a capture held after review was turned off is resent by a restarted worker; one held before stays held', async () => {
    const w = await storedWorld();
    w.list.push(held('before', { updatedAt: 10 }));
    w.clock.t = 20;
    await w.first.review.set(false);
    w.list.push(held('after', { updatedAt: 50 }));
    w.clock.t = 100;
    await w.start().auto.run();
    expect(w.sent).toEqual(['after']);
  });

  it('saving review off again keeps the time it was first turned off', async () => {
    const w = await storedWorld();
    w.clock.t = 20;
    await w.first.review.set(false);
    w.clock.t = 90;
    await w.first.review.set(false);
    expect(await w.first.review.readRecord()).toEqual({ ok: true, value: { on: false, offAt: 20 } });
  });

  it('turning review on drops the time; turning it off again stores a new one', async () => {
    const w = await storedWorld();
    w.clock.t = 20;
    await w.first.review.set(false);
    w.clock.t = 30;
    await w.first.review.set(true);
    expect(await w.first.review.readRecord()).toEqual({ ok: true, value: { on: true } });
    w.clock.t = 60;
    await w.first.review.set(false);
    expect(await w.start().review.readRecord()).toEqual({ ok: true, value: { on: false, offAt: 60 } });
  });

  it.each<[unknown, boolean]>([
    [{ on: true }, true],
    [{ on: false, offAt: 20 }, true],
    [{ on: false }, false],
    [{ on: true, offAt: 20 }, false],
    [{ on: false, offAt: -1 }, false],
    [{ on: false, offAt: Number.NaN }, false],
    [{ on: false, offAt: '20' }, false],
    [false, false],
    [true, false],
    [null, false],
  ])('a stored review value %p is valid: %p', (v, ok) => {
    expect(isReviewRecord(v)).toBe(ok);
  });
});
