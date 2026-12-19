import { SERVER_CHANGED, type Capture } from '../models/captures';
import type { ReviewStore } from './settings-store';

export interface AutoResendDeps {
  /**
   * The "Review queued captures after a server change" setting, with the
   * time it was turned off stored in the same value.
   */
  review: Pick<ReviewStore, 'readRecord'>;
  captures: { list(): Promise<Capture[]> };
  /** The user's Resend: binds a held capture to the server now saved and queues it. */
  resend(id: string): Promise<void>;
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
 * the user to resend or discard. The time it was turned off is stored with
 * the setting, so a restarted worker reads the same cutoff and nothing here
 * writes it. A capture refused once is not tried again until the server
 * changes. Captures held for another reason (a setting that cannot be
 * read) are left alone.
 */
export function createAutoResend({ review, captures, resend }: AutoResendDeps): AutoResend {
  const refused = new Set<string>();
  let running: Promise<void> | null = null;
  let again = false;

  /** When review was turned off; undefined while it is on or unreadable. Read before each resend. */
  async function offSince(): Promise<number | undefined> {
    const r = await review.readRecord();
    return r.ok && !r.value.on ? r.value.offAt : undefined;
  }

  async function once(): Promise<void> {
    if ((await offSince()) === undefined) return;
    for (const c of await captures.list()) {
      if (c.state !== 'held' || c.error !== SERVER_CHANGED || refused.has(c.id)) continue;
      // Turning review on (or off again, later) stops or moves a pass under way.
      const since = await offSince();
      if (since === undefined) return;
      if (c.updatedAt < since) continue;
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
