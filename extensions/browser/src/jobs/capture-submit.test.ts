/** @jest-environment node */

import { ALARM_MIN_DELAY_MS, type JobLifecycleEvent } from '@exo/jobs';
import {
  createFakeAlarms,
  createFakeClock,
  createMemoryStorageAdapter,
  simulateEviction,
  type FakeAlarms,
  type FakeClock,
} from '@exo/testing';
import { createApiClient } from '../api/client';
import { ElementNotSendable, NOT_DUE, TRY_FAILED, createCaptureStore, elementBody, type Capture, type CaptureStore, type NewCapture } from '../models/captures';
import type { DayCounter } from '../models/day-counter';
import { seededCaptureCounter } from '../worker/testing/day-counter';
import { CAPTURE_OFF, type OutboundRules } from '../models/outbound';
import {
  ATTACH_LIST,
  ELEMENT_UNSENDABLE,
  ATTACH_NOT_FOUND,
  CAPTURE_SUBMIT,
  CaptureSubmit,
  SEND_ANCHORS,
  SEND_SUGGESTIONS_FEEDBACK,
  UNREACHABLE,
  captureRequest,
  outboundCapture,
} from './capture-submit';
import { createCaptureJobs, type CaptureJobs } from './registry';

declare const require: (id: string) => unknown;
declare const __dirname: string;

type Mode = 'up' | 'down' | 500 | 503 | 429 | 401 | 400 | 'attach-gone' | 'attach-list' | 'item-stored' | 'element-refused';

/** A fake ctxt server behind the real API client. */
function fakeServer() {
  const calls: { origin: string; path: string; body: Record<string, unknown> }[] = [];
  const rules: OutboundRules = { domainAllow: [], domainDeny: [], redactPreset: 'default' as const, redactCustom: [] };
  const server = {
    mode: 'up' as Mode,
    calls,
    token: 'tok',
    url: 'http://h:1',
    rules,
    retryAfter: undefined as string | undefined,
    /** While set, every request waits for it before it is answered. */
    gate: null as Promise<void> | null,
  };
  const respond = (status: number, body: unknown) => {
    const text = JSON.stringify(body);
    const headers = { get: (n: string) => (n.toLowerCase() === 'retry-after' ? (server.retryAfter ?? null) : null) };
    return { status, ok: status >= 200 && status < 300, text: async () => text, headers } as unknown as Response;
  };
  const fetchImpl = async (url: string, init: RequestInit) => {
    const { pathname: path, origin } = new URL(url);
    calls.push({ origin, path, body: JSON.parse(String(init.body)) as Record<string, unknown> });
    if (server.gate) await server.gate;
    switch (server.mode) {
      case 'down':
        throw new TypeError('Failed to fetch');
      case 500:
        return respond(500, { error: { code: 'internal', message: 'boom' } });
      case 503:
        return respond(503, { error: { code: 'OVERLOADED', message: 'busy' } });
      case 429:
        return respond(429, { error: { code: 'RATE_LIMITED', message: 'slow down' } });
      case 401:
        return respond(401, { error: { code: 'unauthorized', message: 'bad token' } });
      case 400:
        return respond(400, { error: { code: 'invalid', message: 'url is required' } });
      // As dpkms answers an attach_to it refuses (handlers_capture.go writeCaptureError).
      case 'attach-gone':
        return respond(404, { error: { code: 'NOT_FOUND', message: 'attach target: not found' } });
      case 'attach-list':
        return respond(400, {
          error: {
            code: 'INVALID_REQUEST',
            message: 'invalid submission: attach_to names a list: a list gains members only through an item capture',
          },
        });
      // An element body refused (handlers_capture.go): details name the element and its field.
      case 'element-refused':
        return respond(400, {
          error: {
            code: 'INVALID_REQUEST',
            message: 'elements[0].content is 600000 bytes, the limit is 524288',
            details: { index: 0, field: 'content' },
          },
        });
      // An item already stored under its source (POST /capture/item, 200).
      case 'item-stored':
        return respond(200, { object_id: 'obj-item', list_id: 'list-1' });
      default:
        return path === '/api/v1/inbox'
          ? respond(201, { id: 'obj-1', type: 'note', created_at: '', updated_at: '' })
          : respond(202, { job_id: `job-${calls.length}` });
    }
  };
  // The configured server, a client for it and the outbound rules, read together.
  const connect = () => ({
    serverUrl: server.url,
    rules: server.rules,
    api: createApiClient({ baseUrl: server.url, token: server.token, fetchImpl: fetchImpl as unknown as typeof fetch }),
  });
  return { server, connect };
}

const SELECTION: NewCapture = {
  kind: 'selection',
  url: 'https://example.com/a',
  title: 'A',
  sourceKey: 'https://example.com/a#sel-0123456789abcdef',
  fingerprint: 'f'.repeat(64),
  hints: ['go'],
  mentions: [],
  sittingId: 'sit-1',
  serverOrigin: 'http://h:1',
  profile: 'work',
  note: 'why',
};

interface World {
  clock: FakeClock;
  alarms: FakeAlarms;
  adapter: ReturnType<typeof createMemoryStorageAdapter>;
  captures: CaptureStore;
  jobs: CaptureJobs;
  /** Lifecycle events, each with the clock time it was emitted at. */
  events: { e: JobLifecycleEvent; at: number }[];
  server: ReturnType<typeof fakeServer>['server'];
  connect: ReturnType<typeof fakeServer>['connect'];
  /** The daily limit set in options. */
  dailyLimit: number;
  limit: DayCounter;
  /** The jitter source the job runtime draws from; set per test. */
  random: () => number;
  /** A new worker over the same storage, as after eviction. */
  respawn(): void;
  /** Stop the alarm listeners: a due try then waits for the next drain (a browser that deferred the alarm). */
  unlisten(): void;
}

function world(): World {
  const clock = createFakeClock({ start: 1_000_000 });
  const adapter = createMemoryStorageAdapter();
  const { server, connect } = fakeServer();
  const events: World['events'] = [];
  const w = { clock, adapter, events, server, connect, dailyLimit: 500, random: () => 0.5 } as World;
  w.respawn = () => {
    w.alarms = createFakeAlarms(clock);
    w.captures = createCaptureStore({ adapter, now: clock.now });
    w.limit = seededCaptureCounter({ adapter, now: clock.now, limit: () => w.dailyLimit });
    w.jobs = createCaptureJobs({
      adapter,
      captures: w.captures,
      limit: w.limit,
      connect,
      alarms: w.alarms,
      now: clock.now,
      random: () => w.random(),
      onEvent: (e) => events.push({ e, at: clock.now() }),
    });
    w.unlisten = w.jobs.listen();
  };
  w.respawn();
  return w;
}

/** Advance time; due alarms wake the worker. Waits for the drains they start. */
async function advance(w: World, ms: number) {
  w.clock.advance(ms);
  await w.jobs.settled();
}

async function staged(w: World, input: NewCapture = SELECTION, body = 'selected text') {
  return w.captures.stage(input, body);
}

const HOUR = 3_600_000;

/** One macrotask turn: every pending store read and write gets to run. */
const turn = () => new Promise<void>((r) => setTimeout(r, 0));

/**
 * `p`, once it settles within `turns` macrotask turns; else a failure. A
 * deadlock shows as this failure, not as the test's timeout.
 */
async function within<T>(p: Promise<T>, turns = 500): Promise<T> {
  let done = false;
  const settled = p.finally(() => (done = true));
  for (let i = 0; i < turns && !done; i++) await turn();
  if (!done) throw new Error(`still waiting after ${turns} turns`);
  return settled;
}

/** Hold every request until the returned open() is called. */
function hold(w: World): () => void {
  let open!: () => void;
  w.server.gate = new Promise<void>((r) => (open = r));
  return () => {
    w.server.gate = null;
    open();
  };
}
const posts = (w: World) => w.server.calls.filter((c) => c.path.startsWith('/api/v1/capture/'));

describe('CaptureSubmit policy', () => {
  it('is the capture.submit job: 8 tries, exponential from 1s, capped at 5 min, full jitter', () => {
    expect(CAPTURE_SUBMIT).toBe('capture.submit');
    expect(CaptureSubmit.tries).toBe(8);
    expect(CaptureSubmit.backoff).toEqual({ strategy: 'exponential', base: '1s', max: '5m', jitter: 'full' });
  });
});

/** Delay before each retry, from the runtime's retried events. */
const retryGaps = (w: World) =>
  w.events.flatMap(({ e, at }) => (e.type === 'job:retried' && e.runAfter !== null ? [e.runAfter - at] : []));

