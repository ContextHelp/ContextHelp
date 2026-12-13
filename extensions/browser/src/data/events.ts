/**
 * Shared consumer for GET /api/v1/events. The stream is read with fetch and a
 * streamed body (EventSource cannot send the bearer header); the caller's
 * `open` adds the header, so the feed is meant to run in the worker, which
 * holds the token; pages and content scripts never open the stream
 * (src/token-isolation.test.ts). Nothing starts it yet: the worker accepts
 * the event-stream port from extension pages only (src/worker/sender.ts),
 * but the relay onto that port is not built. Any number of
 * subscribers: it connects on the first and closes after the last. Nothing
 * here is global.
 */

/** One CloudEvents envelope from the `data:` field. */
export interface ServerEvent {
  id: string;
  type: string;
  time?: string;
  data?: unknown;
}

export type FeedStatus = 'idle' | 'connecting' | 'open' | 'retrying' | 'unauthorized';

export interface EventFeed {
  subscribe(listener: (e: ServerEvent) => void): () => void;
  status(): FeedStatus;
  onStatus(listener: (s: FeedStatus) => void): () => void;
}

export interface EventFeedOptions {
  /** Open the stream; `lastEventId` resumes after the last event seen. */
  open(signal: AbortSignal, lastEventId?: string): Promise<Response>;
  /** Delay before reconnect attempt `n` (0-based). Default: 1 s doubling, capped at 30 s. */
  backoff?(attempt: number): number;
  schedule?(fn: () => void, ms: number): () => void;
}

interface RawEvent {
  id?: string;
  data: string;
}

/** Incremental `text/event-stream` parser: feed chunks, get complete events. */
export function createSseParser(): { push(chunk: string): RawEvent[] } {
  let buf = '';
  let data: string[] = [];
  let id: string | undefined;
  return {
    push(chunk) {
      buf += chunk;
      const out: RawEvent[] = [];
      let nl: number;
      while ((nl = buf.search(/\r\n|\r|\n/)) >= 0) {
        const line = buf.slice(0, nl);
        buf = buf.slice(nl + (buf.startsWith('\r\n', nl) ? 2 : 1));
        if (line === '') {
          if (data.length) out.push({ id, data: data.join('\n') });
          data = [];
          id = undefined;
          continue;
        }
        if (line.startsWith(':')) continue; // comment (heartbeat)
        const colon = line.indexOf(':');
        const field = colon < 0 ? line : line.slice(0, colon);
        const value = colon < 0 ? '' : line.slice(colon + 1).replace(/^ /, '');
        if (field === 'data') data.push(value);
        else if (field === 'id') id = value;
      }
      return out;
    },
  };
}

function toServerEvent(raw: RawEvent): ServerEvent | null {
  try {
    const env = JSON.parse(raw.data) as Partial<ServerEvent>;
    if (typeof env.type !== 'string') return null;
    return { id: env.id ?? raw.id ?? '', type: env.type, time: env.time, data: env.data };
  } catch {
    return null;
  }
}

const defaultBackoff = (n: number) => Math.min(30_000, 1000 * 2 ** n);
const defaultSchedule = (fn: () => void, ms: number) => {
  const t = setTimeout(fn, ms);
  return () => clearTimeout(t);
};

export function createEventFeed({
  open,
  backoff = defaultBackoff,
  schedule = defaultSchedule,
}: EventFeedOptions): EventFeed {
  const listeners = new Set<(e: ServerEvent) => void>();
  const statusListeners = new Set<(s: FeedStatus) => void>();
  let status: FeedStatus = 'idle';
  let abort: AbortController | null = null;
  let cancelRetry: (() => void) | null = null;
  let lastEventId: string | undefined;
  let attempt = 0;

  function setStatus(s: FeedStatus) {
    status = s;
    for (const l of statusListeners) l(s);
  }

  function emit(e: ServerEvent) {
    for (const l of listeners) {
      try {
        l(e);
      } catch {
        // One subscriber's failure must not starve the others.
      }
    }
  }

  async function run(ctrl: AbortController) {
    setStatus(attempt === 0 ? 'connecting' : 'retrying');
    try {
      const res = await open(ctrl.signal, lastEventId);
      if (res.status === 401 || res.status === 403) {
        setStatus('unauthorized');
        return;
      }
      if (!res.ok || !res.body) throw new Error(`event stream: HTTP ${res.status}`);
      attempt = 0;
      setStatus('open');
      const reader = res.body.getReader();
      const decoder = new TextDecoder();
      const parser = createSseParser();
      for (;;) {
        const { done, value } = await reader.read();
        if (done) break;
        for (const raw of parser.push(decoder.decode(value, { stream: true }))) {
          if (raw.id) lastEventId = raw.id;
          const e = toServerEvent(raw);
          if (e) emit(e);
        }
      }
    } catch {
      // Dropped or refused: fall through to reconnect.
    }
    if (ctrl.signal.aborted || abort !== ctrl) return;
    setStatus('retrying');
    cancelRetry = schedule(() => {
      cancelRetry = null;
      if (abort === ctrl) void run(ctrl);
    }, backoff(attempt++));
  }

  function start() {
    const ctrl = new AbortController();
    abort = ctrl;
    attempt = 0;
    void run(ctrl);
  }

  function stop() {
    cancelRetry?.();
    cancelRetry = null;
    abort?.abort();
    abort = null;
    setStatus('idle');
  }

  return {
    subscribe(listener) {
      listeners.add(listener);
      if (listeners.size === 1) start();
      return () => {
        if (!listeners.delete(listener)) return;
        if (listeners.size === 0) stop();
      };
    },
    status: () => status,
    onStatus(listener) {
      statusListeners.add(listener);
      return () => statusListeners.delete(listener);
    },
  };
}
