import { SERVER_CHANGED, type Capture } from '../models/captures';
import type { GuardedStore } from './settings-store';

export interface AutoResendDeps {
  /** The "Review queued captures after a server change" setting. */
  reviewQueued: GuardedStore<boolean>;
  captures: { list(): Promise<Capture[]> };
  /** The user's Resend: binds a held capture to the server now saved and queues it. */
  resend(id: string): Promise<void>;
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
 * after review was turned off (or, with it off already, after the worker
 * started) is resent: one held before stays held for the user to resend or
 * discard. A capture refused once is not tried again until the server
 * changes. Captures held for another reason (a setting that cannot be
 * read) are left alone.
 */
export function createAutoResend({ reviewQueued, captures, resend, now = Date.now }: AutoResendDeps): AutoResend {
  const refused = new Set<string>();
  let running: Promise<void> | null = null;
  let again = false;
  /** Captures held before this stay held. */
  let since = now();
  /** Whether review read as off last time; read once at start to see it turned off. */
  let wasOff = false;
  const started = reviewQueued.read().then(
    (r) => void (wasOff = r.ok && !r.value),
    () => undefined,
  );

  /** Read before each resend: turning review on stops a pass under way. */
  async function reviewOff(): Promise<boolean> {
    const review = await reviewQueued.read();
    const off = review.ok && !review.value;
    if (off && !wasOff) since = now();
    wasOff = off;
    return off;
  }

  async function once(): Promise<void> {
    await started;
    if (!(await reviewOff())) return;
    for (const c of await captures.list()) {
      if (c.state !== 'held' || c.error !== SERVER_CHANGED || c.updatedAt < since || refused.has(c.id)) continue;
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
