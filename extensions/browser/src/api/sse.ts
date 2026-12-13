/**
 * The server's event stream, GET /api/v1/events, read with fetch and a
 * streamed body: EventSource cannot send the bearer header (ADR-092 rule 6).
 * Worker only: it takes the token. Pages get what the worker relays
 * (src/worker/events.ts); they never open the stream
 * (src/token-isolation.test.ts).
 */
import { EVENT_KINDS, type EventKind } from '../services/events';

/** One CloudEvents envelope from a `data:` field (internal/events/cloudevent.go). */
export interface ServerEvent {
  id: string;
  type: string;
  time?: string;
  data?: unknown;
}

/** Longest line kept, in chars; a longer one drops its event. */
export const MAX_LINE_CHARS = 64 * 1024;
/** Most `data` an event may carry, in chars; more drops the event. */
export const MAX_EVENT_CHARS = 256 * 1024;

interface RawEvent {
  id?: string;
  data: string;
}

export interface SseParserOptions {
  maxLine?: number;
  maxEvent?: number;
}

/**
 * Incremental `text/event-stream` parser: feed chunks, get complete events.
 * Comments (heartbeats) are skipped. A line longer than `maxLine`, or an
 * event with more than `maxEvent` of data, drops that whole event; the
 * parser resumes at the next one. Unterminated input held is at most one
 * line.
 */
export function createSseParser({ maxLine = MAX_LINE_CHARS, maxEvent = MAX_EVENT_CHARS }: SseParserOptions = {}): {
  push(chunk: string): RawEvent[];
} {
  let buf = '';
  let data: string[] = [];
  let size = 0;
  let id: string | undefined;
  // The current event lost a line to a bound: drop it at its end.
  let broken = false;
  // Inside an oversize line: discard input up to its end.
  let skipping = false;

  function endEvent(out: RawEvent[]) {
    if (!broken && data.length) out.push({ id, data: data.join('\n') });
    data = [];
    size = 0;
    id = undefined;
    broken = false;
  }

  function line(text: string, out: RawEvent[]) {
    if (text === '') return endEvent(out);
    if (broken || text.startsWith(':')) return;
    const colon = text.indexOf(':');
    const field = colon < 0 ? text : text.slice(0, colon);
    const value = colon < 0 ? '' : text.slice(colon + 1).replace(/^ /, '');
    if (field === 'data') {
      size += value.length + 1;
      if (size > maxEvent) {
        broken = true;
        data = [];
        return;
      }
      data.push(value);
    } else if (field === 'id') id = value;
  }

  return {
    push(chunk) {
      buf += chunk;
      const out: RawEvent[] = [];
      let nl: number;
      while ((nl = buf.search(/\r\n|\r|\n/)) >= 0) {
        // A '\r' ending the chunk may be the first half of '\r\n': wait for
        // the next chunk, or a lone '\n' there would read as a blank line.
        if (nl === buf.length - 1 && buf[nl] === '\r') break;
        const text = buf.slice(0, nl);
        buf = buf.slice(nl + (buf.startsWith('\r\n', nl) ? 2 : 1));
        if (skipping) {
          skipping = false;
          continue;
        }
        if (text.length > maxLine) {
          broken = true;
          data = [];
          continue;
        }
        line(text, out);
      }
      if (buf.length > maxLine) {
        buf = '';
        skipping = true;
        broken = true;
        data = [];
      }
      return out;
    },
  };
}

function toServerEvent(raw: RawEvent): ServerEvent | null {
  try {
    const env = JSON.parse(raw.data) as Partial<ServerEvent> | null;
    if (typeof env !== 'object' || env === null || typeof env.type !== 'string') return null;
    return {
      id: typeof env.id === 'string' ? env.id : (raw.id ?? ''),
      type: env.type,
      ...(typeof env.time === 'string' ? { time: env.time } : {}),
      ...('data' in env ? { data: env.data } : {}),
    };
  } catch {
    return null;
  }
}

/**
 * The kind of a server event type, matched by suffix: the server names
 * topics `ctxt.runtime.job.completed` and may send `object.updated` short.
 * Null for any other type.
 */
export function eventKind(type: string): EventKind | null {
  return EVENT_KINDS.find((k) => type === k || type.endsWith(`.${k}`)) ?? null;
}

/** closed: close() was called. unauthorized: the server refused the token; no retry. */
export type StreamStatus = 'connecting' | 'open' | 'retrying' | 'unauthorized' | 'closed';

