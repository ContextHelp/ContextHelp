import { createContainer } from '@exo/core';
import {
  createAlarmScheduler,
  createJobQueue,
  createJobsRuntime,
  registerJob,
  type AlarmsLike,
  type DrainResult,
  type JobLifecycleListener,
  type QueueRecord,
} from '@exo/jobs';
import type { StorageAdapter } from '@exo/types';
import { InvalidTransition, originOf, type CaptureStore, type ResendStamp } from '../models/captures';
import type { DailyLimitResult } from '../models/daily-limit';
import type { DayCounter } from '../models/day-counter';
import { CAPTURE_SUBMIT, NotSent, captureIdOf, captureSubmitJob, type CaptureSubmitDeps } from './capture-submit';
import { MAX_RETRY_DELAY_MS, RETRY_MIN_DELAY_MS } from './retry-delay';
import { CAPTURE_POLL, createCapturePoll, scheduleStore } from './job-poll';

export interface CaptureJobsOptions extends CaptureSubmitDeps {
  /** Where the job queue persists (IndexedDB in the worker). */
  adapter: StorageAdapter;
  /** Per-server daily count of submitted captures (ADR-092 rule 27). */
  limit: DayCounter;
  /** chrome.alarms; detected when omitted, null disables retry wakes. */
  alarms?: AlarmsLike | null;
  now?: () => number;
  /** Jitter source for retry delays, [0, 1). Default Math.random. */
  random?: () => number;
  onEvent?: JobLifecycleListener;
  /**
   * Extension pages holding the event-stream port. While any does, the
   * stream reports job outcomes; with none, capture.poll asks the server.
   */
  pagesConnected?: () => number;
}

export interface SubmitOptions {
  /** Runs on the counted batch before any capture in it is queued. */
  prepare?: (captureIds: readonly string[]) => Promise<void>;
}

/**
 * The worker's job runtime with capture.submit and capture.poll
 * registered. Jobs are dispatched and drained in the worker itself (pages
 * reach it over RPC), so there is no wake message; alarms wake it for
 * retries and poll ticks.
 */
