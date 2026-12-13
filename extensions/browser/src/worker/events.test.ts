/** @jest-environment node */

import { createMemoryStorageAdapter } from '@exo/testing';
import type { Job } from '../api/types';
import type { OpenEventsOptions, ServerEvent } from '../api/sse';
import { createCaptureStore, type CaptureStore, type NewCapture } from '../models/captures';
import { EVENT_STREAM_PORT } from '../services/events';
import { EventRelay, type EventRelayDeps, type StreamConnection } from './events';
import { portPair } from './testing/port-pair';

const SERVER = 'https://ctxt.example.test';

const PAGE: NewCapture = {
  kind: 'page',
  url: 'https://example.com/a',
  title: 'A',
  sourceKey: 'https://example.com/a',
  fingerprint: 'f'.repeat(64),
  hints: [],
  mentions: [],
  sittingId: '',
  serverOrigin: SERVER,
};

interface Opened {
  opts: OpenEventsOptions;
  closed: boolean;
}

function setup(
  captures: CaptureStore = createCaptureStore({ adapter: createMemoryStorageAdapter() }),
  extra: Partial<EventRelayDeps> = {},
) {
  const opened: Opened[] = [];
  const pageCounts: number[] = [];
  const conn = { serverUrl: SERVER, token: 'tok', jobs: new Map<string, Partial<Job>>(), jobCalls: [] as string[], down: false };
  const connect = async (): Promise<StreamConnection> => ({
    serverUrl: conn.serverUrl,
    token: conn.token,
    api: {
      job: async (id: string) => {
        conn.jobCalls.push(id);
        if (conn.down) throw new Error('unreachable');
        return { id, status: 'completed', result_id: '', ...conn.jobs.get(id) } as Job;
      },
    },
  });
  const relay = new EventRelay({
    connect,
    captures,
    open: (opts) => {
      const o: Opened = { opts, closed: false };
      opened.push(o);
      return { status: () => 'open', close: () => void (o.closed = true) };
    },
    onPages: (n) => pageCounts.push(n),
    ...extra,
  });
  const page = () => {
    const p = portPair(EVENT_STREAM_PORT);
    relay.attach(p.worker);
    return p;
  };
  /** Deliver a server event on the newest stream and wait for it to be applied and relayed. */
  const emit = async (type: string, data?: unknown) => {
    const e: ServerEvent = { id: 'e', type, ...(data === undefined ? {} : { data }) };
    opened.at(-1)!.opts.onEvent(e);
    await relay.idle();
  };
  return { relay, opened, page, emit, conn, captures, pageCounts };
}

const flush = () => new Promise((r) => setTimeout(r, 0));

async function sentCapture(captures: CaptureStore, jobId: string, serverOrigin = SERVER) {
  const c = await captures.stage({ ...PAGE, serverOrigin }, 'body');
  await captures.transition(c.id, 'queued');
  return captures.transition(c.id, 'sent', { jobId });
}