export interface OpenEventsOptions {
  /** The configured server; the stream goes nowhere else. */
  baseUrl: string;
  /** Bearer token; empty sends no Authorization header. */
  token?: string;
  onEvent(e: ServerEvent): void;
  onStatus?(s: StreamStatus): void;
  /**
   * The server could not resume after the last event id (410
   * EVENT_ID_EXPIRED, or 400 INVALID_EVENT_ID): events in between are
   * lost. Called before the stream reconnects without an id; the caller
   * resyncs from the API.
   */
  onResync?(): void;
  fetchImpl?: typeof fetch;
  /** Delay before reconnect attempt `n` (0-based). Default: 1 s doubling, capped at 30 s. */
  backoff?(attempt: number): number;
  schedule?(fn: () => void, ms: number): () => void;
}

export interface EventStream {
  status(): StreamStatus;
  /** Abort the request and any pending reconnect; nothing is delivered after. */
  close(): void;
}

const defaultBackoff = (n: number) => Math.min(30_000, 1000 * 2 ** n);
const defaultSchedule = (fn: () => void, ms: number) => {
  const t = setTimeout(fn, ms);
  return () => clearTimeout(t);
};

/**
 * Statuses the server answers a Last-Event-ID it cannot resume from
 * (internal/server/http/handlers_events.go): 410 EVENT_ID_EXPIRED, 400
 * INVALID_EVENT_ID. Matched on a request that sent an id only; the
 * status is enough, so a proxy's body cannot keep a dead id alive.
 */
const RESUME_REFUSED = [400, 410];

/**
 * Read the server's events until close(): reconnects after a drop or a
 * refused attempt with backoff, resuming after the last event id seen.
 * A resume the server refuses drops the id, calls onResync and
 * reconnects at once without one. A 401 or 403 ends it: a new token
 * starts a new stream.
 */
export function openEvents({
  baseUrl,
  token,
  onEvent,
  onStatus,
  onResync,
  fetchImpl = (input, init) => globalThis.fetch(input, init),
  backoff = defaultBackoff,
  schedule = defaultSchedule,
}: OpenEventsOptions): EventStream {
  const url = `${baseUrl.replace(/\/+$/, '')}/api/v1/events`;
  const ctrl = new AbortController();
  let status: StreamStatus = 'connecting';
  let cancelRetry: (() => void) | null = null;
  let lastEventId: string | undefined;
  let attempt = 0;

  const closed = () => ctrl.signal.aborted;
  function setStatus(s: StreamStatus) {
    status = s;
    onStatus?.(s);
  }

  async function run() {
    setStatus(attempt === 0 ? 'connecting' : 'retrying');
    let delay: number | null = null;
    try {
      const headers: Record<string, string> = { Accept: 'text/event-stream' };
      if (token) headers.Authorization = `Bearer ${token}`;
      const resumedFrom = lastEventId;
      if (resumedFrom) headers['Last-Event-ID'] = resumedFrom;
      // A dpkms session cookie would widen what the bearer token may do.
      const res = await fetchImpl(url, { method: 'GET', headers, signal: ctrl.signal, credentials: 'omit', cache: 'no-store' });
      if (closed()) return;
      if (res.status === 401 || res.status === 403) {
        setStatus('unauthorized');
        return;
      }
      if (resumedFrom && RESUME_REFUSED.includes(res.status)) {
        lastEventId = undefined;
        delay = 0;
        onResync?.();
        throw new Error(`event stream: resume refused, HTTP ${res.status}`);
      }
      if (!res.ok || !res.body) throw new Error(`event stream: HTTP ${res.status}`);
      attempt = 0;
      setStatus('open');
      const reader = res.body.getReader();
      const decoder = new TextDecoder();
      const parser = createSseParser();
      for (;;) {
        const { done, value } = await reader.read();
        if (done || closed()) break;
        for (const raw of parser.push(decoder.decode(value, { stream: true }))) {
          if (closed()) return;
          if (raw.id) lastEventId = raw.id;
          const e = toServerEvent(raw);
          if (e) onEvent(e);
        }
      }
    } catch {
      // Dropped or refused: fall through to reconnect.
    }
    if (closed()) return;
    setStatus('retrying');
    cancelRetry = schedule(() => {
      cancelRetry = null;
      if (!closed()) void run();
    }, delay ?? backoff(attempt++));
  }

  void run();

  return {
    status: () => status,
    close() {
      if (closed()) return;
      cancelRetry?.();
      cancelRetry = null;
      ctrl.abort();
      setStatus('closed');
    },
  };
}
