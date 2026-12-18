/**
 * Global setup for the e2e suite: what is cold on a fresh machine is
 * done once here, before any worker starts, outside every test's
 * timeout.
 *
 * - dpkms: DPKMS_BIN, else built from this checkout once (not once per
 *   worker, two go builds at a time) and handed to the workers as
 *   DPKMS_BIN.
 * - Browser: one launch of the built extension in a throwaway profile,
 *   up to the service worker, then closed. The first browser launch on a
 *   fresh CI runner can stall; in a test it took the whole 90 s budget
 *   of the first test of each worker. Here each phase (start, worker,
 *   close) has its own deadline and a failed launch is retried, the
 *   launch only, up to WARM_UP_ATTEMPTS times; the last error is
 *   reported once they are spent.
 *
 * Timings are printed and passed to the workers in WARM_UP_ENV.
 */
import { existsSync } from 'node:fs';
import { mkdtemp, rm } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { chromium, type FullConfig } from '@playwright/test';
import { dpkmsBinary } from './dpkms';

/** Env var holding the warm-up's timings (JSON), for the workers. */
export const WARM_UP_ENV = 'EXT_E2E_WARM_UP';
/** Launches tried before the warm-up fails the run. */
export const WARM_UP_ATTEMPTS = 3;

const START_TIMEOUT_MS = 60_000;
const WORKER_TIMEOUT_MS = 30_000;
const CLOSE_TIMEOUT_MS = 15_000;

/** The phases of one launch: browser up, extension worker up, browser closed. */
export type LaunchPhase = 'start' | 'worker' | 'close';

/** A launch that failed in `phase`; the only error retryLaunch retries. */
export class LaunchError extends Error {
  constructor(
    readonly phase: LaunchPhase,
    cause: unknown,
  ) {
    super(`browser ${phase}: ${cause instanceof Error ? cause.message : String(cause)}`, { cause });
    this.name = 'LaunchError';
  }
}

/**
 * `launch(attempt)` until it resolves, at most `attempts` times. Only a
 * LaunchError is retried (`onRetry` is told of each); any other error
 * is thrown at once. Once the attempts are spent, throws an error naming
 * them, with the last LaunchError as its cause.
 */
export async function retryLaunch<T>(
  launch: (attempt: number) => Promise<T>,
  { attempts, onRetry }: { attempts: number; onRetry?: (err: LaunchError, attempt: number) => void },
): Promise<T> {
  if (!(attempts >= 1)) throw new RangeError(`retryLaunch: attempts must be at least 1, not ${attempts}`);
  let last: LaunchError | undefined;
  for (let attempt = 1; attempt <= attempts; attempt++) {
    try {
      return await launch(attempt);
    } catch (err) {
      if (!(err instanceof LaunchError)) throw err;
      last = err;
      if (attempt < attempts) onRetry?.(err, attempt);
    }
  }
  throw new Error(`browser launch failed ${attempts} times; last: ${last!.message}`, { cause: last });
}

/** The members of a persistent context the warm-up uses; Playwright's is a superset. */
export interface WarmContext {
  serviceWorkers(): unknown[];
  waitForEvent(event: 'serviceworker', options: { timeout: number }): Promise<unknown>;
  close(): Promise<void>;
  browser(): { close(): Promise<void> } | null;
}

/** The member of a browser type the warm-up uses; Playwright's `chromium` is a superset. */
export interface WarmBrowserType {
  launchPersistentContext(userDataDir: string, options: Record<string, unknown>): Promise<WarmContext>;
}

/** Milliseconds each phase of a launch took. */
export type LaunchTimings = Record<LaunchPhase, number>;

export interface WarmBrowserOptions {
  /** The built extension (a directory holding manifest.json). */
  dist: string;
  /** Extra browser args, after the ones that load the extension. */
  args?: string[];
  browserType?: WarmBrowserType;
  startTimeoutMs?: number;
  workerTimeoutMs?: number;
  closeTimeoutMs?: number;
}

/**
 * Close `context` within `timeoutMs`, else close its browser and fail.
 * Either way no browser is left running.
 */