/** Submit one capture and let every automatic attempt run. */
async function runOut(w: World) {
  const c = await staged(w);
  await w.jobs.submit([c.id]);
  await w.jobs.settled();
  for (let i = 0; i < 20; i++) await advance(w, HOUR);
  return c;
}

const SECONDS = [1, 2, 4, 8, 16, 32, 64];

describe('capture retry delays', () => {
  it('random at the bottom: every retry waits exactly the alarm floor', async () => {
    const w = world();
    w.random = () => 0;
    w.server.mode = 'down';
    await runOut(w);
    expect(ALARM_MIN_DELAY_MS).toBe(30_000);
    expect(retryGaps(w)).toEqual(SECONDS.map(() => ALARM_MIN_DELAY_MS));
  });

  it('random at the top: floor plus the whole exponential ceiling', async () => {
    const w = world();
    w.random = () => 1;
    w.server.mode = 'down';
    await runOut(w);
    expect(retryGaps(w).map(Math.round)).toEqual(SECONDS.map((s) => ALARM_MIN_DELAY_MS + s * 1000));
  });

  it('a mid draw lands between the ends', async () => {
    const w = world();
    w.random = () => 0.5;
    w.server.mode = 'down';
    await runOut(w);
    expect(retryGaps(w)).toEqual(SECONDS.map((s) => ALARM_MIN_DELAY_MS + s * 500));
  });

  it('8 attempts then failed, wherever the draws land', async () => {
    for (const r of [0, 0.5, 1]) {
      const w = world();
      w.random = () => r;
      w.server.mode = 'down';
      const c = await runOut(w);
      expect(posts(w)).toHaveLength(8);
      expect(retryGaps(w)).toHaveLength(7);
      expect((await w.captures.get(c.id))?.state).toBe('failed');
      expect(w.alarms.pending()).toEqual([]);
    }
  });

  it('503 with Retry-After in seconds: the next attempt waits that long', async () => {
    const w = world();
    w.random = () => 0;
    w.server.mode = 503;
    w.server.retryAfter = '120';
    await runOut(w);
    expect(retryGaps(w)).toEqual(SECONDS.map(() => 120_000));
    expect(posts(w)).toHaveLength(8);
  });

  it('503 with Retry-After as an HTTP date: waits until that time', async () => {
    const w = world();
    w.random = () => 0;
    w.server.mode = 503;
    const c = await staged(w);
    w.server.retryAfter = new Date(w.clock.now() + 300_000).toUTCString();
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    expect(retryGaps(w)).toEqual([300_000]);
    // The date has passed by the next failure: the floor applies.
    await advance(w, 300_000);
    expect(retryGaps(w)).toEqual([300_000, ALARM_MIN_DELAY_MS]);
  });

  it('a Retry-After past an hour is held to an hour', async () => {
    const w = world();
    w.random = () => 0;
    w.server.mode = 503;
    w.server.retryAfter = '7200';
    const c = await staged(w);
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    expect(retryGaps(w)).toEqual([HOUR]);
    expect(w.events.map(({ e }) => e).filter((e) => e.type === 'job:delay-fallback')).toEqual([
      expect.objectContaining({ reason: 'clamped', jobClass: CAPTURE_SUBMIT, failures: 1 }),
    ]);
    await advance(w, HOUR - 1);
    expect(posts(w)).toHaveLength(1);
    await advance(w, 1);
    expect(posts(w)).toHaveLength(2);
  });

  it('a Retry-After under the alarm floor waits the floor', async () => {
    const w = world();
    w.random = () => 0;
    w.server.mode = 503;
    w.server.retryAfter = '0';
    const c = await staged(w);
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    expect(retryGaps(w)).toEqual([ALARM_MIN_DELAY_MS]);
  });

  it.each(['soon', '', '-5', '1.5', '120s'])('unreadable Retry-After %p: the jittered policy applies', async (value) => {
    const w = world();
    w.random = () => 1;
    w.server.mode = 503;
    w.server.retryAfter = value;
    await runOut(w);
    expect(retryGaps(w).map(Math.round)).toEqual(SECONDS.map((s) => ALARM_MIN_DELAY_MS + s * 1000));
    expect(w.events.some(({ e }) => e.type === 'job:delay-fallback')).toBe(false);
  });

  it('Retry-After on a 500 is not a wait request: the jittered policy applies', async () => {
    const w = world();
    w.random = () => 0;
    w.server.mode = 500;
    w.server.retryAfter = '120';
    await runOut(w);
    expect(retryGaps(w)).toEqual(SECONDS.map(() => ALARM_MIN_DELAY_MS));
  });

  it('429 stays a refusal: rejected at once, its Retry-After not waited on', async () => {
    const w = world();
    w.server.mode = 429;
    w.server.retryAfter = '7';
    const c = await runOut(w);
    expect(posts(w)).toHaveLength(1);
    expect(retryGaps(w)).toEqual([]);
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'rejected', error: 'slow down' });
  });
});

