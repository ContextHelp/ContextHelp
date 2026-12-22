/** @jest-environment node */
/**
 * What the Recent view asks the worker: the server's recent capture jobs,
 * retry, resend and discard. Real store, job runtime and API client; a
 * fake server.
 */
import { createFakeAlarms, createFakeClock, createMemoryStorageAdapter } from '@exo/testing';
import { createApiClient } from '../api/client';
import type { Job } from '../api/types';
import { createCaptureJobs } from '../jobs/registry';
import { createCaptureStore, type NewCapture } from '../models/captures';
import { seededCaptureCounter } from './testing/day-counter';
import { isLimitReached } from '../services/contracts';
import { CaptureWorker } from './capture';

const A = 'https://a.example.test';
const B = 'https://b.example.test';

const PAGE: NewCapture = {
  kind: 'page',
  url: 'https://example.com/a',
  title: 'A',
  sourceKey: 'https://example.com/a',
  fingerprint: 'f'.repeat(64),
  hints: [],
  mentions: [],
  sittingId: '',
  serverOrigin: A,
};

function job(id: string, extra: Partial<Job> = {}): Job {
  return {
    id,
    type: 'analyze',
    status: 'completed',
    pipeline: 'web.article',
    source: 'https://example.com/a',
    result_id: '',
    error: '',
    retry_count: 0,
    max_retries: 3,
    created_at: '2026-12-01T00:00:00Z',
    updated_at: '2026-12-01T00:00:00Z',
    ...extra,
  };
}

function world() {
  const clock = createFakeClock({ start: 1_000_000 });
  const adapter = createMemoryStorageAdapter();
  const server = { url: A, down: false, recent: [] as Job[], posts: [] as Array<{ origin: string; key: unknown }>, gets: [] as string[] };
  let n = 0;
  const fetchImpl = (async (url: string, init: RequestInit) => {
    if (server.down) throw new TypeError('Failed to fetch');
    const { origin, pathname } = new URL(url);
    const respond = (status: number, body: unknown) => {
      const text = JSON.stringify(body);
      return { status, ok: status < 300, text: async () => text } as Response;
    };
    if (init.method === 'POST') {
      server.posts.push({ origin, key: (JSON.parse(String(init.body)) as { idempotency_key?: unknown }).idempotency_key });
      return respond(202, { job_id: `job-${++n}` });
    }
    server.gets.push(`${origin}${pathname}`);
    return respond(200, { items: server.recent, total: server.recent.length });
  }) as unknown as typeof fetch;
  const connect = () => ({
    serverUrl: server.url,
    rules: { domainAllow: [], domainDeny: [], redactPreset: 'off' as const, redactCustom: [] },
    api: createApiClient({ baseUrl: server.url, token: 'tok', fetchImpl }),
  });
  const captures = createCaptureStore({ adapter, now: clock.now });
  let dailyLimit = 500;
  const jobs = createCaptureJobs({
    adapter,
    captures,
    limit: seededCaptureCounter({ adapter, now: clock.now, limit: () => dailyLimit }),
    connect,
    alarms: createFakeAlarms(clock),
    now: clock.now,
  });
  const worker = new CaptureWorker({
    captures,
    jobs,
    tabs: { ensure: async () => undefined },
    tabInfo: { get: async () => ({ url: 'https://example.com/a', incognito: false }) },
    content: { extract: async () => ({ kind: 'page', url: 'https://example.com/a', title: 'A', content: 'x' }), selection: async () => null, stopPick: async () => undefined },
    settings: async () => ({ serverUrl: server.url, profile: '', pipeline: '', rules: connect().rules }),
    server: async () => connect(),
    highlightStance: async () => null,
    stanceStyle: async () => 'swatch',
    isOwner: async () => true,
    now: clock.now,
  });
  return { server, clock, captures, jobs, worker, setLimit: (v: number) => (dailyLimit = v) };
}

async function sent(w: ReturnType<typeof world>, serverOrigin = A) {
  const c = await w.captures.stage({ ...PAGE, serverOrigin }, 'body');
  await w.captures.transition(c.id, 'queued');
  return w.captures.transition(c.id, 'sent', { jobId: 'job-7' });
}

