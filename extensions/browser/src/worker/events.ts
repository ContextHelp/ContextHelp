import type { PortLike } from '@exo/messaging';
import type { ApiClient } from '../api/client';
import { eventKind, openEvents, type EventStream, type OpenEventsOptions, type ServerEvent } from '../api/sse';
import { originOf, type CaptureStore, type JobOutcome } from '../models/captures';
import { outcomeOf } from '../jobs/job-poll';
import { RESYNC, type EventKind, type RelayedEvent } from '../services/events';

/** The configured server, the token bound to it and a client: what a stream starts with. */
export interface StreamConnection {
  serverUrl: string;
  token: string;
  api: Pick<ApiClient, 'job'>;
}

export interface EventRelayDeps {
  /** Read when a stream starts, never cached: a new server or token applies to the next one. */
  connect(): Promise<StreamConnection>;
  captures: CaptureStore;
  /** The stream reader; openEvents unless a test passes a fake. */
  open?(opts: OpenEventsOptions): EventStream;
  /** Called with the page count whenever a page comes or goes. */
  onPages?(count: number): void;
  /**
   * An object.ingested or object.updated event, payload included, before
   * pages hear of it: the lookups cache drops what it names.
   */
  onObjectEvent?(e: ServerEvent): Promise<unknown>;
}

/** The job id a job event names, if it names one. */
function jobIdOf(e: ServerEvent): string | null {
  const id = typeof e.data === 'object' && e.data !== null ? (e.data as { job_id?: unknown }).job_id : undefined;
  return typeof id === 'string' && id !== '' ? id : null;
}

function errorOf(e: ServerEvent): string | undefined {
  const err = typeof e.data === 'object' && e.data !== null ? (e.data as { error?: unknown }).error : undefined;
  return typeof err === 'string' && err !== '' ? err : undefined;
}

/**
 * The server's event stream, held by the worker for extension pages
 * (ADR-092 rules 5-7). The stream is open only while at least one page
 * holds the event-stream port: the first page opens it, with the token,
 * on the server configured then; the last page to leave closes it. When
 * the browser stops the worker the ports drop with it; a page that
 * reconnects starts the worker, and the stream, again.
 *
 * A job event moves the sent captures carrying its job id, and only those
 * bound to the server the stream reads: done (with the object the job
 * made) or failed. An object event goes to `onObjectEvent` (the lookups
 * cache). Pages then get the event's kind, nothing more: no token, no
 * server payload.
 *
 * When the server cannot resume the stream (events may be lost), each
 * sent capture bound to that server is settled from GET /jobs/{id}, and
 * pages are told to resync: they refetch everything.
 */
export class EventRelay {
  private readonly ports = new Set<PortLike>();
  private stream: EventStream | null = null;
  // Bumped on every start and stop: a stale start or stream does nothing.
  private generation = 0;
  // Events are applied and relayed one at a time, in order.
  private queue: Promise<void> = Promise.resolve();

  constructor(private readonly deps: EventRelayDeps) {}

  /** Pages holding the port now. */
  pages(): number {
    return this.ports.size;
  }

  /** A page's event-stream port, already checked to come from an extension page. */
  attach(port: PortLike): void {
    if (this.ports.has(port)) return;
    this.ports.add(port);
    port.onDisconnect.addListener(() => this.detach(port));
    this.deps.onPages?.(this.ports.size);
    if (this.ports.size === 1) void this.start();
  }

  /** The server or token changed: a connected page gets a stream on the new settings. */
  restart(): void {
    this.stop();
    if (this.ports.size > 0) void this.start();
  }

  /** Resolves once every event received so far is applied and relayed. */
  idle(): Promise<void> {
    return this.queue;
  }

  private detach(port: PortLike): void {
    if (!this.ports.delete(port)) return;
    this.deps.onPages?.(this.ports.size);
    if (this.ports.size === 0) this.stop();
  }

  private async start(): Promise<void> {
    const generation = ++this.generation;
    let conn: StreamConnection;
    try {
      conn = await this.deps.connect();
    } catch (err) {
      console.warn('event stream: settings:', err instanceof Error ? err.message : String(err));
      return;
    }
    if (generation !== this.generation || this.ports.size === 0) return;
    const origin = originOf(conn.serverUrl);
    const open = this.deps.open ?? openEvents;
    this.stream = open({
      baseUrl: conn.serverUrl,
      token: conn.token,
      onEvent: (e) => {
        if (generation !== this.generation) return;
        this.queue = this.queue.then(() => this.handle(e, generation, origin, conn.api));
      },
      onResync: () => {
        if (generation !== this.generation) return;
        this.queue = this.queue.then(() => this.resync(generation, origin, conn.api));
      },
    });
  }

  private stop(): void {
    this.generation++;
    this.stream?.close();
    this.stream = null;
  }

  private async handle(e: ServerEvent, generation: number, origin: string, api: StreamConnection['api']): Promise<void> {
    const kind = eventKind(e.type);
    if (!kind || generation !== this.generation) return;
    try {
      await this.apply(kind, e, origin, api);
    } catch (err) {
      console.warn('event stream: apply:', err instanceof Error ? err.message : String(err));
    }
    this.relay({ kind });
  }

  private async resync(generation: number, origin: string, api: StreamConnection['api']): Promise<void> {
    if (generation !== this.generation) return;
    const { captures } = this.deps;
    try {
      for (const c of await captures.waiting(origin)) {
        if (generation !== this.generation) return;
        const outcome = outcomeOf(await api.job(c.jobId!));
        if (outcome) await captures.settleJob(origin, c.jobId!, outcome);
      }
    } catch (err) {
      // The poll or the next resync settles the rest.
      console.warn('event stream: resync:', err instanceof Error ? err.message : String(err));
    }
    this.relay({ kind: RESYNC });
  }

  private async apply(kind: EventKind, e: ServerEvent, origin: string, api: StreamConnection['api']): Promise<void> {
    if (kind === 'object.ingested' || kind === 'object.updated') {
      await this.deps.onObjectEvent?.(e);
      return;
    }
    if (kind !== 'job.completed' && kind !== 'job.failed') return;
    const jobId = jobIdOf(e);
    if (!jobId) return;
    const { captures } = this.deps;
    if (!(await captures.waiting(origin)).some((c) => c.jobId === jobId)) return;
    let outcome: JobOutcome;
    if (kind === 'job.failed') {
      const error = errorOf(e);
      outcome = { status: 'failed', ...(error ? { error } : {}) };
    } else {
      // job.completed names no object; the job record does. Done either way.
      const job = await api.job(jobId).catch(() => null);
      outcome = { status: 'completed', ...(job?.result_id ? { objectId: job.result_id } : {}) };
    }
    await captures.settleJob(origin, jobId, outcome);
  }

  private relay(event: RelayedEvent): void {
    for (const port of this.ports) {
      try {
        port.postMessage(event);
      } catch {
        // A port the browser already closed; its disconnect removes it.
      }
    }
  }
}