describe('capture submit', () => {
  it('server down then up: exactly one successful POST, state sent with the server job id', async () => {
    const w = world();
    w.server.mode = 'down';
    const c = await staged(w);
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    expect((await w.captures.get(c.id))?.state).toBe('queued');
    // Shown under the row in Recent: the design's words, not the transport's reason.
    expect((await w.captures.get(c.id))?.error).toBe('server unreachable');

    await advance(w, HOUR);
    w.server.mode = 'up';
    await advance(w, HOUR);
    await advance(w, HOUR);

    const ok = posts(w).at(-1)!;
    expect(posts(w)).toHaveLength(3);
    const done = await w.captures.get(c.id);
    expect(done).toMatchObject({ state: 'sent', jobId: 'job-3' });
    expect(done?.error).toBeUndefined();
    // Every attempt carried the same key.
    expect(new Set(posts(w).map((p) => p.body.idempotency_key))).toEqual(new Set([c.idempotencyKey]));
    expect(ok.path).toBe('/api/v1/capture/selection');
    expect(await w.jobs.queue.depth()).toBe(0);
  });

  it('a batch is prepared after it is counted and before it is queued; a refused batch is not prepared', async () => {
    const w = world();
    const a = await staged(w);
    const b = await staged(w, { ...SELECTION, sourceKey: 'k2', fingerprint: 'e'.repeat(64) });
    const seen: string[] = [];
    w.dailyLimit = 1;
    const refused = await w.jobs.submit([a.id, b.id], { prepare: async () => void seen.push('prepared') });
    expect(refused.ok).toBe(false);
    expect(seen).toEqual([]);
    w.dailyLimit = 500;
    const ok = await w.jobs.submit([a.id, b.id], {
      prepare: async (ids) => {
        seen.push(...ids);
        for (const id of ids) seen.push((await w.captures.get(id))!.state);
      },
    });
    expect(ok.ok).toBe(true);
    expect(seen).toEqual([a.id, b.id, 'pending', 'pending']);
    expect((await w.captures.get(a.id))?.state).not.toBe('pending');
  });

  it('5xx is retried like unreachable', async () => {
    const w = world();
    w.server.mode = 500;
    const c = await staged(w);
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    expect((await w.captures.get(c.id))?.error).toBe('boom');
    w.server.mode = 'up';
    await advance(w, HOUR);
    expect((await w.captures.get(c.id))?.state).toBe('sent');
    expect(posts(w)).toHaveLength(2);
  });

  it('eviction mid-backoff: still delivered by the next worker', async () => {
    const w = world();
    w.server.mode = 'down';
    const c = await staged(w);
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    expect(w.alarms.pending()).toHaveLength(1);

    const old = w.jobs;
    const worker = simulateEviction({
      evictables: [w.alarms],
      drain: async () => {
        w.respawn();
        await w.jobs.drain();
      },
    });
    w.server.mode = 'up';
    w.clock.advance(HOUR);
    await old.settled(); // the dead worker's alarm listener is gone: nothing ran
    expect(posts(w)).toHaveLength(1);

    await worker.wake();
    expect(posts(w)).toHaveLength(2);
    expect((await w.captures.get(c.id))?.state).toBe('sent');
  });

  it('8 failures: state failed, no 9th attempt', async () => {
    const w = world();
    w.server.mode = 'down';
    const c = await staged(w);
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    for (let i = 0; i < 20; i++) await advance(w, HOUR);
    expect(posts(w)).toHaveLength(8);
    const failed = await w.captures.get(c.id);
    expect(failed?.state).toBe('failed');
    expect(failed?.error).toBe('server unreachable');
    expect(w.alarms.pending()).toEqual([]);
  });

  it('retry after failed: a new round of 8 with the same key, then delivered', async () => {
    const w = world();
    w.server.mode = 'down';
    const c = await staged(w);
    await w.jobs.submit([c.id]);
    for (let i = 0; i < 10; i++) await advance(w, HOUR);
    expect((await w.captures.get(c.id))?.state).toBe('failed');

    await w.jobs.retry(c.id);
    await w.jobs.settled();
    expect(posts(w)).toHaveLength(9);
    for (let i = 0; i < 10; i++) await advance(w, HOUR);
    expect(posts(w)).toHaveLength(16);
    expect((await w.captures.get(c.id))?.state).toBe('failed');

    w.server.mode = 'up';
    await w.jobs.retry(c.id);
    await w.jobs.settled();
    expect(posts(w)).toHaveLength(17);
    expect((await w.captures.get(c.id))?.state).toBe('sent');
    expect(new Set(posts(w).map((p) => p.body.idempotency_key))).toEqual(new Set([c.idempotencyKey]));
    // The parked job was revived, not duplicated.
    expect(await w.jobs.queue.depth()).toBe(0);
  });

  it('retry after the server failed the job: resent once with the same key, sent again', async () => {
    const w = world();
    const c = await staged(w);
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    const sent = await w.captures.get(c.id);
    expect(sent?.state).toBe('sent');
    await w.captures.settleJob('http://h:1', sent!.jobId!, { status: 'failed', error: 'pipeline broke' });
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'failed', jobId: sent!.jobId });

    await w.jobs.retry(c.id);
    await w.jobs.settled();
    expect(posts(w)).toHaveLength(2);
    expect(posts(w).map((p) => p.body.idempotency_key)).toEqual([c.idempotencyKey, c.idempotencyKey]);
    const again = await w.captures.get(c.id);
    expect(again?.state).toBe('sent');
    expect(again?.error).toBeUndefined();
    expect(await w.jobs.queue.depth()).toBe(0);
  });

  it('401: state unauthorized and zero further attempts', async () => {
    const w = world();
    w.server.mode = 401;
    const c = await staged(w);
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    for (let i = 0; i < 10; i++) await advance(w, HOUR);
    expect(posts(w)).toHaveLength(1);
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'unauthorized', error: 'bad token' });
    expect(await w.jobs.queue.depth()).toBe(0);
  });

  it('requeueUnauthorized after a token change: delivered with the same key', async () => {
    const w = world();
    w.server.mode = 401;
    const a = await staged(w);
    const b = await staged(w, { ...SELECTION, sourceKey: 'other' }, 'other text');
    await w.jobs.submit([a.id]);
    await w.jobs.submit([b.id]);
    await w.jobs.settled();

    w.server.mode = 'up';
    w.server.token = 'new';
    await w.jobs.requeueUnauthorized();
    await w.jobs.settled();
    expect((await w.captures.get(a.id))?.state).toBe('sent');
    expect((await w.captures.get(b.id))?.state).toBe('sent');
    expect(posts(w).filter((p) => p.body.idempotency_key === a.idempotencyKey)).toHaveLength(2);
  });

  it('4xx: state rejected with the server message, no retry', async () => {
    const w = world();
    w.server.mode = 400;
    const c = await staged(w);
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    for (let i = 0; i < 5; i++) await advance(w, HOUR);
    expect(posts(w)).toHaveLength(1);
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'rejected', error: 'url is required' });

    w.server.mode = 'up';
    await w.jobs.retry(c.id);
    await w.jobs.settled();
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'sent' });
  });

  it('a re-run of an already sent capture posts nothing', async () => {
    const w = world();
    const c = await staged(w);
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    expect(posts(w)).toHaveLength(1);
    // At-least-once: the same job may run again (crash after the POST).
    await w.jobs.runtime.dispatch(new (w.jobs.Submit)({ captureId: c.id }));
    await w.jobs.drain();
    expect(posts(w)).toHaveLength(1);
  });

  it('a capture whose job never got enqueued is picked up on the next drain', async () => {
    const w = world();
    const c = await staged(w);
    await w.captures.transition(c.id, 'queued'); // worker died before dispatch
    await w.jobs.drain();
    await w.jobs.drain();
    expect(posts(w)).toHaveLength(1);
    expect((await w.captures.get(c.id))?.state).toBe('sent');
  });

  it('a queued capture whose job ran out while the worker died is marked failed on wake', async () => {
    const w = world();
    w.server.mode = 'down';
    const c = await staged(w);
    await w.jobs.submit([c.id]);
    for (let i = 0; i < 10; i++) await advance(w, HOUR);
    // Simulate losing the failed-state write: put the capture back to queued.
    const raw = (await w.captures.get(c.id))!;
    await w.adapter.set(`model:captures:${c.id}`, { ...raw, state: 'queued' });
    expect((await w.captures.get(c.id))?.state).toBe('queued');
    w.respawn();
    await w.jobs.drain();
    expect((await w.captures.get(c.id))?.state).toBe('failed');
    expect(posts(w)).toHaveLength(8);
  });

  it('missing body: failed without a request', async () => {
    const w = world();
    const c = await staged(w);
    await w.adapter.remove(`model:capturePayloads:${c.id}`);
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    expect(posts(w)).toHaveLength(0);
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'failed', error: 'capture body missing' });
  });

  it('a discarded capture is skipped', async () => {
    const w = world();
    w.server.mode = 'down';
    const c = await staged(w);
    await w.jobs.submit([c.id]);
    for (let i = 0; i < 10; i++) await advance(w, HOUR);
    await w.captures.discard(c.id);
    await w.jobs.drain();
    expect(posts(w)).toHaveLength(8);
  });

  it('note: stored through the inbox, state done with the object id', async () => {
    const w = world();
    const c = await staged(w, { ...SELECTION, kind: 'note', note: undefined, mentions: ['ctxt://entity/go'] }, 'a note');
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'done', objectId: 'obj-1' });
    expect(w.server.calls[0]).toEqual({
      path: '/api/v1/inbox',
      origin: 'http://h:1',
      body: {
        content: 'a note',
        source: 'https://example.com/a',
        hints: ['go'],
        mentions: ['ctxt://entity/go'],
        profile: 'work',
        idempotency_key: c.idempotencyKey,
      },
    });
  });

  it('selection: the stored mentions are sent', async () => {
    const w = world();
    const c = await staged(w, { ...SELECTION, mentions: ['@client.acme'] });
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    expect(w.server.calls[0]).toMatchObject({
      path: '/api/v1/capture/selection',
      body: { mentions: ['@client.acme'], hints: ['go'] },
    });
  });

  it('note retried after a 5xx: every attempt carries the same key', async () => {
    const w = world();
    w.server.mode = 500;
    const c = await staged(w, { ...SELECTION, kind: 'note' }, 'a note');
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    await advance(w, HOUR);
    w.server.mode = 'up';
    await advance(w, HOUR);
    const inbox = w.server.calls.filter((p) => p.path === '/api/v1/inbox');
    expect(inbox).toHaveLength(3);
    expect(new Set(inbox.map((p) => p.body.idempotency_key))).toEqual(new Set([c.idempotencyKey]));
    expect((await w.captures.get(c.id))?.state).toBe('done');
  });

  it('server changed since staging: not sent, held with reason server-changed', async () => {
    const w = world();
    const c = await staged(w);
    w.server.url = 'https://other.example';
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    for (let i = 0; i < 3; i++) await advance(w, HOUR);
    expect(w.server.calls).toHaveLength(0);
    expect(await w.captures.get(c.id)).toMatchObject({
      state: 'held',
      error: 'server-changed',
      serverOrigin: 'http://h:1',
    });
    expect(await w.jobs.queue.depth()).toBe(0);
  });

  it('server changed mid-backoff: the next attempt holds instead of sending', async () => {
    const w = world();
    w.server.mode = 'down';
    const c = await staged(w);
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    expect(posts(w)).toHaveLength(1);
    w.server.url = 'https://other.example';
    w.server.mode = 'up';
    for (let i = 0; i < 3; i++) await advance(w, HOUR);
    expect(posts(w)).toHaveLength(1);
    expect((await w.captures.get(c.id))?.state).toBe('held');
  });

  it('same origin, different path or trailing slash: still sent', async () => {
    const w = world();
    const c = await staged(w);
    w.server.url = 'http://h:1/';
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    expect((await w.captures.get(c.id))?.state).toBe('sent');
  });

  it('requeueUnauthorized after a server change: held, nothing sent to the new server', async () => {
    const w = world();
    w.server.mode = 401;
    const c = await staged(w);
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    w.server.mode = 'up';
    w.server.url = 'https://other.example';
    await w.jobs.requeueUnauthorized();
    await w.jobs.settled();
    expect(w.server.calls.filter((p) => p.origin === 'https://other.example')).toHaveLength(0);
    expect((await w.captures.get(c.id))?.state).toBe('held');
  });

  it('resend a held capture: sent once to the new server, same key', async () => {
    const w = world();
    const c = await staged(w);
    w.server.url = 'https://other.example';
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    expect((await w.captures.get(c.id))?.state).toBe('held');

    await w.jobs.resend(c.id, { serverUrl: 'https://other.example', fingerprint: c.fingerprint });
    await w.jobs.settled();
    expect(posts(w)).toHaveLength(1);
    expect(posts(w)[0]).toMatchObject({
      origin: 'https://other.example',
      body: { idempotency_key: c.idempotencyKey },
    });
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'sent', serverOrigin: 'https://other.example' });
  });

  it('submit from anything but pending throws', async () => {
    const w = world();
    const c = await staged(w);
    await w.jobs.submit([c.id]);
    await expect(w.jobs.submit([c.id])).rejects.toThrow(/invalid transition/);
  });
});

