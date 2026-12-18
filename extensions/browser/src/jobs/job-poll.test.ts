/** @jest-environment node */

import { scheduleAlarmName } from '@exo/jobs';
import { createFakeAlarms, createFakeClock, createMemoryStorageAdapter, type FakeClock } from '@exo/testing';
import { createApiClient } from '../api/client';
import type { JobStatus } from '../api/types';
import { createCaptureStore, type CaptureStore, type NewCapture } from '../models/captures';
import { seededCaptureCounter } from '../worker/testing/day-counter';
import { CAPTURE_POLL, POLL_MINUTES, pollSentCaptures } from './job-poll';
import { createCaptureJobs, type CaptureJobs } from './registry';

const SERVER = 'https://ctxt.example.test';

/** A ctxt server: takes captures (202 + job id) and answers job status from `jobs`. */
function fakeServer() {
  const jobs = new Map<string, { status: JobStatus; result_id?: string; error?: string }>();
  const calls: string[] = [];
  const server = { url: SERVER, down: false, jobs, calls };
  let n = 0;
  const respond = (status: number, body: unknown) => {
    const text = JSON.stringify(body);
    return { status, ok: status >= 200 && status < 300, text: async () => text } as Response;
  };
  const fetchImpl = async (url: string, init: RequestInit) => {
    const { pathname, origin } = new URL(url);
    calls.push(`${init.method} ${origin}${pathname}`);
    if (server.down) throw new TypeError('Failed to fetch');
    if (init.method === 'POST') {
      const id = `job-${++n}`;
      jobs.set(id, { status: 'pending' });
      return respond(202, { job_id: id });
    }
    const id = decodeURIComponent(pathname.split('/').pop() ?? '');
    const j = jobs.get(id);
    if (!j) return respond(404, { error: { code: 'not_found', message: 'no job' } });
    return respond(200, { id, type: 'analyze', pipeline: '', source: '', result_id: '', error: '', retry_count: 0, max_retries: 3, created_at: '', updated_at: '', ...j });
  };
  const connect = () => ({
    serverUrl: server.url,
    rules: { domainAllow: [], domainDeny: [], redactPreset: 'off' as const, redactCustom: [] },
    api: createApiClient({ baseUrl: server.url, token: 'tok', fetchImpl: fetchImpl as unknown as typeof fetch }),
  });
  return { server, connect };
}

/** Exo's fake alarms plus recurring ones: `tick()` fires every alarm created with a period. */
function alarmsWithPeriods(clock: FakeClock) {
  const base = createFakeAlarms(clock);
  const periodic = new Map<string, number>();
  const listeners = new Set<(a: { name: string; scheduledTime: number }) => void>();
  return {
    create(name: string, info: { when?: number; periodInMinutes?: number }) {
      if (info.periodInMinutes !== undefined) periodic.set(name, info.periodInMinutes);
      else base.create(name, info);
    },
    clear(name: string) {
      return periodic.delete(name) || base.clear(name);
    },
    onAlarm: {
      addListener(fn: (a: { name: string; scheduledTime: number }) => void) {
        listeners.add(fn);
        base.onAlarm.addListener(fn);
      },
      removeListener(fn: (a: { name: string; scheduledTime: number }) => void) {
        listeners.delete(fn);
        base.onAlarm.removeListener(fn);
      },
    },
    periodic,
    tick() {
      clock.advance(60_000);
      for (const name of periodic.keys()) for (const fn of listeners) fn({ name, scheduledTime: clock.now() });
    },
  };
}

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

const POLL_ALARM = scheduleAlarmName(CAPTURE_POLL);

interface World {
  clock: FakeClock;
  alarms: ReturnType<typeof alarmsWithPeriods>;
  captures: CaptureStore;
  jobs: CaptureJobs;
  server: ReturnType<typeof fakeServer>['server'];
  connect: ReturnType<typeof fakeServer>['connect'];
  pages: number;
}

function world(): World {
  const clock = createFakeClock({ start: 1_000_000 });
  const adapter = createMemoryStorageAdapter();
  const { server, connect } = fakeServer();
  const w = { clock, server, connect, pages: 0 } as World;
  w.alarms = alarmsWithPeriods(clock);
  w.captures = createCaptureStore({ adapter, now: clock.now });
  w.jobs = createCaptureJobs({
    adapter,
    captures: w.captures,
    limit: seededCaptureCounter({ adapter, now: clock.now }),
    connect,
    alarms: w.alarms,
    now: clock.now,
    pagesConnected: () => w.pages,
  });
  w.jobs.listen();
  return w;
}

/** Stage and submit a capture; the server answers 202, so it ends `sent`. */
async function sent(w: World, input: NewCapture = PAGE) {
  const c = await w.captures.stage(input, 'body');
  await w.jobs.submit([c.id]);
  await w.jobs.settled();
  return (await w.captures.get(c.id))!;
}

