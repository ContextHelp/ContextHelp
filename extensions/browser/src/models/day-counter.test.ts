/** @jest-environment node */
/**
 * Per-day spend counters in the worker's own database (ADR-092 rule 27):
 * per server, per local calendar day, lowerable never raisable, and at the
 * limit whenever the stored count cannot be trusted. Every row of
 * DAY_COUNTERS runs the contract suite.
 */
import { createMemoryStorageAdapter } from '@exo/testing';
import type { StorageAdapter } from '@exo/types';
import { controllableAdapter } from '../worker/testing/storage';
import { DAILY_CAPTURE_LIMIT, localDay } from './daily-limit';
import {
  DAY_COUNTERS,
  DAY_LIMITS_DATABASE,
  MAX_COUNTED_ORIGINS,
  MAX_ORIGIN_LENGTH,
  createDayCounter,
  createDayLimits,
  type DayCounterKey,
} from './day-counter';

const A = 'https://a.example';
const B = 'https://b.example';

const noon = new Date(2026, 11, 12, 12, 0).getTime();
const nextNoon = new Date(2026, 11, 13, 12, 0).getTime();
const TODAY = localDay(noon);

beforeEach(() => jest.spyOn(console, 'warn').mockImplementation(() => undefined));
afterEach(() => jest.restoreAllMocks());

/** A counter as after install seeding (`seed: false`: the store as found). */
function counter(opts: { key?: DayCounterKey; adapter?: StorageAdapter; now?: () => number; limit?: () => number; seed?: boolean } = {}) {
  const adapter = opts.adapter ?? createMemoryStorageAdapter();
  const c = createDayCounter({ key: opts.key ?? 'captures', adapter, now: opts.now ?? (() => noon), limit: opts.limit });
  // Calls queue behind the seeding on the counter's chain.
  if (opts.seed !== false) void c.seed();
  return { adapter, c };
}

describe('DAY_COUNTERS', () => {
  it('lives in the ctxt-day-limits database', () => {
    expect(DAY_LIMITS_DATABASE).toBe('ctxt-day-limits');
  });

  it('captures: 500 per server per day, a refused batch at the limit', () => {
    expect(DAY_COUNTERS).toContainEqual({ key: 'captures', limit: DAILY_CAPTURE_LIMIT, atLimit: 'refuse-batch' });
    expect(DAILY_CAPTURE_LIMIT).toBe(500);
  });

  it('keys are unique', () => {
    const keys = DAY_COUNTERS.map((r) => r.key);
    expect(new Set(keys).size).toBe(keys.length);
  });
});

