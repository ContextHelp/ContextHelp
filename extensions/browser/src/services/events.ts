/**
 * What the worker relays from the server's event stream to extension
 * pages (ADR-092 rule 6). The worker reads the stream with the token and
 * posts pages only the kind of each event it knows: no token, no server
 * payload. Pages use it to refresh what they show.
 */

/** Port name pages open to receive the server's events from the worker. */
export const EVENT_STREAM_PORT = 'ctxt-server-events';

/** The server events the extension acts on, by type suffix. */
export const EVENT_KINDS = ['job.completed', 'job.failed', 'object.ingested', 'object.updated'] as const;

export type EventKind = (typeof EVENT_KINDS)[number];

/** One relayed event: its kind and nothing else. */
export interface RelayedEvent {
  kind: EventKind;
}

export function isRelayedEvent(m: unknown): m is RelayedEvent {
  return (
    typeof m === 'object' &&
    m !== null &&
    Object.keys(m).length === 1 &&
    (EVENT_KINDS as readonly unknown[]).includes((m as { kind?: unknown }).kind)
  );
}
