import { createMemoryStorageAdapter } from '@exo/testing';
import { createDailyLimit, DAILY_CAPTURE_LIMIT, DailyLimitReached, localDay } from './daily-limit';

const A = 'https://a.example';
const B = 'https://b.example';

function limiter(opts: { now?: () => number; limit?: () => number } = {}) {
  const adapter = createMemoryStorageAdapter();
  return { adapter, limit: createDailyLimit({ adapter, now: opts.now ?? (() => noon), limit: opts.limit }) };
}

const noon = new Date(2026, 11, 12, 12, 0).getTime();

async function takeN(l: ReturnType<typeof createDailyLimit>, origin: string, n: number) {
  for (let i = 0; i < n; i++) await l.take(origin);
}

describe('localDay', () => {
  it('is the local calendar date', () => {
    expect(localDay(new Date(2026, 0, 5, 0, 0).getTime())).toBe('2026-01-05');
    expect(localDay(new Date(2026, 0, 5, 23, 59).getTime())).toBe('2026-01-05');
  });
});

describe('daily capture limit', () => {
  it('defaults to 500 items per server per day', async () => {
    const { limit } = limiter();
    expect(DAILY_CAPTURE_LIMIT).toBe(500);
    await takeN(limit, A, 500);
    expect(await limit.used(A)).toBe(500);
    await expect(limit.take(A)).rejects.toBeInstanceOf(DailyLimitReached);
    expect(await limit.used(A)).toBe(500);
  });

  it('refuses with a reason naming the server and the limit', async () => {
    const { limit } = limiter({ limit: () => 1 });
    await limit.take(A);
    const err = await limit.take(A).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(DailyLimitReached);
    expect(err).toMatchObject({ origin: A, limit: 1 });
    expect((err as Error).message).toMatch(/daily limit of 1 captures reached for https:\/\/a\.example/);
  });

  it('counts each server apart', async () => {
    const { limit } = limiter({ limit: () => 2 });
    await takeN(limit, A, 2);
    await expect(limit.take(A)).rejects.toBeInstanceOf(DailyLimitReached);
    await limit.take(B);
    expect(await limit.used(B)).toBe(1);
  });

  it('options can lower the limit', async () => {
    const { limit } = limiter({ limit: () => 3 });
    await takeN(limit, A, 3);
    await expect(limit.take(A)).rejects.toBeInstanceOf(DailyLimitReached);
  });

  it('options cannot raise the limit', async () => {
    const { limit } = limiter({ limit: () => 10_000 });
    await takeN(limit, A, 500);
    await expect(limit.take(A)).rejects.toBeInstanceOf(DailyLimitReached);
  });

  it('a nonsense option falls back to the default, zero refuses everything', async () => {
    await expect(limiter({ limit: () => Number.NaN }).limit.effective()).resolves.toBe(500);
    await expect(limiter({ limit: () => -4 }).limit.effective()).resolves.toBe(0);
    await expect(limiter({ limit: () => 2.7 }).limit.effective()).resolves.toBe(2);
    await expect(limiter({ limit: () => 0 }).limit.take(A)).rejects.toBeInstanceOf(DailyLimitReached);
  });

  it('a new local day starts a fresh count', async () => {
    let t = new Date(2026, 11, 12, 23, 59).getTime();
    const { limit } = limiter({ now: () => t, limit: () => 1 });
    await limit.take(A);
    await expect(limit.take(A)).rejects.toBeInstanceOf(DailyLimitReached);
    t = new Date(2026, 11, 13, 0, 1).getTime();
    expect(await limit.used(A)).toBe(0);
    await limit.take(A);
    expect(await limit.used(A)).toBe(1);
  });

  it('the count survives a new worker over the same storage', async () => {
    const { adapter, limit } = limiter({ limit: () => 2 });
    await takeN(limit, A, 2);
    const again = createDailyLimit({ adapter, now: () => noon, limit: () => 2 });
    expect(await again.used(A)).toBe(2);
    await expect(again.take(A)).rejects.toBeInstanceOf(DailyLimitReached);
  });

  it('concurrent takes never pass the limit', async () => {
    const { limit } = limiter({ limit: () => 3 });
    const results = await Promise.allSettled(Array.from({ length: 6 }, () => limit.take(A)));
    expect(results.filter((r) => r.status === 'fulfilled')).toHaveLength(3);
    expect(await limit.used(A)).toBe(3);
  });
});