describe('capture service: recent', () => {
  it("lists the configured server's recent capture jobs, trimmed to what the view shows", async () => {
    const w = world();
    w.server.recent = [
      job('j1', { result_id: 'o1', source: 'https://example.com/x' }),
      job('j2', { status: 'failed', error: 'boom', source: 'https://example.com/y' }),
    ];
    expect(await w.worker.recent()).toEqual([
      { jobId: 'j1', status: 'completed', url: 'https://example.com/x', objectId: 'o1', createdAt: '2026-12-01T00:00:00Z' },
      { jobId: 'j2', status: 'failed', url: 'https://example.com/y', error: 'boom', createdAt: '2026-12-01T00:00:00Z' },
    ]);
    expect(w.server.gets).toEqual([`${A}/api/v1/capture/recent`]);
  });

  it('settles a sent capture whose job the list shows finished', async () => {
    const w = world();
    const c = await sent(w);
    w.server.recent = [job('job-7', { result_id: 'o7' })];
    await w.worker.recent();
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'done', objectId: 'o7' });
  });

  it('a sent capture whose job the list shows cancelled is settled cancelled, not failed', async () => {
    const w = world();
    const c = await sent(w);
    w.server.recent = [job('job-7', { status: 'cancelled' })];
    await w.worker.recent();
    expect((await w.captures.get(c.id))?.state).toBe('cancelled');
  });

  it("leaves another server's capture alone when job ids collide", async () => {
    const w = world();
    const c = await sent(w, B);
    w.server.recent = [job('job-7', { status: 'failed' })];
    await w.worker.recent();
    expect((await w.captures.get(c.id))?.state).toBe('sent');
  });
});