describe('daily capture limit', () => {
  const B = { ...SELECTION, url: 'https://example.com/b' };

  async function stagedN(w: World, n: number) {
    const out = [];
    for (let i = 0; i < n; i++) out.push(await staged(w, { ...SELECTION, url: `https://example.com/${i}` }));
    return out;
  }

  it('staging never counts; discarding never counts', async () => {
    const w = world();
    w.dailyLimit = 2;
    const cs = await stagedN(w, 5);
    expect(await w.limit.used('http://h:1')).toBe(0);
    await w.captures.discard(cs[0].id);
    await w.captures.discard(cs[1].id);
    expect(await w.limit.used('http://h:1')).toBe(0);
    await expect(w.jobs.submit([cs[2].id, cs[3].id])).resolves.toEqual({ ok: true });
    expect(await w.limit.used('http://h:1')).toBe(2);
  });

  it('a batch under the limit: every capture counted, then sent', async () => {
    const w = world();
    w.dailyLimit = 3;
    const cs = await stagedN(w, 3);
    await expect(w.jobs.submit(cs.map((c) => c.id))).resolves.toEqual({ ok: true });
    await w.jobs.settled();
    expect(await w.limit.used('http://h:1')).toBe(3);
    expect(posts(w)).toHaveLength(3);
  });

  it('a batch that would pass the limit is refused whole: nothing sent, all still pending', async () => {
    const w = world();
    w.dailyLimit = 3;
    const [first] = await stagedN(w, 1);
    await w.jobs.submit([first.id]);
    await w.jobs.settled();
    const cs = await stagedN(w, 3);
    const r = await w.jobs.submit(cs.map((c) => c.id));
    expect(r).toEqual({ ok: false, reason: 'daily-limit', origin: 'http://h:1', limit: 3, left: 2 });
    await w.jobs.settled();
    expect(posts(w)).toHaveLength(1);
    expect(await w.jobs.queue.depth()).toBe(0);
    for (const c of cs) expect((await w.captures.get(c.id))?.state).toBe('pending');
    expect(await w.limit.used('http://h:1')).toBe(1);
    await expect(w.jobs.submit(cs.slice(0, 2).map((c) => c.id))).resolves.toEqual({ ok: true });
  });

  it('options lower the limit, never raise it', async () => {
    const w = world();
    w.dailyLimit = 10_000;
    await w.limit.take({ 'http://h:1': 500 });
    const [c] = await stagedN(w, 1);
    await expect(w.jobs.submit([c.id])).resolves.toMatchObject({ ok: false, limit: 500, left: 0 });
  });

  it('every kind counts', async () => {
    const w = world();
    w.dailyLimit = 2;
    const sel = await staged(w);
    const note = await staged(w, { ...B, kind: 'note' });
    await expect(w.jobs.submit([sel.id, note.id])).resolves.toEqual({ ok: true });
    const page = await staged(w, { ...B, kind: 'page' });
    await expect(w.jobs.submit([page.id])).resolves.toMatchObject({ ok: false, left: 0 });
  });

  it('a capture not pending fails the batch before anything is counted', async () => {
    const w = world();
    const [a, b] = await stagedN(w, 2);
    await w.jobs.submit([a.id]);
    await expect(w.jobs.submit([a.id, b.id])).rejects.toThrow(/invalid transition/);
    expect(await w.limit.used('http://h:1')).toBe(1);
    expect((await w.captures.get(b.id))?.state).toBe('pending');
  });

  it('retries and requeue to the same server do not count again', async () => {
    const w = world();
    w.dailyLimit = 1;
    w.server.mode = 400;
    const c = await staged(w);
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    expect((await w.captures.get(c.id))?.state).toBe('rejected');
    w.server.mode = 401;
    await w.jobs.retry(c.id);
    await w.jobs.settled();
    expect((await w.captures.get(c.id))?.state).toBe('unauthorized');
    w.server.mode = 'up';
    await w.jobs.requeueUnauthorized();
    await w.jobs.settled();
    expect((await w.captures.get(c.id))?.state).toBe('sent');
    expect(await w.limit.used('http://h:1')).toBe(1);
  });

  it('retry of a capture the server failed counts one; with none left it is refused whole: still failed, nothing sent', async () => {
    const w = world();
    w.dailyLimit = 2;
    const c = await staged(w);
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    const jobId = (await w.captures.get(c.id))!.jobId!;
    await w.captures.settleJob('http://h:1', jobId, { status: 'failed', error: 'pipeline broke' });

    await expect(w.jobs.retry(c.id)).resolves.toEqual({ ok: true });
    await w.jobs.settled();
    expect(await w.limit.used('http://h:1')).toBe(2);
    expect(posts(w)).toHaveLength(2);
    const again = (await w.captures.get(c.id))!.jobId!;
    await w.captures.settleJob('http://h:1', again, { status: 'failed', error: 'pipeline broke' });

    const r = await w.jobs.retry(c.id);
    expect(r).toEqual({ ok: false, reason: 'daily-limit', origin: 'http://h:1', limit: 2, left: 0 });
    await w.jobs.settled();
    expect(posts(w)).toHaveLength(2);
    expect(await w.jobs.queue.depth()).toBe(0);
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'failed', error: 'pipeline broke' });
    expect(await w.limit.used('http://h:1')).toBe(2);
  });

  it('retry of a capture that never reached the server (out of attempts) is not counted', async () => {
    const w = world();
    w.dailyLimit = 1;
    // Out of attempts takes hours: stay on one local day.
    w.clock.set(new Date(2026, 11, 12, 0, 1).getTime());
    w.server.mode = 'down';
    const c = await staged(w);
    await w.jobs.submit([c.id]);
    for (let i = 0; i < 10; i++) await advance(w, HOUR);
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'failed' });
    expect((await w.captures.get(c.id))?.jobId).toBeUndefined();
    w.server.mode = 'up';
    await expect(w.jobs.retry(c.id)).resolves.toEqual({ ok: true });
    await w.jobs.settled();
    expect((await w.captures.get(c.id))?.state).toBe('sent');
    expect(await w.limit.used('http://h:1')).toBe(1);
  });

  it('resend after a server change counts against the new server', async () => {
    const w = world();
    const c = await staged(w);
    w.server.url = 'https://other.example';
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    expect((await w.captures.get(c.id))?.state).toBe('held');
    await expect(w.jobs.resend(c.id, { serverUrl: 'https://other.example', fingerprint: c.fingerprint })).resolves.toEqual({ ok: true });
    expect(await w.limit.used('https://other.example')).toBe(1);
  });

  it('resend above the new server limit is refused: still held, nothing sent', async () => {
    const w = world();
    w.dailyLimit = 1;
    const c = await staged(w);
    w.server.url = 'https://other.example';
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    await w.limit.take({ 'https://other.example': 1 });
    const r = await w.jobs.resend(c.id, { serverUrl: 'https://other.example', fingerprint: c.fingerprint });
    expect(r).toEqual({ ok: false, reason: 'daily-limit', origin: 'https://other.example', limit: 1, left: 0 });
    await w.jobs.settled();
    expect(posts(w)).toHaveLength(0);
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'held', serverOrigin: 'http://h:1' });
  });

  it('two retries at once of a capture the server failed: counted once, sent once; the second finds it sent', async () => {
    const w = world();
    const c = await staged(w);
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    const jobId = (await w.captures.get(c.id))!.jobId!;
    await w.captures.settleJob('http://h:1', jobId, { status: 'failed', error: 'pipeline broke' });

    const [a, b] = await Promise.allSettled([w.jobs.retry(c.id), w.jobs.retry(c.id)]);
    expect(a).toEqual({ status: 'fulfilled', value: { ok: true } });
    expect(b).toEqual({ status: 'fulfilled', value: { ok: true } });
    await w.jobs.settled();
    expect((await w.captures.get(c.id))?.state).toBe('sent');
    expect(await w.limit.used('http://h:1')).toBe(2);
    expect(posts(w)).toHaveLength(2);
  });

  it('two retries at once of a capture the server failed, server down: one try; the second refused as not sent yet', async () => {
    const w = world();
    const c = await staged(w);
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    const jobId = (await w.captures.get(c.id))!.jobId!;
    await w.captures.settleJob('http://h:1', jobId, { status: 'failed', error: 'pipeline broke' });
    w.server.mode = 'down';

    const [a, b] = await Promise.allSettled([w.jobs.retry(c.id), w.jobs.retry(c.id)]);
    expect(a).toEqual({ status: 'fulfilled', value: { ok: true } });
    expect(b).toMatchObject({ status: 'rejected', reason: expect.objectContaining({ kind: 'not-sent', message: NOT_DUE }) });
    await w.jobs.settled();
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'queued', error: UNREACHABLE });
    expect(await w.limit.used('http://h:1')).toBe(2);
    expect(posts(w)).toHaveLength(2);
  });

  it('two resends at once of a held capture: counted once, the second refused as no longer held', async () => {
    const w = world();
    const c = await staged(w);
    w.server.url = 'https://other.example';
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    const stamp = { serverUrl: 'https://other.example', fingerprint: c.fingerprint };
    const [a, b] = await Promise.allSettled([w.jobs.resend(c.id, stamp), w.jobs.resend(c.id, stamp)]);
    expect(a).toEqual({ status: 'fulfilled', value: { ok: true } });
    expect(b).toMatchObject({ status: 'rejected', reason: expect.objectContaining({ message: expect.stringMatching(/invalid transition/) }) });
    expect(await w.limit.used('https://other.example')).toBe(1);
  });

  it('two submits at once of the same capture: counted once', async () => {
    const w = world();
    const [c] = await stagedN(w, 1);
    const [a, b] = await Promise.allSettled([w.jobs.submit([c.id]), w.jobs.submit([c.id])]);
    expect(a).toEqual({ status: 'fulfilled', value: { ok: true } });
    expect(b.status).toBe('rejected');
    await w.jobs.settled();
    expect(await w.limit.used('http://h:1')).toBe(1);
    expect(posts(w)).toHaveLength(1);
  });

  it('discard while a retry runs: refused as in flight, the capture is sent', async () => {
    const w = world();
    const c = await staged(w);
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    const jobId = (await w.captures.get(c.id))!.jobId!;
    await w.captures.settleJob('http://h:1', jobId, { status: 'failed', error: 'pipeline broke' });

    const [r, d] = await Promise.allSettled([w.jobs.retry(c.id), w.captures.discard(c.id)]);
    expect(r).toEqual({ status: 'fulfilled', value: { ok: true } });
    expect(d).toMatchObject({ status: 'rejected', reason: expect.objectContaining({ message: expect.stringMatching(/in flight/) }) });
    await w.jobs.settled();
    expect((await w.captures.get(c.id))?.state).toBe('sent');
    expect(posts(w)).toHaveLength(2);
  });

  it('discard while a submit runs: refused as in flight, nothing counted twice, the capture is sent', async () => {
    const w = world();
    const [c] = await stagedN(w, 1);
    const [s, d] = await Promise.allSettled([w.jobs.submit([c.id]), w.captures.discard(c.id)]);
    expect(s).toEqual({ status: 'fulfilled', value: { ok: true } });
    expect(d).toMatchObject({ status: 'rejected', reason: expect.objectContaining({ message: expect.stringMatching(/in flight/) }) });
    await w.jobs.settled();
    expect((await w.captures.get(c.id))?.state).toBe('sent');
    expect(await w.limit.used('http://h:1')).toBe(1);
  });

  it('a discard queued first wins: the retry behind it finds nothing and counts nothing', async () => {
    const w = world();
    const c = await staged(w);
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    const jobId = (await w.captures.get(c.id))!.jobId!;
    await w.captures.settleJob('http://h:1', jobId, { status: 'failed', error: 'pipeline broke' });

    const [d, r] = await Promise.allSettled([w.captures.discard(c.id), w.jobs.retry(c.id)]);
    expect(d.status).toBe('fulfilled');
    expect(r).toMatchObject({ status: 'rejected', reason: expect.objectContaining({ message: expect.stringMatching(/not found/) }) });
    await w.jobs.settled();
    expect(await w.captures.get(c.id)).toBeNull();
    expect(await w.limit.used('http://h:1')).toBe(1);
    expect(posts(w)).toHaveLength(1);
  });

  it('the day key is the local day: a refused batch goes through after local midnight', async () => {
    const w = world();
    w.dailyLimit = 1;
    w.clock.set(new Date(2026, 11, 12, 23, 59).getTime());
    const [a, b] = await stagedN(w, 2);
    await w.jobs.submit([a.id]);
    await expect(w.jobs.submit([b.id])).resolves.toMatchObject({ ok: false, left: 0 });
    w.clock.set(new Date(2026, 11, 13, 0, 1).getTime());
    await expect(w.jobs.submit([b.id])).resolves.toEqual({ ok: true });
  });
});

