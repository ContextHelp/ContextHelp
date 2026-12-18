import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { test, expect } from '@playwright/test';
import { LaunchError, WARM_UP_ENV, retryLaunch, warmBrowser, type WarmBrowserType, type WarmContext } from './warmup';

// The warm-up's own pieces, no browser: the launch-only retry and one
// warm launch driven through a stand-in browser type.

test('retryLaunch returns the first launch that succeeds, retrying launch errors', async () => {
  const seen: number[] = [];
  const retried: string[] = [];
  const value = await retryLaunch(
    async (attempt) => {
      seen.push(attempt);
      if (attempt < 3) throw new LaunchError('worker', new Error(`stalled ${attempt}`));
      return 'up';
    },
    { attempts: 3, onRetry: (err, attempt) => retried.push(`${attempt}: ${err.message}`) },
  );
  expect(value).toBe('up');
  expect(seen).toEqual([1, 2, 3]);
  expect(retried).toEqual(['1: browser worker: stalled 1', '2: browser worker: stalled 2']);
});

test('retryLaunch gives up after the given attempts and surfaces the last error', async () => {
  let calls = 0;
  const err = await retryLaunch(
    async (attempt) => {
      calls++;
      throw new LaunchError('start', new Error(`no browser ${attempt}`));
    },
    { attempts: 2 },
  ).catch((e: unknown) => e as Error);
  expect(calls).toBe(2);
  expect(err.message).toBe('browser launch failed 2 times; last: browser start: no browser 2');
  expect(err.cause).toBeInstanceOf(LaunchError);
  expect((err.cause as LaunchError).phase).toBe('start');
});

test('retryLaunch does not retry an error that is not a launch error', async () => {
  let calls = 0;
  const broken = new TypeError('not a launch problem');
  await expect(
    retryLaunch(
      async () => {
        calls++;
        throw broken;
      },
      { attempts: 3 },
    ),
  ).rejects.toBe(broken);
  expect(calls).toBe(1);
});

test('retryLaunch refuses fewer than one attempt', async () => {
  await expect(retryLaunch(async () => 1, { attempts: 0 })).rejects.toThrow(RangeError);
});

/** A loadable build: a directory holding a manifest.json. */
async function fakeDist(): Promise<{ dist: string; remove: () => Promise<void> }> {
  const dist = await mkdtemp(path.join(os.tmpdir(), 'warmup-dist-'));
  await writeFile(path.join(dist, 'manifest.json'), '{"manifest_version":3}');
  return { dist, remove: () => rm(dist, { recursive: true, force: true }) };
}

interface Recorded {
  launches: Array<{ dir: string; options: Record<string, unknown> }>;
  waits: Array<{ timeout: number }>;
  closed: number;
  forced: number;
}

/** A browser type whose context behaves as `context` says, recording what it is asked. */
function fakeBrowserType(
  context: { workers?: unknown[]; waitFails?: boolean; closeHangs?: boolean; launchFails?: boolean } = {},
): { type: WarmBrowserType; rec: Recorded } {
  const rec: Recorded = { launches: [], waits: [], closed: 0, forced: 0 };
  const ctx: WarmContext = {
    serviceWorkers: () => context.workers ?? [],
    waitForEvent: async (_event, options) => {
      rec.waits.push(options);
      if (context.waitFails) throw new Error('Timeout 30000ms exceeded while waiting for event "serviceworker"');
      return {};
    },
    close: () => {
      rec.closed++;
      return context.closeHangs ? new Promise<void>(() => {}) : Promise.resolve();
    },
    browser: () => ({
      close: async () => {
        rec.forced++;
      },
    }),
  };
  return {
    rec,
    type: {
      launchPersistentContext: async (dir, options) => {
        rec.launches.push({ dir, options });
        if (context.launchFails) throw new Error('browserType.launchPersistentContext: Timeout 60000ms exceeded.');
        return ctx;
      },
    },
  };
}

test('warmBrowser launches the build headless in a fresh profile, waits for its worker, closes', async () => {
  const { dist, remove } = await fakeDist();
  try {
    const { type, rec } = fakeBrowserType();
    const timings = await warmBrowser({ dist, args: ['--lang=en'], browserType: type, startTimeoutMs: 1_000, workerTimeoutMs: 2_000 });
    expect(rec.launches).toHaveLength(1);
    expect(rec.launches[0].options).toEqual({
      channel: 'chromium',
      headless: true,
      timeout: 1_000,
      args: [`--disable-extensions-except=${dist}`, `--load-extension=${dist}`, '--lang=en'],
    });
    expect(path.basename(rec.launches[0].dir)).toMatch(/^ext-e2e-warm-up-/);
    expect(rec.waits).toEqual([{ timeout: 2_000 }]);
    expect(rec.closed).toBe(1);
    for (const phase of ['start', 'worker', 'close'] as const) expect(timings[phase]).toBeGreaterThanOrEqual(0);
  } finally {
    await remove();
  }
});

test('warmBrowser takes a worker that is already running without waiting', async () => {
  const { dist, remove } = await fakeDist();
  try {
    const { type, rec } = fakeBrowserType({ workers: [{}] });
    await warmBrowser({ dist, browserType: type });
    expect(rec.waits).toEqual([]);
  } finally {
    await remove();
  }
});

test('warmBrowser names the phase that failed and leaves no browser behind', async () => {
  const { dist, remove } = await fakeDist();
  try {
    const start = fakeBrowserType({ launchFails: true });
    const startErr = await warmBrowser({ dist, browserType: start.type }).catch((e: unknown) => e);
    expect(startErr).toBeInstanceOf(LaunchError);
    expect((startErr as LaunchError).phase).toBe('start');

    const worker = fakeBrowserType({ waitFails: true });
    const workerErr = await warmBrowser({ dist, browserType: worker.type }).catch((e: unknown) => e);
    expect(workerErr).toBeInstanceOf(LaunchError);
    expect((workerErr as LaunchError).phase).toBe('worker');
    expect(worker.rec.closed).toBe(1);

    const close = fakeBrowserType({ closeHangs: true });
    const closeErr = await warmBrowser({ dist, browserType: close.type, closeTimeoutMs: 50 }).catch((e: unknown) => e);
    expect(closeErr).toBeInstanceOf(LaunchError);
    expect((closeErr as LaunchError).phase).toBe('close');
    expect(close.rec.forced).toBe(1);
  } finally {
    await remove();
  }
});

test('warmBrowser refuses a directory that is not a build, as no launch error', async () => {
  const empty = await mkdtemp(path.join(os.tmpdir(), 'warmup-empty-'));
  try {
    const { type, rec } = fakeBrowserType();
    const err = await warmBrowser({ dist: empty, browserType: type }).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(Error);
    expect(err).not.toBeInstanceOf(LaunchError);
    expect(rec.launches).toEqual([]);
  } finally {
    await rm(empty, { recursive: true, force: true });
  }
});

// The suite's global setup ran before any worker started: its timings
// reach the workers, so the first test of each worker launches a browser
// that has been started on this machine already.
test('the warm-up ran before the tests and launched the browser', () => {
  const raw = process.env[WARM_UP_ENV];
  expect(raw, `${WARM_UP_ENV} unset: playwright.config.ts has no globalSetup`).toBeTruthy();
  const warm = JSON.parse(raw!) as { attempts: number; browser: Record<string, number> };
  expect(warm.attempts).toBeGreaterThanOrEqual(1);
  for (const phase of ['start', 'worker', 'close']) expect(typeof warm.browser[phase]).toBe('number');
  expect(process.env.DPKMS_BIN, 'the warm-up hands its dpkms to the workers').toBeTruthy();
});