async function closeWithin(context: WarmContext, timeoutMs: number): Promise<void> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const late = new Promise<'late'>((resolve) => (timer = setTimeout(() => resolve('late'), timeoutMs)));
  try {
    const outcome = await Promise.race([context.close().then(() => 'closed' as const), late]);
    if (outcome === 'late') {
      await context.browser()?.close();
      throw new Error(`not closed within ${timeoutMs} ms`);
    }
  } finally {
    clearTimeout(timer);
  }
}

/**
 * One launch of the extension at `dist` in a fresh profile, headless,
 * the way the test fixture launches it: start the browser, wait for the
 * extension's service worker, close. A failed phase throws a LaunchError
 * naming it, after closing whatever was started; a `dist` with no
 * manifest throws a plain error (nothing to retry).
 */
export async function warmBrowser({
  dist,
  args = [],
  browserType = chromium,
  startTimeoutMs = START_TIMEOUT_MS,
  workerTimeoutMs = WORKER_TIMEOUT_MS,
  closeTimeoutMs = CLOSE_TIMEOUT_MS,
}: WarmBrowserOptions): Promise<LaunchTimings> {
  if (!existsSync(path.join(dist, 'manifest.json'))) throw new Error(`browser warm-up: no extension build at ${dist}`);
  const profile = await mkdtemp(path.join(os.tmpdir(), 'ext-e2e-warm-up-'));
  try {
    let t = Date.now();
    let context: WarmContext;
    try {
      context = await browserType.launchPersistentContext(profile, {
        channel: 'chromium',
        headless: true,
        timeout: startTimeoutMs,
        args: [`--disable-extensions-except=${dist}`, `--load-extension=${dist}`, ...args],
      });
    } catch (err) {
      throw new LaunchError('start', err);
    }
    const start = Date.now() - t;

    t = Date.now();
    try {
      if (context.serviceWorkers().length === 0) await context.waitForEvent('serviceworker', { timeout: workerTimeoutMs });
    } catch (err) {
      await closeWithin(context, closeTimeoutMs).catch(() => undefined);
      throw new LaunchError('worker', err);
    }
    const worker = Date.now() - t;

    t = Date.now();
    try {
      await closeWithin(context, closeTimeoutMs);
    } catch (err) {
      throw new LaunchError('close', err);
    }
    return { start, worker, close: Date.now() - t };
  } finally {
    await rm(profile, { recursive: true, force: true, maxRetries: 3 });
  }
}

const seconds = (ms: number) => `${(ms / 1000).toFixed(1)} s`;

/** Playwright global setup: dpkms binary, then one warm browser launch. */
export default async function warmUp(config: FullConfig): Promise<void> {
  const use = config.projects[0]?.use as { exoDist?: string; exoLaunchArgs?: string[] } | undefined;
  const dist = use?.exoDist ?? process.env.EXO_E2E_DIST;
  if (!dist) throw new Error('browser warm-up: no extension build (EXO_E2E_DIST unset; run through exo test:e2e)');

  let t = Date.now();
  process.env.DPKMS_BIN = await dpkmsBinary();
  const dpkmsMs = Date.now() - t;
  console.log(`e2e warm-up: dpkms ${process.env.DPKMS_BIN} ready in ${seconds(dpkmsMs)}`);

  let attempts = 0;
  t = Date.now();
  const browser = await retryLaunch(
    (attempt) => {
      attempts = attempt;
      return warmBrowser({ dist, args: use?.exoLaunchArgs });
    },
    {
      attempts: WARM_UP_ATTEMPTS,
      onRetry: (err, attempt) => console.log(`e2e warm-up: launch ${attempt} failed after ${seconds(Date.now() - t)}, retrying: ${err.message}`),
    },
  );
  console.log(
    `e2e warm-up: browser launched in ${seconds(Date.now() - t)} (attempt ${attempts}; ` +
      `start ${seconds(browser.start)}, worker ${seconds(browser.worker)}, close ${seconds(browser.close)})`,
  );
  process.env[WARM_UP_ENV] = JSON.stringify({ dpkms: dpkmsMs, attempts, browser });
}