describe('EventRelay', () => {
  it('opens no stream while no page is connected', async () => {
    const s = setup();
    await flush();
    expect(s.opened).toHaveLength(0);
    expect(s.relay.pages()).toBe(0);
  });

  it('opens one stream on the configured server, with the token, when the first page connects', async () => {
    const s = setup();
    s.page();
    s.page();
    await flush();
    expect(s.opened).toHaveLength(1);
    expect(s.opened[0].opts).toMatchObject({ baseUrl: SERVER, token: 'tok' });
    expect(s.relay.pages()).toBe(2);
  });

  it('closes the stream when the last page disconnects', async () => {
    const s = setup();
    const a = s.page();
    const b = s.page();
    await flush();
    a.page.disconnect();
    expect(s.opened[0].closed).toBe(false);
    b.page.disconnect();
    expect(s.opened[0].closed).toBe(true);
    expect(s.relay.pages()).toBe(0);
  });

  it('a page gone before the server settings were read opens nothing', async () => {
    const s = setup();
    const a = s.page();
    a.page.disconnect();
    await flush();
    expect(s.opened).toHaveLength(0);
  });

  it('reports the page count as pages come and go (the job poll follows it)', async () => {
    const s = setup();
    const a = s.page();
    const b = s.page();
    a.page.disconnect();
    b.page.disconnect();
    expect(s.pageCounts).toEqual([1, 2, 1, 0]);
  });

  it('after eviction a fresh worker opens the stream again when a page reconnects', async () => {
    const first = setup();
    const p = first.page();
    await flush();
    p.page.disconnect(); // the browser stopped the worker: the port drops
    const fresh = setup(first.captures);
    fresh.page();
    await flush();
    expect(fresh.opened).toHaveLength(1);
  });

  it('job.completed: the sent capture is done, with the object the job made; pages get the kind only', async () => {
    const s = setup();
    const c = await sentCapture(s.captures, 'j1');
    s.conn.jobs.set('j1', { status: 'completed', result_id: 'obj-1' });
    const p = s.page();
    await flush();
    await s.emit('ctxt.runtime.job.completed', { job_id: 'j1', object_count: 1, duration_ms: 5 });
    expect(await s.captures.get(c.id)).toMatchObject({ state: 'done', objectId: 'obj-1' });
    expect(p.worker.posted).toEqual([{ kind: 'job.completed' }]);
  });

  it('job.failed: the sent capture fails with the reason', async () => {
    const s = setup();
    const c = await sentCapture(s.captures, 'j1');
    s.page();
    await flush();
    await s.emit('ctxt.runtime.job.failed', { job_id: 'j1', error: 'pipeline broke' });
    expect(await s.captures.get(c.id)).toMatchObject({ state: 'failed', error: 'pipeline broke' });
    expect(s.conn.jobCalls).toEqual([]);
  });

  it('a refused resume settles waiting captures from GET /jobs/{id} and tells pages to refetch everything', async () => {
    const s = setup();
    const done = await sentCapture(s.captures, 'j1');
    const failed = await sentCapture(s.captures, 'j2');
    const running = await sentCapture(s.captures, 'j3');
    const other = await sentCapture(s.captures, 'j4', 'https://old.example.test');
    s.conn.jobs.set('j1', { status: 'completed', result_id: 'obj-1' });
    s.conn.jobs.set('j2', { status: 'failed', error: 'pipeline broke' });
    s.conn.jobs.set('j3', { status: 'running' });
    const p = s.page();
    await flush();
    s.opened.at(-1)!.opts.onResync!();
    await s.relay.idle();
    expect(s.conn.jobCalls.sort()).toEqual(['j1', 'j2', 'j3']);
    expect(await s.captures.get(done.id)).toMatchObject({ state: 'done', objectId: 'obj-1' });
    expect(await s.captures.get(failed.id)).toMatchObject({ state: 'failed', error: 'pipeline broke' });
    expect(await s.captures.get(running.id)).toMatchObject({ state: 'sent' });
    expect(await s.captures.get(other.id)).toMatchObject({ state: 'sent' });
    expect(p.worker.posted).toEqual([{ kind: 'resync' }]);
  });

  it('a resync whose job lookups fail still tells pages to refetch', async () => {
    const s = setup();
    await sentCapture(s.captures, 'j1');
    const p = s.page();
    await flush();
    s.conn.down = true;
    s.opened.at(-1)!.opts.onResync!();
    await s.relay.idle();
    expect(p.worker.posted).toEqual([{ kind: 'resync' }]);
  });

  it("events from the current server leave another server's captures alone, same job id or not", async () => {
    const s = setup();
    const other = await sentCapture(s.captures, 'j1', 'https://old.example.test');
    s.page();
    await flush();
    await s.emit('ctxt.runtime.job.completed', { job_id: 'j1' });
    await s.emit('ctxt.runtime.job.failed', { job_id: 'j1', error: 'x' });
    expect((await s.captures.get(other.id))?.state).toBe('sent');
    expect(s.conn.jobCalls).toEqual([]);
  });

  it('a job event for no local capture asks the server nothing', async () => {
    const s = setup();
    const p = s.page();
    await flush();
    await s.emit('ctxt.runtime.job.completed', { job_id: 'someone-else' });
    expect(s.conn.jobCalls).toEqual([]);
    expect(p.worker.posted).toEqual([{ kind: 'job.completed' }]);
  });

  it('object events are relayed by kind, the short form too; other types are not relayed', async () => {
    const s = setup();
    const p = s.page();
    await flush();
    await s.emit('ctxt.runtime.object.ingested', { object_id: 'o1', source: 'https://secret.example/x' });
    await s.emit('object.updated', { object_id: 'o1' });
    await s.emit('ctxt.runtime.object.deleted', { object_id: 'o1' });
    await s.emit('ctxt.runtime.job.completed', 'not an object');
    expect(p.worker.posted).toEqual([{ kind: 'object.ingested' }, { kind: 'object.updated' }, { kind: 'job.completed' }]);
  });

  it('hands object events, payload included, to the lookups cache before pages hear of them', async () => {
    const seen: ServerEvent[] = [];
    const s = setup(undefined, { onObjectEvent: async (e) => void seen.push(e) });
    const p = s.page();
    await flush();
    await s.emit('ctxt.runtime.object.ingested', { object_id: 'o1', source: 'https://example.com/a' });
    await s.emit('object.updated', { object_id: 'o2' });
    await s.emit('ctxt.runtime.job.completed', { job_id: 'j1' });
    expect(seen.map((e) => e.data)).toEqual([
      { object_id: 'o1', source: 'https://example.com/a' },
      { object_id: 'o2' },
    ]);
    expect(p.worker.posted).toEqual([{ kind: 'object.ingested' }, { kind: 'object.updated' }, { kind: 'job.completed' }]);
  });

  it('still relays an object event the lookups cache failed on', async () => {
    const s = setup(undefined, { onObjectEvent: async () => Promise.reject(new Error('db closed')) });
    const p = s.page();
    await flush();
    await s.emit('object.updated', { object_id: 'o2' });
    expect(p.worker.posted).toEqual([{ kind: 'object.updated' }]);
  });

  it('relays to every connected page and survives a page whose port is gone', async () => {
    const s = setup();
    const a = s.page();
    const b = s.page();
    await flush();
    (a.worker as { postMessage(m: unknown): void }).postMessage = () => {
      throw new Error('Attempting to use a disconnected port object');
    };
    await s.emit('object.updated');
    expect(b.worker.posted).toEqual([{ kind: 'object.updated' }]);
  });

  it('restart() reopens the stream with the new settings while a page is connected', async () => {
    const s = setup();
    s.page();
    await flush();
    s.conn.token = 'new';
    s.relay.restart();
    await flush();
    expect(s.opened[0].closed).toBe(true);
    expect(s.opened[1].opts.token).toBe('new');
  });

  it('restart() with no page connected opens nothing', async () => {
    const s = setup();
    s.relay.restart();
    await flush();
    expect(s.opened).toHaveLength(0);
  });

  it('events from a stream closed by restart() are not applied', async () => {
    const s = setup();
    const c = await sentCapture(s.captures, 'j1');
    s.page();
    await flush();
    const stale = s.opened[0];
    s.relay.restart();
    await flush();
    stale.opts.onEvent({ id: 'e', type: 'ctxt.runtime.job.failed', data: { job_id: 'j1' } });
    await s.relay.idle();
    expect((await s.captures.get(c.id))?.state).toBe('sent');
  });
});