describe('a queued capture: retry and discard', () => {
  /** A capture whose first try did not reach the server: queued, its next try waiting. */
  async function waiting(w: World, url = 'https://example.com/w') {
    const c = await staged(w, { ...SELECTION, url });
    w.server.mode = 'down';
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'queued', error: UNREACHABLE });
    w.server.mode = 'up';
    return c;
  }

  it('retry and discard of it at once while a drain sends another: both settle, the discard first wins', async () => {
    const w = world();
    const x = await waiting(w);
    // A drain holds the queue: it is sending another capture and the server has not answered.
    const open = hold(w);
    const y = await staged(w, { ...SELECTION, url: 'https://example.com/y' });
    await w.jobs.submit([y.id]);
    const sending = posts(w).length;
    while (posts(w).length === sending) await turn();

    const d = w.jobs.discard(x.id);
    const r = w.jobs.retry(x.id);
    for (let i = 0; i < 20; i++) await turn();
    open();

    const [dr, rr] = await within(Promise.allSettled([d, r]));
    expect(dr.status).toBe('fulfilled');
    expect(rr).toMatchObject({ status: 'rejected', reason: expect.objectContaining({ message: expect.stringMatching(/not found/) }) });
    expect(await w.captures.get(x.id)).toBeNull();
    await within(w.jobs.settled());
    expect((await w.captures.get(y.id))?.state).toBe('sent');
  });

  it('retry while its next try waits out the backoff: nothing sent, refused as not sent yet, every click', async () => {
    const w = world();
    const c = await waiting(w);
    const before = posts(w).length;
    for (let i = 0; i < 3; i++) {
      await expect(w.jobs.retry(c.id)).rejects.toMatchObject({ kind: 'not-sent', message: NOT_DUE });
    }
    expect(posts(w)).toHaveLength(before);
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'queued', error: UNREACHABLE });
  });

  it("retry under the server's Retry-After: nothing sent before it", async () => {
    const w = world();
    const c = await staged(w);
    w.server.mode = 503;
    w.server.retryAfter = '600';
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    w.server.mode = 'up';
    const before = posts(w).length;
    await advance(w, 300_000);
    await expect(w.jobs.retry(c.id)).rejects.toMatchObject({ kind: 'not-sent', message: NOT_DUE });
    expect(posts(w)).toHaveLength(before);
    expect((await w.captures.get(c.id))?.state).toBe('queued');
  });

  it('retry once its waiting try is due: run now through the queue, sent once', async () => {
    const w = world();
    const c = await waiting(w);
    // The browser deferred the alarm: the try is due and nothing has run it.
    w.unlisten();
    await advance(w, HOUR);
    const before = posts(w).length;
    await expect(w.jobs.retry(c.id)).resolves.toEqual({ ok: true });
    expect(posts(w)).toHaveLength(before + 1);
    expect((await w.captures.get(c.id))?.state).toBe('sent');
    expect(await w.jobs.queue.depth()).toBe(0);
  });

  it('retry of a due try that fails again: refused as not sent, still queued, the next try waits its backoff', async () => {
    const w = world();
    const c = await waiting(w);
    w.unlisten();
    await advance(w, HOUR);
    w.server.mode = 'down';
    const before = posts(w).length;
    await expect(w.jobs.retry(c.id)).rejects.toMatchObject({ kind: 'not-sent', message: TRY_FAILED });
    expect(posts(w)).toHaveLength(before + 1);
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'queued', error: UNREACHABLE });
    // The failed try counted as one of its attempts: the next waits.
    expect((await w.jobs.queue.all())[0]).toMatchObject({ state: 'pending', failures: 2 });
    await expect(w.jobs.retry(c.id)).rejects.toMatchObject({ kind: 'not-sent', message: NOT_DUE });
    expect(posts(w)).toHaveLength(before + 1);
  });

  it('retry of one staged for another server, once due: held, nothing sent', async () => {
    const w = world();
    const c = await waiting(w);
    w.unlisten();
    await advance(w, HOUR);
    w.server.url = 'https://other.example';
    const before = posts(w).length;
    await expect(w.jobs.retry(c.id)).resolves.toEqual({ ok: true });
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'held', serverOrigin: 'http://h:1' });
    expect(posts(w)).toHaveLength(before);
  });

  it('retry first, then discard, while a drain runs: both settle', async () => {
    const w = world();
    const x = await waiting(w);
    const open = hold(w);
    const y = await staged(w, { ...SELECTION, url: 'https://example.com/y' });
    await w.jobs.submit([y.id]);
    const sending = posts(w).length;
    while (posts(w).length === sending) await turn();

    const r = w.jobs.retry(x.id);
    const d = w.jobs.discard(x.id);
    for (let i = 0; i < 20; i++) await turn();
    open();

    const [rr, dr] = await within(Promise.allSettled([r, d]));
    expect(rr.status).not.toBe('pending');
    expect(dr.status).not.toBe('pending');
    await within(w.jobs.settled());
  });
});

