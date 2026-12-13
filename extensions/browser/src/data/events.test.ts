import { EVENT_STREAM_PORT, type RelayedEvent } from '../services/events';
import { portPair, type FakePortEnd } from '../worker/testing/port-pair';
import { createPortFeed } from './events';

function setup() {
  const pairs: Array<{ page: FakePortEnd; worker: FakePortEnd }> = [];
  const timers: Array<() => void> = [];
  const feed = createPortFeed({
    connect: () => {
      const p = portPair(EVENT_STREAM_PORT);
      pairs.push(p);
      return p.page;
    },
    setTimer: (fn) => timers.push(fn),
    clearTimer: () => undefined,
  });
  return { feed, pairs, timers };
}

describe('createPortFeed', () => {
  it('connects no port until the first subscriber', () => {
    const { pairs } = setup();
    expect(pairs).toHaveLength(0);
  });

  it('one port for many subscribers; each gets the relayed events', () => {
    const { feed, pairs } = setup();
    const a: RelayedEvent[] = [];
    const b: RelayedEvent[] = [];
    feed.subscribe((e) => a.push(e));
    feed.subscribe((e) => b.push(e));
    expect(pairs).toHaveLength(1);
    expect(pairs[0].page.name).toBe(EVENT_STREAM_PORT);
    pairs[0].worker.postMessage({ kind: 'job.completed' });
    expect(a).toEqual([{ kind: 'job.completed' }]);
    expect(b).toEqual(a);
  });

  it('passes a resync on to subscribers', () => {
    const { feed, pairs } = setup();
    const got: RelayedEvent[] = [];
    feed.subscribe((e) => got.push(e));
    pairs[0].worker.postMessage({ kind: 'resync' });
    expect(got).toEqual([{ kind: 'resync' }]);
  });

  it('drops anything that is not a relayed event', () => {
    const { feed, pairs } = setup();
    const got: RelayedEvent[] = [];
    feed.subscribe((e) => got.push(e));
    for (const m of [{ kind: 'job.started' }, { kind: 'job.failed', token: 't' }, 'job.failed', null]) {
      pairs[0].worker.postMessage(m);
    }
    expect(got).toEqual([]);
  });

  it('disconnects after the last subscriber leaves', () => {
    const { feed, pairs } = setup();
    const offA = feed.subscribe(() => {});
    const offB = feed.subscribe(() => {});
    offA();
    expect(pairs[0].page.closed).toBe(false);
    offB();
    expect(pairs[0].page.closed).toBe(true);
  });

  it('reconnects when the worker goes away (eviction) while subscribed', () => {
    const { feed, pairs, timers } = setup();
    const got: RelayedEvent[] = [];
    feed.subscribe((e) => got.push(e));
    pairs[0].worker.disconnect();
    expect(timers).toHaveLength(1);
    timers.shift()!();
    expect(pairs).toHaveLength(2);
    pairs[1].worker.postMessage({ kind: 'object.updated' });
    expect(got).toEqual([{ kind: 'object.updated' }]);
  });

  it('a subscriber that throws does not starve the others', () => {
    const { feed, pairs } = setup();
    const got: RelayedEvent[] = [];
    feed.subscribe(() => {
      throw new Error('boom');
    });
    feed.subscribe((e) => got.push(e));
    pairs[0].worker.postMessage({ kind: 'job.failed' });
    expect(got).toEqual([{ kind: 'job.failed' }]);
  });
});