describe.each(DAY_COUNTERS.map((r) => [r.key, r] as const))('day counter contract: %s', (key, row) => {
  const at = `state:${key}`;
  const make = (adapter: StorageAdapter, now: () => number = () => noon) => createDayCounter({ key, adapter, now });

  it('fresh install: seeded, not at the limit', async () => {
    const adapter = createMemoryStorageAdapter();
    const limits = createDayLimits({ adapter, now: () => noon });
    expect(await limits.seed()).toBe(true);
    expect(await limits.counters[key].left(A)).toBe(row.limit);
    await expect(limits.counters[key].take({ [A]: 1 })).resolves.toEqual({ ok: true });
    expect(await limits.meta.read()).toMatchObject({ ok: true });
  });

  it('corrupt: at the limit, and the day is saturated in the store', async () => {
    const adapter = createMemoryStorageAdapter();
    await adapter.set(at, { day: TODAY, counts: { [A]: 'many' } });
    const c = make(adapter);
    await expect(c.take({ [A]: 1 })).resolves.toEqual({ ok: false, reason: 'daily-limit', origin: A, limit: row.limit, left: 0 });
    expect(await c.left(B)).toBe(0);
    expect(await adapter.get(at)).toEqual({ day: TODAY, counts: {}, saturated: true });
    // A fresh worker reads the saturation record: still at the limit today.
    await expect(make(adapter).take({ [B]: 1 })).resolves.toMatchObject({ ok: false, left: 0 });
  });

  it('lost (key absent after seeding): at the limit, saturated in the store', async () => {
    const adapter = createMemoryStorageAdapter();
    await createDayLimits({ adapter, now: () => noon }).seed();
    await adapter.remove(at);
    const c = make(adapter);
    await expect(c.take({ [A]: 1 })).resolves.toMatchObject({ ok: false, left: 0 });
    expect(await adapter.get(at)).toEqual({ day: TODAY, counts: {}, saturated: true });
  });

  it('unreadable: at the limit, nothing written; a recovered read shows the real count', async () => {
    const inner = createMemoryStorageAdapter();
    await inner.set(at, { day: TODAY, counts: { [A]: 3 } });
    const { adapter, ctl } = controllableAdapter(inner);
    ctl.failGet = true;
    let t = noon;
    const c = createDayCounter({ key, adapter, now: () => t, retryMs: 1_000 });
    await expect(c.take({ [A]: 1 })).resolves.toMatchObject({ ok: false, left: 0 });
    expect(await c.left(A)).toBe(0);
    expect(ctl.sets).toEqual([]);
    ctl.failGet = false;
    t += 2_000;
    expect(await c.used(A)).toBe(3);
    await expect(c.take({ [A]: 1 })).resolves.toEqual({ ok: true });
    expect(await inner.get(at)).toEqual({ day: TODAY, counts: { [A]: 4 } });
  });

  it('next day: a saturated or full day starts again at zero', async () => {
    const adapter = createMemoryStorageAdapter();
    await adapter.set(at, { day: TODAY, counts: {}, saturated: true });
    let t = noon;
    const c = make(adapter, () => t);
    await expect(c.take({ [A]: 1 })).resolves.toMatchObject({ ok: false, left: 0 });
    t = nextNoon;
    expect(await c.left(A)).toBe(row.limit);
    await expect(c.take({ [A]: 1 })).resolves.toEqual({ ok: true });
    expect(await adapter.get(at)).toEqual({ day: localDay(nextNoon), counts: { [A]: 1 } });
  });

  it('never lower: a refusal, a restart or a reseed with meta present keeps the stored count', async () => {
    const adapter = createMemoryStorageAdapter();
    const limits = createDayLimits({ adapter, now: () => noon });
    await limits.seed();
    await limits.counters[key].take({ [A]: row.limit });
    await expect(limits.counters[key].take({ [A]: 1 })).resolves.toMatchObject({ ok: false, left: 0 });
    const again = createDayLimits({ adapter, now: () => noon });
    expect(await again.seed()).toBe(false);
    expect(await again.counters[key].used(A)).toBe(row.limit);
    expect(await again.counters[key].left(A)).toBe(0);
  });

  it('never lower: a saturated day survives a reseed with meta present', async () => {
    const adapter = createMemoryStorageAdapter();
    const limits = createDayLimits({ adapter, now: () => noon });
    await limits.seed();
    await adapter.set(at, { day: TODAY, counts: {}, saturated: true });
    const again = createDayLimits({ adapter, now: () => noon });
    await again.seed();
    expect(await again.counters[key].left(A)).toBe(0);
  });
});

