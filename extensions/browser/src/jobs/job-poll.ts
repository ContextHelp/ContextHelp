import {
  Job,
  createScheduler,
  detectAlarms,
  scheduleAlarmName,
  type AlarmsLike,
  type JobConstructor,
  type ScheduleEntry,
  type ScheduleStore,
} from '@exo/jobs';
import type { StorageAdapter } from '@exo/types';
import { persisted } from '@exo/storage';
import type { ApiClient } from '../api/client';
import { originOf, type CaptureStore, type JobOutcome } from '../models/captures';
import type { JobStatus } from '../api/types';

/** Registry key, schedule name and class name of the job poll. */
export const CAPTURE_POLL = 'capture.poll';

/** How often the poll runs while it is on. */
export const POLL_MINUTES = 1;

/** The configured server and a client for it, read per run. */
export interface PollConnection {
  serverUrl: string;
  api: Pick<ApiClient, 'job'>;
}

export interface CapturePollDeps {
  captures: CaptureStore;
  connect: () => PollConnection | Promise<PollConnection>;
  /** Extension pages holding the event-stream port; while any does, the stream reports outcomes instead. */
  pagesConnected: () => number;
}

/** A finished job's outcome; null while it is pending or running. */
export function outcomeOf(job: { status: JobStatus; result_id?: string; error?: string }): JobOutcome | null {
  switch (job.status) {
    case 'completed':
      return { status: 'completed', ...(job.result_id ? { objectId: job.result_id } : {}) };
    case 'failed':
    case 'cancelled':
      return { status: job.status, ...(job.error ? { error: job.error } : {}) };
    default:
      return null;
  }
}

/** Sent captures bound to the configured server: the only ones its token may ask about. */
async function pollable({ captures, connect }: CapturePollDeps): Promise<{ conn: PollConnection; origin: string; count: number }> {
  const conn = await connect();
  const origin = originOf(conn.serverUrl);
  return { conn, origin, count: (await captures.waiting(origin)).length };
}

/**
 * One poll run: GET /api/v1/jobs/{id} for every sent capture bound to the
 * configured server, settling the finished ones. Does nothing while a page
 * is connected. A server that cannot be reached ends the run; the next
 * tick tries again. Never throws. Answers how many captures still wait.
 */
export async function pollSentCaptures(deps: CapturePollDeps): Promise<number> {
  if (deps.pagesConnected() > 0) return 0;
  try {
    const { conn, origin } = await pollable(deps);
    for (const c of await deps.captures.waiting(origin)) {
      if (deps.pagesConnected() > 0) break;
      const outcome = outcomeOf(await conn.api.job(c.jobId!));
      if (outcome) await deps.captures.settleJob(origin, c.jobId!, outcome);
    }
    return (await deps.captures.waiting(origin)).length;
  } catch (err) {
    console.warn('capture poll:', err instanceof Error ? err.message : String(err));
    return -1;
  }
}

/** The poll as a job: one try, the next tick is the retry. */
export abstract class CapturePoll extends Job {
  static readonly tries: number = 1;

  constructor() {
    super();
  }

  protected abstract run(): Promise<void>;

  handle(): Promise<void> {
    return this.run();
  }
}

export type CapturePollClass = JobConstructor<CapturePoll> & (new () => CapturePoll);

/** The schedule entries, persisted on `adapter` so the poll survives eviction. */
export function scheduleStore(adapter: StorageAdapter): ScheduleStore {
  const state = persisted<Record<string, ScheduleEntry>>('captureSchedules', {}, { adapter });
  return {
    save: async (entry) => {
      await state.ready;
      await state.update((all) => ({ ...all, [entry.name]: entry }));
    },
    get: async (name) => {
      await state.ready;
      return state.get()[name] ?? null;
    },
    all: async () => {
      await state.ready;
      return Object.values(state.get());
    },
    remove: async (name) => {
      await state.ready;
      await state.update(({ [name]: _, ...rest }) => rest);
    },
  };
}

export interface CapturePollOptions extends CapturePollDeps {
  store: ScheduleStore;
  /** chrome.alarms; detected when omitted, null disables the poll's alarm. */
  alarms?: AlarmsLike | null;
  /** Put a poll job on the jobs queue and run it. */
  dispatch: (job: Job) => Promise<void>;
  now?: () => number;
}

/**
 * capture.poll: an Exo schedule every minute that is on only while a
 * capture is sent and no extension page is connected. `sync()` turns it on
 * or off; call it after captures change state and when pages come and go.
 */
export function createCapturePoll(opts: CapturePollOptions) {
  const { store, dispatch, now } = opts;
  // Absent: the browser's, as the jobs runtime detects it; null: none.
  const alarms = opts.alarms === undefined ? detectAlarms() : opts.alarms;
  const deps: CapturePollDeps = { captures: opts.captures, connect: opts.connect, pagesConnected: opts.pagesConnected };

  class BoundCapturePoll extends CapturePoll {
    protected async run(): Promise<void> {
      await pollSentCaptures(deps);
      await sync();
    }
  }
  Object.defineProperty(BoundCapturePoll, 'name', { value: CAPTURE_POLL });

  const scheduler = createScheduler({
    dispatch,
    construct: (jobClass) => {
      if (jobClass !== CAPTURE_POLL) throw new Error(`capture poll: unknown job ${jobClass}`);
      return new BoundCapturePoll();
    },
    store,
    alarms,
    now,
  });

  async function wanted(): Promise<boolean> {
    if (deps.pagesConnected() > 0) return false;
    try {
      return (await pollable(deps)).count > 0;
    } catch {
      return false;
    }
  }

  // Whether the schedule is on; read from the store once per worker start.
  let on: boolean | undefined;

  async function apply(): Promise<void> {
    on ??= (await store.get(CAPTURE_POLL)) !== null;
    const want = await wanted();
    if (want && !on) {
      // What scheduler.schedule(poll).everyMinutes(1) writes, awaited: that
      // call saves the entry and creates the alarm without a promise, so an
      // off right after could race it. Exo's listener runs the ticks.
      await store.save({
        name: CAPTURE_POLL,
        jobClass: CAPTURE_POLL,
        args: [],
        kind: { type: 'period', periodInMinutes: POLL_MINUTES },
        options: { catchUp: 'once', allowOverlap: false },
        running: false,
        runningSince: null,
      });
      await alarms?.create(scheduleAlarmName(CAPTURE_POLL), { periodInMinutes: POLL_MINUTES });
      on = true;
    } else if (!want && on) {
      // The schedule handle's cancel(), which an evicted worker no longer holds.
      await alarms?.clear(scheduleAlarmName(CAPTURE_POLL));
      await store.remove(CAPTURE_POLL);
      on = false;
    }
  }

  // One sync at a time: pages, drains and ticks can ask together.
  let chain: Promise<void> = Promise.resolve();
  function sync(): Promise<void> {
    const run = chain.then(apply, apply);
    chain = run.catch((err: unknown) => console.warn('capture poll: sync:', err));
    return chain;
  }

  return {
    Poll: BoundCapturePoll as CapturePollClass,
    sync,
    /** Register the schedule's alarm listener. Call at the worker's top level. */
    listen: (): (() => void) => scheduler.registerScheduleListener(),
  };
}

export type CapturePollRuntime = ReturnType<typeof createCapturePoll>;
