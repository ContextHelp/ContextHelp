import { createMemoryStorageAdapter } from '@exo/testing';
import { createDailyLimit, DAILY_CAPTURE_LIMIT, localDay } from './daily-limit';

const A = 'https://a.example';
const B = 'https://b.example';

const noon = new Date(2026, 11, 12, 12, 0).getTime();

function limiter(opts: { now?: () => number; limit?: () => number } = {}) {
  const adapter = createMemoryStorageAdapter();
  return { adapter, limit: createDailyLimit({ adapter, now: opts.now ?? (() => noon), limit: opts.limit }) };
}

describe('localDay', () => {
  it('is the local calendar date', () => {
    expect(localDay(new Date(2026, 0, 5, 0, 0).getTime())).toBe('2026-01-05');
    expect(localDay(new Date(2026, 0, 5, 23, 59).getTime())).toBe('2026-01-05');
  });
});

describe('daily capture limit', () => {
  it('defaults to 500 captures per server per day', async () => {
    const { limit } = limiter();
    expect(DAILY_CAPTURE_LIMIT).toBe(500);
    await expect(limit.take({ [A]: 500 })).resolves.toEqual({ ok: true });
    expect(await limit.used(A)).toBe(500);
    await expect(limit.take({ [A]: 1 })).resolves.toMatchObject({ ok: false, left: 0 });
    expect(await limit.used(A)).toBe(500);
  });

  it('a batch that would pass the limit is refused whole, with what is left today', async () => {
    const { limit } = limiter({ limit: () => 5 });
    await limit.take({ [A]: 3 });
    const r = await limit.take({ [A]: 3 });
    expect(r).toEqual({ ok: false, reason: 'daily-limit', origin: A, limit: 5, left: 2 });
    expect(await limit.used(A)).toBe(3);
    await expect(limit.take({ [A]: 2 })).resolves.toEqual({ ok: true });
    expect(await limit.used(A)).toBe(5);
  });

  it('a batch over two servers is refused whole when either would pass', async () => {
    const { limit } = limiter({ limit: () => 2 });
    await limit.take({ [B]: 2 });
    await expect(limit.take({ [A]: 1, [B]: 1 })).resolves.toMatchObject({ ok: false, origin: B, left: 0 });
    expect(await limit.used(A)).toBe(0);
  });

  it('counts each server apart', async () => {
    const { limit } = limiter({ limit: () => 2 });
    await limit.take({ [A]: 2 });
    await expect(limit.take({ [A]: 1 })).resolves.toMatchObject({ ok: false });
    await expect(limit.take({ [B]: 1 })).resolves.toEqual({ ok: true });
    expect(await limit.used(B)).toBe(1);
    expect(await limit.left(A)).toBe(0);
    expect(await limit.left(B)).toBe(1);
  });

  it('options can lower the limit, not raise it', async () => {
    await expect(limiter({ limit: () => 3 }).limit.take({ [A]: 4 })).resolves.toMatchObject({ ok: false, left: 3 });
    await expect(limiter({ limit: () => 10_000 }).limit.take({ [A]: 501 })).resolves.toMatchObject({
      ok: false,
      limit: 500,
      left: 500,
    });
  });

  it('a nonsense option falls back to the default, zero refuses everything', async () => {
    await expect(limiter({ limit: () => Number.NaN }).limit.effective()).resolves.toBe(500);
    await expect(limiter({ limit: () => -4 }).limit.effective()).resolves.toBe(0);
    await expect(limiter({ limit: () => 2.7 }).limit.effective()).resolves.toBe(2);
    await expect(limiter({ limit: () => 0 }).limit.take({ [A]: 1 })).resolves.toMatchObject({ ok: false });
  });

  it('an empty batch takes nothing', async () => {
    const { limit } = limiter({ limit: () => 0 });
    await expect(limit.take({})).resolves.toEqual({ ok: true });
  });

  it('a new local day starts a fresh count', async () => {
    let t = new Date(2026, 11, 12, 23, 59).getTime();
    const { limit } = limiter({ now: () => t, limit: () => 1 });
    await limit.take({ [A]: 1 });
    await expect(limit.take({ [A]: 1 })).resolves.toMatchObject({ ok: false });
    t = new Date(2026, 11, 13, 0, 1).getTime();
    expect(await limit.used(A)).toBe(0);
    await expect(limit.take({ [A]: 1 })).resolves.toEqual({ ok: true });
  });

  it('the count survives a new worker over the same storage', async () => {
    const { adapter, limit } = limiter({ limit: () => 2 });
    await limit.take({ [A]: 2 });
    const again = createDailyLimit({ adapter, now: () => noon, limit: () => 2 });
    expect(await again.used(A)).toBe(2);
    await expect(again.take({ [A]: 1 })).resolves.toMatchObject({ ok: false });
  });

  it('concurrent takes never pass the limit', async () => {
    const { limit } = limiter({ limit: () => 3 });
    const results = await Promise.all(Array.from({ length: 6 }, () => limit.take({ [A]: 1 })));
    expect(results.filter((r) => r.ok)).toHaveLength(3);
    expect(await limit.used(A)).toBe(3);
  });
});

// jest.config.cjs pins TZ to America/Los_Angeles.
describe('daily capture limit, day key in a non-UTC zone', () => {
  it('the zone is in effect', () => {
    // 07:59 UTC on the 13th is 23:59 on the 12th in Los Angeles.
    expect(new Date(Date.UTC(2026, 11, 13, 7, 59)).getDate()).toBe(12);
  });

  it('local midnight starts a new day though the UTC day does not change', async () => {
    let t = Date.UTC(2026, 11, 13, 7, 59); // 23:59 local, Dec 12
    const { limit } = limiter({ now: () => t, limit: () => 1 });
    await limit.take({ [A]: 1 });
    await expect(limit.take({ [A]: 1 })).resolves.toMatchObject({ ok: false, left: 0 });
    t = Date.UTC(2026, 11, 13, 8, 1); // 00:01 local, Dec 13; UTC still Dec 13
    expect(localDay(t)).toBe('2026-12-13');
    await expect(limit.take({ [A]: 1 })).resolves.toEqual({ ok: true });
  });

  it('UTC midnight is not a new day', async () => {
    let t = Date.UTC(2026, 11, 12, 23, 59); // 15:59 local, Dec 12
    const { limit } = limiter({ now: () => t, limit: () => 1 });
    await limit.take({ [A]: 1 });
    t = Date.UTC(2026, 11, 13, 0, 1); // 16:01 local, still Dec 12
    expect(localDay(t)).toBe('2026-12-12');
    await expect(limit.take({ [A]: 1 })).resolves.toMatchObject({ ok: false, left: 0 });
  });
});