describe('capture service: retry, resend, discard', () => {
  it('retry of a failed capture re-enqueues it with the same idempotency key', async () => {
    const w = world();
    const c = await sent(w);
    await w.captures.settleJob(A, 'job-7', { status: 'failed', error: 'boom' });
    await w.worker.retry(c.id);
    await w.jobs.settled();
    expect(w.server.posts).toEqual([{ origin: A, key: c.idempotencyKey }]);
    expect((await w.captures.get(c.id))?.state).toBe('sent');
  });

  it('resend sends a held capture to the server now configured, same key', async () => {
    const w = world();
    const c = await w.captures.stage({ ...PAGE, serverOrigin: B }, 'body');
    await w.captures.transition(c.id, 'queued');
    await w.captures.transition(c.id, 'held', { error: 'server-changed' });
    await w.worker.resend(c.id);
    await w.jobs.settled();
    expect(w.server.posts).toEqual([{ origin: A, key: c.idempotencyKey }]);
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'sent', serverOrigin: A });
  });

  it('resend past the daily limit is refused with LimitReached; the capture stays held', async () => {
    const w = world();
    w.setLimit(0);
    const c = await w.captures.stage({ ...PAGE, serverOrigin: B }, 'body');
    await w.captures.transition(c.id, 'queued');
    await w.captures.transition(c.id, 'held', { error: 'server-changed' });
    const err = await w.worker.resend(c.id).catch((e: unknown) => e);
    expect(isLimitReached(err)).toBe(true);
    expect((await w.captures.get(c.id))?.state).toBe('held');
    expect(w.server.posts).toEqual([]);
  });

  it('discard drops a held capture', async () => {
    const w = world();
    const c = await w.captures.stage(PAGE, 'body');
    await w.captures.transition(c.id, 'queued');
    await w.captures.transition(c.id, 'held', { error: 'server-changed' });
    await w.worker.discard(c.id);
    expect(await w.captures.get(c.id)).toBeNull();
  });

  it('retry of a queued capture before its next try is due is refused; nothing is sent, it stays queued', async () => {
    const w = world();
    w.server.down = true;
    await w.worker.submit([(await w.captures.stage(PAGE, 'body')).id]);
    await w.jobs.settled();
    const [c] = await w.captures.list();
    expect(c).toMatchObject({ state: 'queued', error: 'server unreachable' });
    w.server.down = false;
    await expect(w.worker.retry(c!.id)).rejects.toMatchObject({ kind: 'not-sent', tried: false });
    expect(w.server.posts).toEqual([]);
    expect((await w.captures.get(c!.id))?.state).toBe('queued');
  });

  it('retry of a queued capture once its try is due sends it, same key, and the waiting attempt sends nothing more', async () => {
    const w = world();
    w.server.down = true;
    await w.worker.submit([(await w.captures.stage(PAGE, 'body')).id]);
    await w.jobs.settled();
    const [c] = await w.captures.list();
    w.server.down = false;
    w.setLimit(1);
    w.clock.advance(3_600_000);
    await w.worker.retry(c!.id);
    expect(w.server.posts).toEqual([{ origin: A, key: c!.idempotencyKey }]);
    expect((await w.captures.get(c!.id))?.state).toBe('sent');
    w.clock.advance(3_600_000);
    await w.jobs.drain();
    expect(w.server.posts).toHaveLength(1);
  });

  it('retry of a due queued capture with the server still unreachable says the try failed; it stays queued, nothing counted', async () => {
    const w = world();
    w.server.down = true;
    await w.worker.submit([(await w.captures.stage(PAGE, 'body')).id]);
    await w.jobs.settled();
    const [c] = await w.captures.list();
    w.setLimit(1);
    w.clock.advance(3_600_000);
    await expect(w.worker.retry(c!.id)).rejects.toMatchObject({ kind: 'not-sent', tried: true });
    expect(await w.captures.get(c!.id)).toMatchObject({ state: 'queued', error: 'server unreachable' });
    w.server.down = false;
    w.clock.advance(3_600_000);
    await w.jobs.drain();
    expect(w.server.posts).toEqual([{ origin: A, key: c!.idempotencyKey }]);
  });

  it('retry of a due queued capture staged for another server holds it for review; nothing is sent', async () => {
    const w = world();
    w.server.down = true;
    await w.worker.submit([(await w.captures.stage(PAGE, 'body')).id]);
    await w.jobs.settled();
    const [c] = await w.captures.list();
    w.server.down = false;
    w.server.url = B;
    w.clock.advance(3_600_000);
    await w.worker.retry(c!.id);
    expect(await w.captures.get(c!.id)).toMatchObject({ state: 'held', error: 'server-changed', serverOrigin: A });
    expect(w.server.posts).toEqual([]);
  });

  it('retry of a capture held for review is refused; it stays held and nothing is sent', async () => {
    const w = world();
    const c = await w.captures.stage({ ...PAGE, serverOrigin: B }, 'body');
    await w.captures.transition(c.id, 'queued');
    await w.captures.transition(c.id, 'held', { error: 'server-changed' });
    await expect(w.worker.retry(c.id)).rejects.toThrow();
    await w.jobs.settled();
    expect((await w.captures.get(c.id))?.state).toBe('held');
    expect(w.server.posts).toEqual([]);
  });

  it('discard drops a queued capture; its waiting attempt sends nothing', async () => {
    const w = world();
    w.server.down = true;
    await w.worker.submit([(await w.captures.stage(PAGE, 'body')).id]);
    await w.jobs.settled();
    const [c] = await w.captures.list();
    await w.worker.discard(c!.id);
    expect(await w.captures.get(c!.id)).toBeNull();
    w.server.down = false;
    w.clock.advance(3_600_000);
    await w.jobs.drain();
    expect(w.server.posts).toEqual([]);
  });

  it('discard of a sent capture is still refused', async () => {
    const w = world();
    const c = await sent(w);
    await expect(w.worker.discard(c.id)).rejects.toThrow(/in flight/);
    expect((await w.captures.get(c.id))?.state).toBe('sent');
  });

  it('pages cannot report job outcomes: the served capture service has no such method', () => {
    const w = world();
    const methods = Object.getOwnPropertyNames(Object.getPrototypeOf(w.worker));
    expect(methods.filter((m) => /job|settle|apply/i.test(m))).toEqual([]);
  });
});
