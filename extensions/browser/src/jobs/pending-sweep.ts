import { detectAlarms, type AlarmsLike } from '@exo/jobs';

/** Alarm name of the pending sweep. */
export const PENDING_SWEEP = 'capture.purge';

/** How often the pending sweep runs while the browser is open, in minutes. */
export const SWEEP_MINUTES = 15;

export interface PendingSweepOptions {
  /** The sweep: `PendingWorker.purge`. */
  purge: () => Promise<void>;
  /** chrome.alarms; detected when omitted, null: the sweep runs on start only. */
  alarms?: AlarmsLike | null;
}

/**
 * capture.purge: the 24 h deletion of pending captures (FR-20) needs no
 * user activity. One sweep when the worker starts, then one on an alarm
 * every SWEEP_MINUTES; the alarm wakes an evicted worker. Each start
 * creates the alarm again, which restarts its period: the start's own sweep
 * covers that, so no gap between sweeps exceeds SWEEP_MINUTES.
 */
export function createPendingSweep(opts: PendingSweepOptions) {
  const alarms = opts.alarms === undefined ? detectAlarms() : opts.alarms;
  const run = (): Promise<void> =>
    opts.purge().catch((err: unknown) => console.warn('pending sweep:', err instanceof Error ? err.message : String(err)));

  return {
    /** Register the alarm listener. Call at the worker's top level. */
    listen(): () => void {
      const onAlarm = (alarm: { name: string }) => {
        if (alarm.name === PENDING_SWEEP) void run();
      };
      alarms?.onAlarm?.addListener(onAlarm);
      return () => alarms?.onAlarm?.removeListener(onAlarm);
    },
    /** Create the periodic alarm and sweep once now. Never throws. */
    async start(): Promise<void> {
      try {
        await alarms?.create(PENDING_SWEEP, { periodInMinutes: SWEEP_MINUTES });
      } catch (err) {
        console.warn('pending sweep: alarm:', err instanceof Error ? err.message : String(err));
      }
      await run();
    },
  };
}