const w0rules = (): OutboundRules => ({ domainAllow: [], domainDeny: [], redactPreset: 'default' as const, redactCustom: [] });

describe('outbound rules on every attempt', () => {
  const CUSTOM = 'Project Nightjar';
  const GH = 'ghp_' + 'b'.repeat(36);

  it.each([
    ['a denied host', { domainDeny: ['example.com'] }],
    ['the bare domain of a denied *. entry', { domainDeny: ['*.example.com'] }],
    ['a host off the allow list', { domainAllow: ['docs.test'] }],
    ['the bare domain of an allowed *. entry', { domainAllow: ['*.example.com'] }],
  ])('%s: rejected as capture off, nothing sent', async (_, rules) => {
    const w = world();
    Object.assign(w.server.rules, rules);
    const c = await staged(w);
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'rejected', error: CAPTURE_OFF });
    expect(w.server.calls).toEqual([]);
  });

  it('a list changed after queueing applies to the next attempt', async () => {
    const w = world();
    w.server.mode = 'down';
    const c = await staged(w);
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    w.server.rules.domainDeny = ['*.example.com'];
    await advance(w, HOUR);
    expect(posts(w)).toHaveLength(1);
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'rejected', error: CAPTURE_OFF });
  });

  it.each<[string, NewCapture, string]>([
    ['queued in the older one-selector shape', { ...SELECTION, kind: 'element' }, 'the element as markdown'],
    ['with a selector of page values', { ...SELECTION, kind: 'element', selectors: ['#user-jane'] }, elementBody(['text'])],
    ['with contents that do not match its selectors', { ...SELECTION, kind: 'element', selectors: ['main', 'p'] }, elementBody(['one'])],
  ])('an element capture %s: rejected once, in words, never retried or sent', async (_name, input, body) => {
    const w = world();
    const c = await staged(w, input, body);
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'rejected', error: ELEMENT_UNSENDABLE });
    expect(ELEMENT_UNSENDABLE).toBe('This element capture cannot be sent as it was kept, so nothing was saved. Pick the elements again.');
    await advance(w, HOUR);
    expect(w.server.calls).toEqual([]);
  });

  it.each([
    ['selection', { kind: 'selection' as const }, 'selection'],
    ['page', { kind: 'page' as const }, 'content'],
    ['element', { kind: 'element' as const, selectors: ['main'] }, 'elements.0.content'],
    ['note', { kind: 'note' as const }, 'content'],
  ])('%s: text fields redacted with the bundled rules and the exact text', async (_, kind, field) => {
    const w = world();
    w.server.rules.redactCustom = [CUSTOM];
    const c = await staged(
      w,
      { ...SELECTION, ...kind, title: `${CUSTOM} memo`, note: `token ${GH}`, hints: [CUSTOM], mentions: [] },
      kind.kind === 'element' ? elementBody([`text with ${CUSTOM} and 123-45-6789`]) : `text with ${CUSTOM} and 123-45-6789`,
    );
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    const { body } = w.server.calls[0];
    expect(field.split('.').reduce<unknown>((v, k) => (v as Record<string, unknown>)?.[k], body)).toBe(
      'text with [REDACTED] and [SSN_REDACTED]',
    );
    expect(body.hints).toEqual(['[REDACTED]']);
    expect(body[kind.kind === 'note' ? 'inbox_note' : 'note']).toBe('token [GITHUB_PAT_REDACTED]');
    if (kind.kind !== 'note') expect(body.title).toBe('[REDACTED] memo');
    expect(body[kind.kind === 'note' ? 'source' : 'url']).toBe('https://example.com/a');
    expect(JSON.stringify(w.server.calls)).not.toContain(CUSTOM);
    expect(JSON.stringify(w.server.calls)).not.toContain(GH);
  });

  it('a selection anchor never reaches the server, whatever it holds', async () => {
    const w = world();
    const anchor = { exact: `quote ${GH}`, prefix: `${CUSTOM} `, suffix: ' 123-45-6789' };
    w.server.rules.redactCustom = [CUSTOM];
    const c = await staged(w, { ...SELECTION, anchor }, `quote ${GH}`);
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    expect(w.server.calls).toHaveLength(1);
    const sent = JSON.stringify(w.server.calls[0].body);
    expect(w.server.calls[0].body).not.toHaveProperty('anchor');
    for (const k of ['exact', 'prefix', 'suffix']) expect(sent).not.toContain(`"${k}"`);
    expect(sent).not.toContain(CUSTOM);
  });

  it('anchor exact, prefix and suffix pass the outbound redaction once anchors are sent', () => {
    const anchor = { exact: `quote ${GH}`, prefix: `${CUSTOM} `, suffix: ' 123-45-6789' };
    const c = { ...SELECTION, anchor, id: 'c', idempotencyKey: 'k', state: 'queued' as const, createdAt: 1, updatedAt: 1 };
    const rules = { ...w0rules(), redactCustom: [CUSTOM] };
    const req = outboundCapture(c, 'quote', rules, { anchors: true });
    expect(req.body).toMatchObject({
      anchor: { exact: 'quote [GITHUB_PAT_REDACTED]', prefix: '[REDACTED] ', suffix: ' [SSN_REDACTED]' },
    });
    expect(c.anchor.prefix).toBe(`${CUSTOM} `);
  });

  it('redacts nothing when redaction is off', async () => {
    const w = world();
    Object.assign(w.server.rules, { redactPreset: 'off' as const, redactCustom: [CUSTOM] });
    const c = await staged(w, { ...SELECTION, title: CUSTOM }, `${CUSTOM} ${GH}`);
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    expect(w.server.calls[0].body).toMatchObject({ title: CUSTOM, selection: `${CUSTOM} ${GH}` });
  });

  it('keeps the exact text out of the stored error of a refused capture', async () => {
    const w = world();
    Object.assign(w.server.rules, { domainDeny: ['example.com'], redactCustom: [CUSTOM] });
    const c = await staged(w, { ...SELECTION, title: CUSTOM, note: CUSTOM }, CUSTOM);
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    expect((await w.captures.get(c.id))?.error).toBe(CAPTURE_OFF);
  });
});

const ANCHOR = { exact: 'the quote', prefix: 'before ', suffix: ' after' };

/** `captureRequest` for any kind: an element capture gets one selector and `body` as its one content. */
function requestOf(c: Capture, body: string, opts?: Parameters<typeof captureRequest>[2]) {
  return c.kind === 'element' ? captureRequest({ selectors: ['main'], ...c }, elementBody([body]), opts) : captureRequest(c, body, opts);
}

