import { SERVER_CHANGED, type Capture } from '../models/captures';
import type { StorageAdapter } from '@exo/types';
import type { GuardedStore } from './settings-store';

/** Where the settings database keeps the time review was turned off. */
export const REVIEW_OFF_KEY = 'reviewOffAt';

/** The kept cutoff in `adapter` (the settings database): a number, else nothing. */
export function storedCutoff(adapter: StorageAdapter): AutoResendDeps['cutoff'] {
  return {
    read: async () => {
      const at = await adapter.get(REVIEW_OFF_KEY);
      return typeof at === 'number' && Number.isFinite(at) ? at : undefined;
    },
    write: (at) => (at === undefined ? adapter.remove(REVIEW_OFF_KEY) : adapter.set(REVIEW_OFF_KEY, at)),
  };
}

export interface AutoResendDeps {
  /** The "Review queued captures after a server change" setting. */
  reviewQueued: GuardedStore<boolean>;
  captures: { list(): Promise<Capture[]> };
  /** The user's Resend: binds a held capture to the server now saved and queues it. */
  resend(id: string): Promise<void>;
  /**
   * Where the time review was turned off is kept (ms since the epoch;
   * undefined while review is on), so a restarted worker keeps the cutoff.
   */
  cutoff: { read(): Promise<number | undefined>; write(at: number | undefined): Promise<void> };
  now?: () => number;
}

export interface AutoResend {
  /** Resend what is held for a server change, when review is off. Serialized. */
  run(): Promise<void>;
  /** The server changed: captures refused before are tried again. */
  serverChanged(): void;
}

/**
 * With review off, a capture held because the server changed is resent to
 * the server now saved, as the user's Resend would: same key, profile and
 * pipeline stamped for that server, every refusal kept (the capture stays
 * held and Recent shows it). With review on, or the setting unreadable,
 * nothing is sent: held captures wait for the user. Only a capture held
 * after review was turned off is resent: one held before stays held for
 * the user to resend or discard. The time it was turned off is kept
 * (`cutoff`), so a restarted worker keeps it; review found off with no
 * time kept (turned off while no worker ran) counts from that start.
 * Review read as on clears it. A capture refused once is not tried again
 * until the server changes. Captures held for another reason (a setting
 * that cannot be read) are left alone.
 */
export function createAutoResend({ reviewQueued, captures, resend, cutoff, now = Date.now }: AutoResendDeps): AutoResend {
  const refused = new Set<string>();
  let running: Promise<void> | null = null;
  let again = false;
  /** Captures held before this stay held; undefined while review is not seen off. */
  let since: number | undefined;
  /** Whether this worker has cleared the kept time since it started. */
  let cleared = false;
  /**
   * Review was seen on but clearing the kept time has not been written: the
   * kept time is stale (it predates captures held under review) and is not
   * read back as the cutoff.
   */
  let keptStale = false;

  /**
   * Read before each resend: turning review on stops a pass under way. The
   * cutoff and the cleared mark change only once their write succeeds; a
   * failed write sends nothing on this pass and is tried again on the next.
   */
  async function reviewOff(): Promise<boolean> {
    const review = await reviewQueued.read();
    // Unreadable: treated as on, the kept time left as it is.
    if (!review.ok) return false;
    try {
      if (!review.value) {
        if (since === undefined) {
          const kept = keptStale ? undefined : await cutoff.read().catch(() => undefined);
          const next = typeof kept === 'number' && Number.isFinite(kept) ? kept : now();
          if (next !== kept) await cutoff.write(next);
          since = next;
          keptStale = false;
        }
        return true;
      }
      // On: the kept time goes (once per worker, and on each turn back on).
      if (since !== undefined || !cleared) {
        since = undefined;
        keptStale = true;
        await cutoff.write(undefined);
        cleared = true;
        keptStale = false;
      }
    } catch {
      // The kept time could not be written: nothing is sent on this pass.
    }
    return false;
  }

  async function once(): Promise<void> {
    if (!(await reviewOff())) return;
    for (const c of await captures.list()) {
      if (c.state !== 'held' || c.error !== SERVER_CHANGED || c.updatedAt < since! || refused.has(c.id)) continue;
      if (!(await reviewOff())) return;
      try {
        await resend(c.id);
      } catch {
        refused.add(c.id);
      }
    }
  }

  async function loop(): Promise<void> {
    do {
      again = false;
      await once();
    } while (again);
    running = null;
  }

  return {
    run() {
      if (running) {
        again = true;
        return running;
      }
      running = loop();
      return running;
    },
    serverChanged() {
      refused.clear();
    },
  };
}