export function createCaptureJobs({
  adapter,
  captures,
  limit,
  connect,
  alarms,
  now = Date.now,
  random,
  onEvent,
  pagesConnected = () => 0,
}: CaptureJobsOptions) {
  const container = createContainer();
  const Submit = captureSubmitJob({ captures, connect, now });
  registerJob(container, Submit, CAPTURE_SUBMIT);

  const queue = createJobQueue({ adapter, now });
  const scheduler = createAlarmScheduler({ drain: () => drain(), alarms, now });
  const runtime = createJobsRuntime({
    queue,
    container,
    runtime: null,
    now,
    onEvent,
    minDelayMs: RETRY_MIN_DELAY_MS,
    maxDelayMs: MAX_RETRY_DELAY_MS,
    random,
    scheduleRetryWake: scheduler.scheduleRetryWake,
    scheduleContinuation: scheduler.scheduleContinuation,
  });

  // A tick dispatches a poll job through the same queue, then runs it.
  const poll = createCapturePoll({
    captures,
    connect,
    pagesConnected,
    store: scheduleStore(adapter),
    alarms,
    now,
    dispatch: async (job) => {
      await runtime.dispatch(job);
      void drain();
    },
  });
  registerJob(container, poll.Poll, CAPTURE_POLL);

  async function records(captureId: string): Promise<QueueRecord[]> {
    return (await queue.all()).filter((r) => captureIdOf(r) === captureId);
  }

  /**
   * A user's Retry of a queued capture, on the queue turn: its waiting try
   * runs now through a drain, the path every try takes (attempts, backoff,
   * the server's Retry-After), only once it is due. Not due: nothing is
   * sent. Still queued (or out of attempts) after the try: refused.
   */
  async function tryQueued(captureId: string): Promise<DailyLimitResult> {
    const c = await captures.get(captureId);
    if (!c) throw new Error(`capture: ${captureId} not found`);
    // Settled by a drain that ran first (sent, held, refused).
    if (c.state !== 'queued') return { ok: true };
    const mine = await records(captureId);
    const at = now();
    if (mine.some((r) => r.state === 'leased' || (r.state === 'pending' && r.runAfter !== null && r.runAfter > at))) {
      throw new NotSent(false);
    }
    if (!mine.some((r) => r.state === 'pending')) await revive(captureId);
    await drainHere();
    void poll.sync();
    const after = (await captures.get(captureId))?.state;
    if (after === 'queued' || after === 'failed') throw new NotSent(true);
    return { ok: true };
  }

  /** Give a queued capture a job: revive its parked one (a fresh round of tries) or dispatch one. */
  async function revive(captureId: string): Promise<void> {
    const parked = (await records(captureId)).find((r) => r.state === 'failed');
    if (!(parked && (await queue.reviveFailed(parked.jobId)))) {
      await runtime.dispatch(new Submit({ captureId }));
    }
  }

  /** Run a queued capture: give it a job, then drain. */
  async function enqueue(captureId: string): Promise<void> {
    await revive(captureId);
    void drain();
  }

  /**
   * Failed-jobs hook, plus repair after eviction: a queued capture whose
   * job is parked failed ran out of attempts; one with no job at all lost
   * its dispatch to a worker kill.
   */
  async function reconcile(): Promise<void> {
    const all = await queue.all();
    for (const c of await captures.list()) {
      if (c.state !== 'queued') continue;
      const mine = all.filter((r) => captureIdOf(r) === c.id);
      if (mine.some((r) => r.state !== 'failed')) continue;
      if (mine.length) {
        await captures.transition(c.id, 'failed', { error: c.error ?? 'out of attempts' });
      } else {
        await runtime.dispatch(new Submit({ captureId: c.id }));
      }
    }
  }

  // Drains, and the tries and discards a user asks for, run one at a time:
  // an alarm can fire while one is in progress. Lock order: a caller that
  // also holds captures takes them first (captures.exclusive), then its
  // turn here; nothing run here waits for a capture (a drain's tries and
  // reconcile, a user's try and discard never call exclusive), so the two
  // never wait on each other.
  let chain: Promise<unknown> = Promise.resolve();
  function serial<T>(fn: () => Promise<T>): Promise<T> {
    const run = chain.then(fn);
    chain = run.catch(() => undefined);
    return run;
  }
  /** One drain. Only on the queue turn (`serial`). */
  async function drainHere(): Promise<DrainResult> {
    await reconcile();
    const result = await runtime.drain();
    await reconcile();
    return result;
  }
  function drain(): Promise<DrainResult> {
    const run = serial(drainHere);
    // A capture sent (or settled) by this drain turns the poll on (or off).
    void run.then(
      () => poll.sync(),
      () => undefined,
    );
    return run;
  }

  return {
    Submit,
    queue,
    runtime,

    /**
     * "Capture N": every pending capture in the batch is counted against
     * its server's daily limit, then queued and sent. A batch that would
     * pass a limit is refused whole: nothing counted, nothing queued, the
     * captures stay pending and the refusal says what is left today. A
     * capture that is not pending throws before anything is counted.
     * `prepare` runs on the batch once it is counted, before any capture
     * is queued (a sitting's carry is applied there).
     */
    async submit(captureIds: readonly string[], { prepare }: SubmitOptions = {}): Promise<DailyLimitResult> {
      const ids = [...new Set(captureIds)];
      return captures.exclusive(ids, async () => {
        const want: Record<string, number> = {};
        for (const id of ids) {
          const c = await captures.get(id);
          if (!c) throw new Error(`capture: ${id} not found`);
          if (c.state !== 'pending') throw new InvalidTransition(c.state, 'queued');
          want[c.serverOrigin] = (want[c.serverOrigin] ?? 0) + 1;
        }
        const taken = await limit.take(want);
        if (!taken.ok) return taken;
        await prepare?.(ids);
        for (const id of ids) {
          await captures.transition(id, 'queued');
          await enqueue(id);
        }
        return taken;
      });
    },

    /**
     * User retry. A failed or rejected capture: same key, new round of
     * tries. A capture the server failed (it has a job id: only a 202 sets
     * one) is re-run by the server on replay, so it takes one from its
     * server's daily limit; refused -> still failed, nothing sent. One that
     * never reached the server is not counted again. A queued capture
     * (counted at submit already) has its waiting try run now, never
     * alongside a drain, once that try is due: before the backoff or the
     * server's Retry-After has passed, nothing is sent and `NotSent` says
     * so. The try is any try (one staged for another server is held, not
     * sent); still queued after it, `NotSent` again. Held and every other
     * state are refused: a held capture is sent by resend only.
     */
    retry(captureId: string): Promise<DailyLimitResult> {
      return captures.exclusive(captureId, async () => {
        const c = await captures.get(captureId);
        if (!c) throw new Error(`capture: ${captureId} not found`);
        if (c.state === 'queued') return serial(() => tryQueued(captureId));
        if (c.state !== 'failed' && c.state !== 'rejected') throw new InvalidTransition(c.state, 'queued');
        let taken: DailyLimitResult = { ok: true };
        if (c.state === 'failed' && c.jobId) {
          taken = await limit.take({ [c.serverOrigin]: 1 });
          if (!taken.ok) return taken;
        }
        await captures.retry(captureId);
        await enqueue(captureId);
        return taken;
      });
    },

    /**
     * Drop a capture and its body, never alongside a drain: a queued
     * capture is not removed while a try is sending it, and its waiting try
     * finds nothing to send. A sent capture is refused (the store's rule).
     */
    discard(captureId: string): Promise<void> {
      return captures.exclusive(captureId, () => serial(() => captures.drop(captureId, { queued: true })));
    },

    /**
     * A held capture, to the server the caller stamped it for (the capture
     * worker reads the settings and stamps profile, pipeline and
     * fingerprint): counted against that server's daily limit. Refused ->
     * still held, nothing sent.
     */
    resend(captureId: string, stamp: ResendStamp): Promise<DailyLimitResult> {
      return captures.exclusive(captureId, async () => {
        const c = await captures.get(captureId);
        if (!c) throw new Error(`capture: ${captureId} not found`);
        if (c.state !== 'held') throw new InvalidTransition(c.state, 'queued');
        const taken = await limit.take({ [originOf(stamp.serverUrl)]: 1 });
        if (!taken.ok) return taken;
        await captures.resend(captureId, stamp);
        await enqueue(captureId);
        return taken;
      });
    },

    /** After the token changed: resend every unauthorized capture with its key. */
    async requeueUnauthorized(): Promise<void> {
      for (const c of await captures.list()) {
        if (c.state !== 'unauthorized') continue;
        await captures.exclusive(c.id, async () => {
          if ((await captures.get(c.id))?.state !== 'unauthorized') return;
          await captures.requeueUnauthorized(c.id);
          await enqueue(c.id);
        });
      }
    },

    drain,

    /** Turn capture.poll on or off for the captures and pages now; call when pages come and go. */
    syncPoll: (): Promise<void> => poll.sync(),

    /** Resolves when no drain is running or scheduled behind one. */
    async settled(): Promise<void> {
      let seen: Promise<unknown>;
      do {
        seen = chain;
        await seen;
      } while (seen !== chain);
    },

    /** Register the retry and poll alarm listeners. Call at the worker's top level. */
    listen: (): (() => void) => {
      const offs = [scheduler.registerAlarmListener(), poll.listen()];
      return () => offs.forEach((off) => off());
    },
  };
}

export type CaptureJobs = ReturnType<typeof createCaptureJobs>;
