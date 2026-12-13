/**
 * The server's live events as an extension page sees them: what the worker
 * relays over the event-stream port (ADR-092 rule 6). The worker holds the
 * stream, with the token, only while a page holds this port, and posts
 * each event's kind; the page never opens the stream itself
 * (src/token-isolation.test.ts). Any number of subscribers share one port:
 * it connects on the first and closes after the last. Nothing here is
 * global, so several providers and modules can share one feed (DR-6).
 */
import { PersistentPort, type PortLike } from '@exo/messaging';
import { isRelayedEvent, type RelayedEvent } from '../services/events';

export type { EventKind, RelayedEvent } from '../services/events';

export interface EventFeed {
  subscribe(listener: (e: RelayedEvent) => void): () => void;
}

export interface PortFeedOptions {
  /** Open the event-stream port to the worker (`runtime.connect({ name: EVENT_STREAM_PORT })`). */
  connect(): PortLike;
  /** Timer hooks for tests. */
  setTimer?(fn: () => void, ms: number): unknown;
  clearTimer?(handle: unknown): void;
}

/**
 * A feed over the worker's event-stream port. When the worker stops (MV3
 * eviction) the port drops; while anyone is subscribed the port reconnects
 * with backoff, which starts the worker and its stream again.
 */
export function createPortFeed({ connect, setTimer, clearTimer }: PortFeedOptions): EventFeed {
  const listeners = new Set<(e: RelayedEvent) => void>();
  let port: PersistentPort | null = null;

  function emit(m: unknown) {
    if (!isRelayedEvent(m)) return;
    for (const l of listeners) {
      try {
        l({ kind: m.kind });
      } catch {
        // One subscriber's failure must not starve the others.
      }
    }
  }

  return {
    subscribe(listener) {
      listeners.add(listener);
      if (!port) {
        port = new PersistentPort({
          connect,
          onMessage: emit,
          initialBackoffMs: 250,
          maxBackoffMs: 5000,
          ...(setTimer ? { setTimer } : {}),
          ...(clearTimer ? { clearTimer } : {}),
        });
      }
      return () => {
        if (!listeners.delete(listener) || listeners.size > 0) return;
        port?.close();
        port = null;
      };
    },
  };
}