async function settle(w: World) {
  for (let i = 0; i < 5; i++) {
    await w.jobs.settled();
    await new Promise((r) => setTimeout(r, 0));
  }
}

const jobGets = (w: World) => w.server.calls.filter((c) => c.startsWith('GET ') && c.includes('/api/v1/jobs/'));

describe('capture.poll', () => {
  it('is named capture.poll and runs every minute', () => {
    expect(CAPTURE_POLL).toBe('capture.poll');
    expect(POLL_MINUTES).toBe(1);
  });

  it('starts once a capture is sent and no page is connected', async () => {
    const w = world();
    const c = await sent(w);
    expect(c.state).toBe('sent');
    await settle(w);
    expect(w.alarms.periodic.get(POLL_ALARM)).toBe(POLL_MINUTES);
  });

  it('a tick polls the job and settles the capture: done with the object, then the poll stops', async () => {
    const w = world();
    const c = await sent(w);
    await settle(w);
    w.server.jobs.set(c.jobId!, { status: 'completed', result_id: 'obj-9' });
    w.alarms.tick();
    await settle(w);
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'done', objectId: 'obj-9' });
    expect(jobGets(w)).toEqual([`GET ${SERVER}/api/v1/jobs/${c.jobId}`]);
    expect(w.alarms.periodic.has(POLL_ALARM)).toBe(false);
  });

  it('a failed job fails the capture with the reason', async () => {
    const w = world();
    const c = await sent(w);
    await settle(w);
    w.server.jobs.set(c.jobId!, { status: 'failed', error: 'pipeline broke' });
    w.alarms.tick();
    await settle(w);
    expect(await w.captures.get(c.id)).toMatchObject({ state: 'failed', error: 'pipeline broke' });
  });

  it('a cancelled job settles the capture cancelled, not failed', async () => {
    const w = world();
    const c = await sent(w);
    await settle(w);
    w.server.jobs.set(c.jobId!, { status: 'cancelled' });
    w.alarms.tick();
    await settle(w);
    expect((await w.captures.get(c.id))?.state).toBe('cancelled');
  });

  it('keeps polling while the job runs, and while the server is down', async () => {
    const w = world();
    const c = await sent(w);
    await settle(w);
    w.server.jobs.set(c.jobId!, { status: 'running' });
    w.alarms.tick();
    await settle(w);
    w.server.down = true;
    w.alarms.tick();
    await settle(w);
    expect((await w.captures.get(c.id))?.state).toBe('sent');
    expect(w.alarms.periodic.has(POLL_ALARM)).toBe(true);
  });

  it('does not run while a page is connected; the stream has the live events then', async () => {
    const w = world();
    w.pages = 1;
    const c = await sent(w);
    await settle(w);
    expect(w.alarms.periodic.has(POLL_ALARM)).toBe(false);
    w.server.jobs.set(c.jobId!, { status: 'completed' });
    expect(await pollSentCaptures({ captures: w.captures, connect: w.connect, pagesConnected: () => w.pages })).toBe(0);
    expect(jobGets(w)).toEqual([]);
  });

  it('stops when a page connects and starts again when the last one leaves', async () => {
    const w = world();
    const c = await sent(w);
    await settle(w);
    w.pages = 1;
    await w.jobs.syncPoll();
    expect(w.alarms.periodic.has(POLL_ALARM)).toBe(false);
    w.pages = 0;
    await w.jobs.syncPoll();
    expect(w.alarms.periodic.has(POLL_ALARM)).toBe(true);
    expect((await w.captures.get(c.id))?.state).toBe('sent');
  });

  it('a tick that fires while a page is connected makes no request', async () => {
    const w = world();
    const c = await sent(w);
    await settle(w);
    w.server.jobs.set(c.jobId!, { status: 'completed' });
    w.pages = 1;
    w.alarms.tick();
    await settle(w);
    expect(jobGets(w)).toEqual([]);
    expect((await w.captures.get(c.id))?.state).toBe('sent');
  });

  it('does not start with no sent captures', async () => {
    const w = world();
    await w.captures.stage(PAGE, 'body');
    await w.jobs.syncPoll();
    expect(w.alarms.periodic.has(POLL_ALARM)).toBe(false);
  });

  it("never polls another server's captures, and they do not keep the poll alive", async () => {
    const w = world();
    const c = await sent(w);
    await settle(w);
    w.server.url = 'https://other.example.test';
    w.alarms.tick();
    await settle(w);
    expect(jobGets(w)).toEqual([]);
    expect((await w.captures.get(c.id))?.state).toBe('sent');
    expect(w.alarms.periodic.has(POLL_ALARM)).toBe(false);
  });
});