describe('captureRequest', () => {
  const base = {
    ...SELECTION,
    id: 'c',
    idempotencyKey: 'k',
    state: 'queued' as const,
    createdAt: 1,
    updatedAt: 1,
  };

  it('selection', () => {
    expect(captureRequest(base, 'text')).toEqual({
      method: 'captureSelection',
      body: {
        url: 'https://example.com/a',
        title: 'A',
        selection: 'text',
        hints: ['go'],
        note: 'why',
        profile: 'work',
        auth_state: 'unknown',
        source_key: base.sourceKey,
        idempotency_key: 'k',
        sitting_id: 'sit-1',
      },
    });
  });

  it('carries the sitting id on every capture kind; a capture outside a sitting sends none', () => {
    for (const kind of ['page', 'selection', 'element'] as const) {
      expect(requestOf({ ...base, kind }, 'x').body).toMatchObject({ sitting_id: 'sit-1' });
      expect(requestOf({ ...base, kind, sittingId: '' }, 'x').body).not.toHaveProperty('sitting_id');
    }
    // The inbox route has no such field.
    expect(requestOf({ ...base, kind: 'note' }, 'x').body).not.toHaveProperty('sitting_id');
  });

  it('page omits empty optional fields', () => {
    const { profile: _p, note: _n, ...rest } = base;
    expect(captureRequest({ ...rest, kind: 'page', hints: [], sittingId: '' }, '# md')).toEqual({
      method: 'capturePage',
      body: {
        url: 'https://example.com/a',
        title: 'A',
        content: '# md',
        auth_state: 'unknown',
        source_key: base.sourceKey,
        idempotency_key: 'k',
      },
    });
  });

  it('page, selection and element carry the mentions, as the inbox does', () => {
    const mentions = ['@client.acme', '@project.ctxt'];
    for (const [kind, method] of [
      ['page', 'capturePage'],
      ['selection', 'captureSelection'],
      ['element', 'captureElement'],
    ] as const) {
      expect(requestOf({ ...base, kind, mentions }, 'text')).toMatchObject({ method, body: { mentions } });
    }
  });

  it('sends no suggestions feedback by default: off until the data-collection grant can be read', () => {
    expect(SEND_SUGGESTIONS_FEEDBACK).toBe(false);
    const suggestionsFeedback = [{ value: 'go', kind: 'tag' as const, accepted: true }];
    for (const kind of ['page', 'selection', 'element', 'note'] as const) {
      expect(requestOf({ ...base, kind, suggestionsFeedback }, 'text').body).not.toHaveProperty('suggestions_feedback');
    }
  });

  it('switched on, page, selection and element carry the feedback; a note does not (the inbox takes none)', () => {
    const suggestionsFeedback = [{ value: 'go', kind: 'tag' as const, accepted: true }];
    const on = { suggestionsFeedback: true };
    for (const kind of ['page', 'selection', 'element'] as const) {
      expect(requestOf({ ...base, kind, suggestionsFeedback }, 'text', on).body).toMatchObject({
        suggestions_feedback: suggestionsFeedback,
      });
    }
    expect(requestOf({ ...base, kind: 'note', suggestionsFeedback }, 'text', on).body).not.toHaveProperty('suggestions_feedback');
    expect(requestOf({ ...base, kind: 'page', suggestionsFeedback: [] }, 'text', on).body).not.toHaveProperty('suggestions_feedback');
  });

  it('carries the pipeline the capture was staged with', () => {
    expect(captureRequest({ ...base, kind: 'page', pipeline: 'url.repo' }, '')).toMatchObject({
      method: 'capturePage',
      body: { pipeline: 'url.repo', content: '' },
    });
  });

  it('note carries no auth_state and no pipeline: the inbox takes neither', () => {
    const { body } = captureRequest({ ...base, kind: 'note', pipeline: 'x' }, 'body');
    expect(body).not.toHaveProperty('auth_state');
    expect(body).not.toHaveProperty('pipeline');
  });

  it('element: one element per selector with its content, in order, no top-level selector or content', () => {
    const { method, body } = captureRequest(
      { ...base, kind: 'element', selectors: ['main > table', 'figure', 'blockquote'] },
      elementBody(['| a |', 'chart', 'a quote']),
    );
    expect(method).toBe('captureElement');
    expect(body).toMatchObject({
      elements: [
        { selector: 'main > table', content: '| a |' },
        { selector: 'figure', content: 'chart' },
        { selector: 'blockquote', content: 'a quote' },
      ],
    });
    expect(body).not.toHaveProperty('selector');
    expect(body).not.toHaveProperty('content');
  });

  it.each([
    ['not a list', 'para text'],
    ['fewer contents than selectors', elementBody(['one'])],
    ['more contents than selectors', elementBody(['one', 'two', 'three'])],
    ['a content that is not text', JSON.stringify(['one', 2])],
  ])('element: a body with %s is an error, nothing built', (_name, body) => {
    expect(() => captureRequest({ ...base, kind: 'element', selectors: ['a', 'b'] }, body)).toThrow(ElementNotSendable);
  });

  it.each([['#user-jane'], ['main > p.account-jsmith'], ['p[data-token="x"]'], ['main > user-card']])(
    'element: a selector %j that is not tags and positions only is an error, nothing built',
    (selector) => {
      expect(() => captureRequest({ ...base, kind: 'element', selectors: [selector] }, elementBody(['x']))).toThrow(ElementNotSendable);
    },
  );

  it('anchors are held back: a selection with an anchor sends no anchor field', () => {
    expect(SEND_ANCHORS).toBe(false);
    const { body } = captureRequest({ ...base, anchor: ANCHOR }, 'text');
    expect(body).not.toHaveProperty('anchor');
    for (const k of ['exact', 'prefix', 'suffix']) expect(JSON.stringify(body)).not.toContain(`"${k}"`);
  });

  it('once anchors are sent, a selection carries them', () => {
    expect(captureRequest({ ...base, anchor: ANCHOR }, 'text', { anchors: true }).body).toMatchObject({ anchor: ANCHOR });
  });

  it('note carries the capture note as inbox_note and the idempotency key', () => {
    expect(captureRequest({ ...base, kind: 'note' }, 'body')).toMatchObject({
      method: 'inbox',
      body: { content: 'body', inbox_note: 'why', idempotency_key: 'k' },
    });
  });
});

describe('capture submit: attach_to', () => {
  it('a capture added to an earlier one sends attach_to; one without sends none', async () => {
    const w = world();
    const a = await staged(w, { ...SELECTION, attachTo: 'o9' });
    const b = await staged(w, { ...SELECTION, sourceKey: `${SELECTION.sourceKey}-b` }, 'other text');
    await w.jobs.submit([a.id, b.id]);
    await w.jobs.settled();
    const [first, second] = posts(w);
    expect(first.body.attach_to).toBe('o9');
    expect(second.body).not.toHaveProperty('attach_to');
  });

  it.each([
    ['the object is gone or not visible (404)', 'attach-gone' as const, (): string => ATTACH_NOT_FOUND],
    ['the object is a list (400)', 'attach-list' as const, (): string => ATTACH_LIST],
  ])('refused because %s: rejected with a clear message, no retry', async (_, mode, text) => {
    const w = world();
    w.server.mode = mode;
    const c = await staged(w, { ...SELECTION, attachTo: 'o9' });
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    await advance(w, HOUR);
    expect(posts(w)).toHaveLength(1);
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'rejected', error: text() });
  });

  it('copy, word for word', () => {
    expect(ATTACH_NOT_FOUND).toBe(
      'The capture you chose to add to is gone or not shared with you, so nothing was saved. Clip again as a new capture.',
    );
    expect(ATTACH_LIST).toBe('A list cannot take this capture, so nothing was saved. Clip again as a new capture.');
  });

  it('another 400 on a capture with attach_to keeps the server message', async () => {
    const w = world();
    w.server.mode = 400;
    const c = await staged(w, { ...SELECTION, attachTo: 'o9' });
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'rejected', error: 'url is required' });
  });
});

const ITEM: NewCapture = {
  kind: 'item',
  url: 'https://papers.example.com/search?q=otters',
  title: 'Tool use in sea otters',
  sourceKey: 'https://papers.example.com/p/1',
  fingerprint: 'e'.repeat(64),
  hints: ['go'],
  mentions: [],
  sittingId: 'sit-1',
  serverOrigin: 'http://h:1',
  profile: 'work',
  stance: 'lean-agree',
  fields: {
    title: 'Tool use in sea otters',
    link: 'https://papers.example.com/p/1',
    authors: 'A. Lutra',
    date: '2026-03-01',
    summary: 'Sea otters crack shellfish on rocks.',
  },
  listRef: {
    url: 'https://papers.example.com/search?q=otters',
    query: 'otters',
    pages: ['https://papers.example.com/search?q=otters'],
  },
};