describe('capture counter', () => {
  it('500 captures per server per day', async () => {
    const { c } = counter();
    await expect(c.take({ [A]: 500 })).resolves.toEqual({ ok: true });
    expect(await c.used(A)).toBe(500);
    await expect(c.take({ [A]: 1 })).resolves.toMatchObject({ ok: false, left: 0 });
    expect(await c.used(A)).toBe(500);
  });

  it('a batch that would pass the limit is refused whole, with what is left today', async () => {
    const { c } = counter({ limit: () => 5 });
    await c.take({ [A]: 3 });
    await expect(c.take({ [A]: 3 })).resolves.toEqual({ ok: false, reason: 'daily-limit', origin: A, limit: 5, left: 2 });
    expect(await c.used(A)).toBe(3);
    await expect(c.take({ [A]: 2 })).resolves.toEqual({ ok: true });
    expect(await c.used(A)).toBe(5);
  });

  it('a batch over two servers is refused whole when either would pass', async () => {
    const { c } = counter({ limit: () => 2 });
    await c.take({ [B]: 2 });
    await expect(c.take({ [A]: 1, [B]: 1 })).resolves.toMatchObject({ ok: false, origin: B, left: 0 });
    expect(await c.used(A)).toBe(0);
  });

  it('counts each server apart', async () => {
    const { c } = counter({ limit: () => 2 });
    await c.take({ [A]: 2 });
    await expect(c.take({ [A]: 1 })).resolves.toMatchObject({ ok: false });
    await expect(c.take({ [B]: 1 })).resolves.toEqual({ ok: true });
    expect(await c.left(A)).toBe(0);
    expect(await c.left(B)).toBe(1);
  });

  it('options can lower the limit, not raise it', async () => {
    await expect(counter({ limit: () => 3 }).c.take({ [A]: 4 })).resolves.toMatchObject({ ok: false, left: 3 });
    await expect(counter({ limit: () => 10_000 }).c.take({ [A]: 501 })).resolves.toMatchObject({
      ok: false,
      limit: 500,
      left: 500,
    });
  });

  it('a nonsense option falls back to the default, zero refuses everything', async () => {
    await expect(counter({ limit: () => Number.NaN }).c.effective()).resolves.toBe(500);
    await expect(counter({ limit: () => -4 }).c.effective()).resolves.toBe(0);
    await expect(counter({ limit: () => 2.7 }).c.effective()).resolves.toBe(2);
    await expect(counter({ limit: () => 0 }).c.take({ [A]: 1 })).resolves.toMatchObject({ ok: false });
  });

  it('an empty batch takes nothing and writes nothing', async () => {
    const { adapter, ctl } = controllableAdapter();
    const c = createDayCounter({ key: 'captures', adapter, now: () => noon, limit: () => 0 });
    await expect(c.take({})).resolves.toEqual({ ok: true });
    expect(ctl.sets).toEqual([]);
  });

  it('a new local day starts a fresh count', async () => {
    let t = new Date(2026, 11, 12, 23, 59).getTime();
    const { c } = counter({ now: () => t, limit: () => 1 });
    await c.take({ [A]: 1 });
    await expect(c.take({ [A]: 1 })).resolves.toMatchObject({ ok: false });
    t = new Date(2026, 11, 13, 0, 1).getTime();
    expect(await c.used(A)).toBe(0);
    await expect(c.take({ [A]: 1 })).resolves.toEqual({ ok: true });
  });

  it('the count survives a new worker over the same database', async () => {
    const { adapter, c } = counter({ limit: () => 2 });
    await c.take({ [A]: 2 });
    const again = counter({ adapter, limit: () => 2 }).c;
    expect(await again.used(A)).toBe(2);
    await expect(again.take({ [A]: 1 })).resolves.toMatchObject({ ok: false });
  });

  it('concurrent takes never pass the limit', async () => {
    const { c } = counter({ limit: () => 3 });
    const results = await Promise.all(Array.from({ length: 6 }, () => c.take({ [A]: 1 })));
    expect(results.filter((r) => r.ok)).toHaveLength(3);
    expect(await c.used(A)).toBe(3);
  });

  it('a failed write rejects and counts nothing', async () => {
    const { adapter, ctl } = controllableAdapter();
    const { c } = counter({ adapter });
    await c.take({ [A]: 1 });
    ctl.failSet = true;
    await expect(c.take({ [A]: 1 })).rejects.toThrow();
    ctl.failSet = false;
    expect(await c.used(A)).toBe(1);
  });
});

describe('stored record caps', () => {
  const at = 'state:captures';
  const corrupt = async (value: unknown) => {
    const adapter = createMemoryStorageAdapter();
    await adapter.set(at, value);
    return (await counter({ adapter, seed: false }).c.take({ [A]: 1 })).ok;
  };

  it.each<[string, unknown]>([
    ['not an object', 'x'],
    ['a bad day', { day: '12/12/2026', counts: {} }],
    ['a negative count', { day: TODAY, counts: { [A]: -1 } }],
    ['a fractional count', { day: TODAY, counts: { [A]: 1.5 } }],
    ['a count over the ceiling', { day: TODAY, counts: { [A]: DAILY_CAPTURE_LIMIT + 1 } }],
    ['saturated not true', { day: TODAY, counts: {}, saturated: false }],
    ['an unknown field', { day: TODAY, counts: {}, extra: 1 }],
    ['counts not a record', { day: TODAY, counts: [1] }],
    ['an origin too long', { day: TODAY, counts: { ['h'.repeat(MAX_ORIGIN_LENGTH + 1)]: 1 } }],
    ['too many origins', { day: TODAY, counts: Object.fromEntries(Array.from({ length: MAX_COUNTED_ORIGINS + 1 }, (_, i) => [`https://h${i}.example`, 1])) }],
  ])('invalid (%s): at the limit', async (_, value) => {
    expect(await corrupt(value)).toBe(false);
  });

  it.each<[string, unknown]>([
    ['empty, never counted', { day: '', counts: {} }],
    ['the ceiling', { day: TODAY, counts: { [A]: DAILY_CAPTURE_LIMIT - 1 } }],
    ['another day', { day: '2020-01-01', counts: { [A]: DAILY_CAPTURE_LIMIT }, saturated: true }],
  ])('valid (%s)', async (_, value) => {
    expect(await corrupt(value)).toBe(true);
  });

  it('a 65th server is refused like a limit', async () => {
    const { c } = counter();
    const many = Object.fromEntries(Array.from({ length: MAX_COUNTED_ORIGINS }, (_, i) => [`https://h${i}.example`, 1]));
    await expect(c.take(many)).resolves.toEqual({ ok: true });
    await expect(c.take({ 'https://h0.example': 1 })).resolves.toEqual({ ok: true });
    await expect(c.take({ [A]: 1 })).resolves.toEqual({ ok: false, reason: 'daily-limit', origin: A, limit: 500, left: 0 });
  });

  it('an origin over the length cap is refused like a limit', async () => {
    const long = `https://${'h'.repeat(MAX_ORIGIN_LENGTH)}.example`;
    await expect(counter().c.take({ [long]: 1 })).resolves.toMatchObject({ ok: false, origin: long, left: 0 });
  });
});