describe('item captures', () => {
  it('posts POST /capture/item with the documented body: source, fields, list, key, sitting', async () => {
    const w = world();
    const c = await staged(w, ITEM, 'Tool use in sea otters A. Lutra');
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    expect(w.server.calls).toEqual([
      {
        origin: 'http://h:1',
        path: '/api/v1/capture/item',
        body: {
          content: 'Tool use in sea otters A. Lutra',
          source: 'https://papers.example.com/p/1',
          fields: ITEM.fields,
          list: ITEM.listRef,
          hints: ['go'],
          profile: 'work',
          stance: 'lean-agree',
          auth_state: 'unknown',
          idempotency_key: c.idempotencyKey,
          sitting_id: 'sit-1',
        },
      },
    ]);
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'sent', jobId: 'job-1' });
  });

  it('an item without a link sends no source: the server keys it on the list and its content', () => {
    const { fields: _, ...rest } = ITEM;
    const req = captureRequest({ ...rest, sourceKey: '', id: 'c', idempotencyKey: 'k', state: 'queued', createdAt: 1, updatedAt: 1 }, 'x');
    expect(req.method).toBe('captureItem');
    expect(req.body).not.toHaveProperty('source');
    expect(req.body).not.toHaveProperty('fields');
    expect(req.body).not.toHaveProperty('source_key');
    expect(req.body).not.toHaveProperty('url');
    expect(req.body).not.toHaveProperty('title');
  });

  it('an item already stored (200 with object_id) is done with that object, no job to poll', async () => {
    const w = world();
    w.server.mode = 'item-stored';
    const c = await staged(w, ITEM, 'x');
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'done', objectId: 'obj-item' });
    expect(posts(w)).toHaveLength(1);
  });

  it('each item counts against the daily limit; a batch past it is refused whole and stays pending', async () => {
    const w = world();
    w.dailyLimit = 2;
    const a = await staged(w, ITEM, 'a');
    const b = await staged(w, { ...ITEM, sourceKey: 'https://papers.example.com/p/2' }, 'b');
    const c = await staged(w, { ...ITEM, sourceKey: 'https://papers.example.com/p/3' }, 'c');
    await expect(w.jobs.submit([a.id, b.id, c.id])).resolves.toMatchObject({ ok: false, left: 2 });
    await w.jobs.settled();
    expect(w.server.calls).toEqual([]);
    for (const x of [a, b, c]) expect((await w.captures.get(x.id))?.state).toBe('pending');
    await expect(w.jobs.submit([a.id, b.id])).resolves.toEqual({ ok: true });
  });

  it('retry rules as for page captures: 5xx retried with the same key; a server-failed item counts again', async () => {
    const w = world();
    w.server.mode = 500;
    const c = await staged(w, ITEM, 'x');
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    w.server.mode = 'up';
    await advance(w, HOUR);
    const keys = posts(w).map((p) => p.body.idempotency_key);
    expect(new Set(keys)).toEqual(new Set([c.idempotencyKey]));
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'sent' });
    // The server failed the job: a retry replays the key and counts one.
    const jobId = (await w.captures.get(c.id))!.jobId!;
    await w.captures.settleJob('http://h:1', jobId, { status: 'failed', error: 'boom' });
    w.dailyLimit = 1;
    await expect(w.jobs.retry(c.id)).resolves.toMatchObject({ ok: false });
    expect((await w.captures.get(c.id))?.state).toBe('failed');
  });

  it('the domain lists apply to the list page; title, content and text fields are redacted, links are not', async () => {
    const w = world();
    const GH = 'ghp_' + 'c'.repeat(36);
    const c = await staged(
      w,
      { ...ITEM, title: GH, fields: { title: GH, authors: GH, date: GH, summary: GH, link: 'https://papers.example.com/p/1' } },
      `body ${GH}`,
    );
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    const body = w.server.calls[0].body as { content: string; fields: Record<string, string> };
    expect(JSON.stringify(body)).not.toContain(GH);
    expect(body.fields.link).toBe('https://papers.example.com/p/1');

    const d = world();
    d.server.rules.domainDeny = ['papers.example.com'];
    const x = await staged(d, ITEM, 'x');
    await d.jobs.submit([x.id]);
    await d.jobs.settled();
    expect(await d.captures.get(x.id)).toMatchObject({ state: 'rejected', error: CAPTURE_OFF });
    expect(d.server.calls).toEqual([]);
  });

  it.each([
    ['a denied link host', { domainDeny: ['elsewhere.test'] }],
    ['a link host off the allow list', { domainAllow: ['papers.example.com'] }],
    ['the bare link host of a denied *. entry', { domainDeny: ['*.elsewhere.test'] }],
  ])('the domain lists apply to the item link on every attempt: %s is rejected as capture off', async (_, rules) => {
    const w = world();
    Object.assign(w.server.rules, rules);
    const link = 'https://elsewhere.test/p/9';
    const c = await staged(w, { ...ITEM, sourceKey: link, fields: { ...ITEM.fields, link } }, 'x');
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'rejected', error: CAPTURE_OFF });
    expect(w.server.calls).toEqual([]);
  });

  it('the detected query is redacted like other text before it is sent', async () => {
    const w = world();
    const GH = 'ghp_' + 'd'.repeat(36);
    w.server.rules.redactCustom = ['Project Nightjar'];
    const c = await staged(w, { ...ITEM, listRef: { ...ITEM.listRef!, query: `${GH} Project Nightjar` } }, 'x');
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    const body = w.server.calls[0].body as { list: { query: string } };
    expect(body.list.query).toBe('[GITHUB_PAT_REDACTED] [REDACTED]');
    expect((await w.captures.get(c.id))!.listRef!.query).toBe(`${GH} Project Nightjar`);
  });
});

describe('element capture: the body the server decodes', () => {
  const { readFileSync } = require('node:fs') as { readFileSync(p: string, enc: 'utf8'): string };
  const { join } = require('node:path') as { join(...parts: string[]): string };
  // Checked by the server's strict decoder too (internal/service TestCaptureElement_ExtensionBody).
  const CONTRACT = JSON.parse(readFileSync(join(__dirname, '..', 'api', 'contract', 'capture-element.json'), 'utf8')) as Record<
    string,
    unknown
  >;
  const ELEMENT_CAPTURE = {
    kind: 'element' as const,
    url: 'https://example.com/report',
    title: 'Q3 report',
    selectors: ['main > table:nth-of-type(1)'],
    sourceKey: 'ext:example.com/report#el-0123456789abcdef',
    fingerprint: 'f'.repeat(64),
    hints: ['finance'],
    mentions: ['@client.acme'],
    note: 'why it matters',
    profile: 'work',
    stance: 'lean-agree' as const,
    pipeline: 'url.repo',
    suggestionsFeedback: [{ value: 'finance', kind: 'tag' as const, accepted: true }],
    attachTo: 'obj-1',
    sittingId: 'sit-1',
    serverOrigin: 'http://h:1',
    id: 'c',
    idempotencyKey: 'k-1',
    state: 'queued' as const,
    createdAt: 1,
    updatedAt: 1,
  };
  const TABLE = '| a | b |\n|---|---|\n| 1 | 2 |';

  it('every field an element capture can send, as the shared contract body', () => {
    expect(captureRequest(ELEMENT_CAPTURE, elementBody([TABLE]), { suggestionsFeedback: true })).toEqual({
      method: 'captureElement',
      body: CONTRACT,
    });
  });

  it('the redacted body keeps that shape, the element content redacted', () => {
    const rules = { ...w0rules(), redactCustom: ['Nightjar'] };
    const { body } = outboundCapture(ELEMENT_CAPTURE, elementBody([`${TABLE} Nightjar`]), rules);
    expect(body).toMatchObject({ elements: [{ selector: ELEMENT_CAPTURE.selectors[0], content: `${TABLE} [REDACTED]` }] });
    expect(Object.keys(body).sort()).toEqual(Object.keys(CONTRACT).filter((k) => k !== 'suggestions_feedback').sort());
  });

  it('Strict: a selector carrying personal data (an id, a class) never leaves: only tags and positions are sent', () => {
    const rules = { ...w0rules(), redactPreset: 'strict' as const };
    const selector = 'main > a#jane\\@example\\.com.ip-10\\.0\\.0\\.1:nth-of-type(2)';
    expect(() => outboundCapture({ ...ELEMENT_CAPTURE, selectors: [selector] }, elementBody([TABLE]), rules)).toThrow(ElementNotSendable);
  });

  it('Strict: a selector with no personal data leaves as built', () => {
    const rules = { ...w0rules(), redactPreset: 'strict' as const };
    const { body } = outboundCapture(ELEMENT_CAPTURE, elementBody([TABLE]), rules);
    expect(body).toMatchObject({ elements: [{ selector: ELEMENT_CAPTURE.selectors[0] }] });
  });

  it('a refusal naming the element (details.index, details.field) is rejected with the server message', async () => {
    const w = world();
    w.server.mode = 'element-refused';
    const c = await staged(w, { ...SELECTION, kind: 'element', selectors: ['main'] }, elementBody(['x']));
    await w.jobs.submit([c.id]);
    await w.jobs.settled();
    await advance(w, HOUR);
    expect(posts(w)).toHaveLength(1);
    expect(await w.captures.get(c.id)).toMatchObject({
      state: 'rejected',
      error: 'elements[0].content is 600000 bytes, the limit is 524288',
    });
  });
});