describe('seeding (install or first start of this build)', () => {
  it('writes an empty record for every counter, then meta', async () => {
    const adapter = createMemoryStorageAdapter();
    expect(await createDayLimits({ adapter, now: () => noon }).seed()).toBe(true);
    for (const r of DAY_COUNTERS) expect(await adapter.get(`state:${r.key}`)).toEqual({ day: '', counts: {} });
    expect(await adapter.get('state:meta')).toEqual({ seeded: true });
  });

  it('keeps a real count already present (a take before seeding ran)', async () => {
    const adapter = createMemoryStorageAdapter();
    await adapter.set('state:captures', { day: TODAY, counts: { [A]: 7 } });
    const limits = createDayLimits({ adapter, now: () => noon });
    await limits.seed();
    expect(await limits.counters.captures.used(A)).toBe(7);
  });

  it('replaces a saturation written in the race before the first seeding', async () => {
    const adapter = createMemoryStorageAdapter();
    const limits = createDayLimits({ adapter, now: () => noon });
    await expect(limits.counters.captures.take({ [A]: 1 })).resolves.toMatchObject({ ok: false, left: 0 });
    expect(await limits.seed()).toBe(true);
    await expect(limits.counters.captures.take({ [A]: 1 })).resolves.toEqual({ ok: true });
  });

  it('with meta present writes nothing', async () => {
    const { adapter, ctl } = controllableAdapter();
    await createDayLimits({ adapter, now: () => noon }).seed();
    ctl.sets.length = 0;
    expect(await createDayLimits({ adapter, now: () => noon }).seed()).toBe(false);
    expect(ctl.sets).toEqual([]);
  });

  it('a store it cannot read is left alone and meta is not written', async () => {
    const { adapter, ctl } = controllableAdapter();
    ctl.failGetKeys.add('state:captures');
    expect(await createDayLimits({ adapter, now: () => noon }).seed()).toBe(false);
    expect(ctl.sets).toEqual([]);
  });

  it('applies the lowered limit per counter', async () => {
    const limits = createDayLimits({ adapter: createMemoryStorageAdapter(), now: () => noon, limits: { captures: () => 1 } });
    await limits.seed();
    await limits.counters.captures.take({ [A]: 1 });
    await expect(limits.counters.captures.take({ [A]: 1 })).resolves.toMatchObject({ ok: false, limit: 1, left: 0 });
  });
});

// jest.config.cjs pins TZ to America/Los_Angeles.
describe('day key in a non-UTC zone', () => {
  it('local midnight starts a new day though the UTC day does not change', async () => {
    let t = Date.UTC(2026, 11, 13, 7, 59); // 23:59 local, Dec 12
    const { c } = counter({ now: () => t, limit: () => 1 });
    await c.take({ [A]: 1 });
    await expect(c.take({ [A]: 1 })).resolves.toMatchObject({ ok: false, left: 0 });
    t = Date.UTC(2026, 11, 13, 8, 1); // 00:01 local, Dec 13
    expect(localDay(t)).toBe('2026-12-13');
    await expect(c.take({ [A]: 1 })).resolves.toEqual({ ok: true });
  });
});
