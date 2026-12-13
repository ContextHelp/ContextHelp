/** @jest-environment node */

import { MAX_EVENT_CHARS, MAX_LINE_CHARS, createSseParser, eventKind, openEvents, type ServerEvent } from './sse';

declare const require: (id: string) => unknown;
const { TextEncoder: NodeTextEncoder } = require('node:util') as { TextEncoder: typeof TextEncoder };
const encode = (s: string) => new NodeTextEncoder().encode(s);

describe('createSseParser', () => {
  it('reads a fixture stream: heartbeats, two events, a split chunk, an oversize line', () => {
    const p = createSseParser({ maxLine: 64, maxEvent: 256 });
    const out = [
      ...p.push(': heartbeat\n\n'),
      ...p.push('id: 1\ndata: {"type":"ctxt.runtime.job.completed","id":"e1"}\n\n'),
      ...p.push(': heartbeat\n\nid: 2\nda'),
      ...p.push('ta: {"type":"ctxt.runtime.job.fa'),
      ...p.push('iled","id":"e2"}\r\n\r\n'),
      ...p.push(`data: ${'x'.repeat(40)}`),
      ...p.push(`${'x'.repeat(40)}\n\n`),
      ...p.push('data: {"type":"object.updated","id":"e3"}\n\n'),
    ];
    expect(out).toEqual([
      { id: '1', data: '{"type":"ctxt.runtime.job.completed","id":"e1"}' },
      { id: '2', data: '{"type":"ctxt.runtime.job.failed","id":"e2"}' },
      { id: undefined, data: '{"type":"object.updated","id":"e3"}' },
    ]);
  });

  it('a CRLF split across chunks ends one line, not two', () => {
    const p = createSseParser();
    expect(p.push('data: a\r')).toEqual([]);
    expect(p.push('\ndata: b\r')).toEqual([]);
    expect(p.push('\n\r\n')).toEqual([{ id: undefined, data: 'a\nb' }]);
  });

  it('drops the whole event an oversize line belongs to, and resumes after it', () => {
    const p = createSseParser({ maxLine: 16, maxEvent: 256 });
    expect(p.push('data: a\ndata: ' + 'y'.repeat(30) + '\ndata: b\n\ndata: ok\n\n')).toEqual([
      { id: undefined, data: 'ok' },
    ]);
  });

  it('drops an event whose data passes the event bound', () => {
    const p = createSseParser({ maxLine: 64, maxEvent: 20 });
    expect(p.push('data: 0123456789\ndata: 0123456789\ndata: x\n\ndata: ok\n\n')).toEqual([
      { id: undefined, data: 'ok' },
    ]);
  });

  it('holds at most one line of unterminated input', () => {
    const p = createSseParser({ maxLine: 16, maxEvent: 256 });
    for (let i = 0; i < 100; i++) expect(p.push('z'.repeat(10))).toEqual([]);
    expect(p.push('\n\ndata: ok\n\n')).toEqual([{ id: undefined, data: 'ok' }]);
  });

  it('defaults bound lines and events', () => {
    expect(MAX_LINE_CHARS).toBeGreaterThan(0);
    expect(MAX_EVENT_CHARS).toBeGreaterThanOrEqual(MAX_LINE_CHARS);
  });
});

describe('eventKind', () => {
  it.each([
    ['ctxt.runtime.job.completed', 'job.completed'],
    ['ctxt.runtime.job.failed', 'job.failed'],
    ['ctxt.runtime.object.ingested', 'object.ingested'],
    ['ctxt.runtime.object.updated', 'object.updated'],
    ['object.updated', 'object.updated'],
  ])('%s -> %s', (type, kind) => {
    expect(eventKind(type)).toBe(kind);
  });

  it.each(['ctxt.runtime.object.deleted', 'ctxt.runtime.xjob.completed', 'job.completed.later', ''])(
    'ignores %j',
    (type) => {
      expect(eventKind(type)).toBeNull();
    },
  );
});

/** A controllable streamed response: push chunks, then end it. */
function stream(status = 200) {
  const queue: Array<Uint8Array | null> = [];
  let wake: (() => void) | null = null;
  const body = {
    getReader: () => ({
      async read(): Promise<{ done: boolean; value?: Uint8Array }> {
        while (queue.length === 0) await new Promise<void>((r) => (wake = r));
        const v = queue.shift()!;
        return v === null ? { done: true } : { done: false, value: v };
      },
      cancel: async () => undefined,
    }),
  };
  const put = (v: Uint8Array | null) => {
    queue.push(v);
    wake?.();
    wake = null;
  };
  return {
    response: { status, ok: status >= 200 && status < 300, body } as unknown as Response,
    send: (s: string) => put(encode(s)),
    end: () => put(null),
  };
}

const flush = () => new Promise((r) => setTimeout(r, 0));
const event = (id: number, type: string, data: unknown = {}) =>
  `id: ${id}\ndata: ${JSON.stringify({ id: `e${id}`, source: 's', specversion: '1.0', type, data })}\n\n`;

describe('openEvents', () => {
  function setup(statuses: number[] = []) {
    const streams: Array<ReturnType<typeof stream>> = [];
    const requests: Array<{ url: string; init: RequestInit }> = [];
    const delays: number[] = [];
    const timers: Array<() => void> = [];
    const got: ServerEvent[] = [];
    let resyncs = 0;
    const fetchImpl = (async (url: string, init: RequestInit) => {
      requests.push({ url, init });
      const s = stream(statuses[streams.length] ?? 200);
      streams.push(s);
      return s.response;
    }) as unknown as typeof fetch;
    const start = () =>
      openEvents({
        baseUrl: 'https://ctxt.example.test/',
        token: 'tok',
        fetchImpl,
        onEvent: (e) => got.push(e),
        onResync: () => void resyncs++,
        schedule: (fn, ms) => {
          delays.push(ms);
          timers.push(fn);
          return () => timers.splice(timers.indexOf(fn), 1);
        },
      });
    return { start, streams, requests, delays, timers, got, resyncs: () => resyncs };
  }

  it('reads the configured server with the bearer header, no cookies, no token in the URL', async () => {
    const s = setup();
    s.start();
    await flush();
    const { url, init } = s.requests[0];
    expect(url).toBe('https://ctxt.example.test/api/v1/events');
    expect(url).not.toContain('tok');
    expect((init.headers as Record<string, string>).Authorization).toBe('Bearer tok');
    expect(init.credentials).toBe('omit');
  });

  it('delivers the CloudEvents it parses, heartbeats and malformed data skipped', async () => {
    const s = setup();
    s.start();
    await flush();
    s.streams[0].send(': hb\n\n');
    s.streams[0].send(event(1, 'ctxt.runtime.job.completed', { job_id: 'j1' }));
    s.streams[0].send('data: not json\n\n');
    s.streams[0].send(event(2, 'ctxt.runtime.object.updated').slice(0, 20));
    s.streams[0].send(event(2, 'ctxt.runtime.object.updated').slice(20));
    await flush();
    expect(s.got).toEqual([
      expect.objectContaining({ id: 'e1', type: 'ctxt.runtime.job.completed', data: { job_id: 'j1' } }),
      expect.objectContaining({ id: 'e2', type: 'ctxt.runtime.object.updated' }),
    ]);
  });

  it('reconnects with backoff from 1 s doubling to 30 s, resuming after the last id', async () => {
    const s = setup([200, 500, 500, 500, 500, 500, 500, 200]);
    s.start();
    await flush();
    s.streams[0].send(event(41, 'ctxt.runtime.job.completed'));
    s.streams[0].end();
    await flush();
    for (let i = 0; i < 7; i++) {
      s.timers.shift()!();
      await flush();
    }
    expect(s.delays).toEqual([1000, 2000, 4000, 8000, 16000, 30000, 30000]);
    const last = s.requests.at(-1)!.init.headers as Record<string, string>;
    expect(last['Last-Event-ID']).toBe('41');
  });

  it('backoff starts over once a stream opens', async () => {
    const s = setup([500, 200, 200]);
    s.start();
    await flush();
    s.timers.shift()!();
    await flush();
    s.streams[1].end();
    await flush();
    expect(s.delays).toEqual([1000, 1000]);
  });

  it('stops on 401 without retrying', async () => {
    const s = setup([401]);
    const stream = s.start();
    await flush();
    expect(stream.status()).toBe('unauthorized');
    expect(s.timers).toHaveLength(0);
  });

  const lastIdOf = (r: { init: RequestInit }) => (r.init.headers as Record<string, string>)['Last-Event-ID'];

  /** One event (id 41), then a drop: the next request resumes after 41 and gets `status`. */
  async function refusedResume(status: number) {
    const s = setup([200, status, 200]);
    const stream = s.start();
    await flush();
    s.streams[0].send(event(41, 'ctxt.runtime.job.completed'));
    s.streams[0].end();
    await flush();
    s.timers.shift()!();
    await flush();
    expect(lastIdOf(s.requests[1])).toBe('41');
    return { s, stream };
  }

  it.each([
    [410, 'EVENT_ID_EXPIRED'],
    [400, 'INVALID_EVENT_ID'],
  ])('a resume refused with %i %s clears the last id, signals a resync, reconnects without an id', async (status) => {
    const { s, stream } = await refusedResume(status);
    expect(s.resyncs()).toBe(1);
    expect(stream.status()).toBe('retrying');
    expect(s.delays).toEqual([1000, 0]);
    s.timers.shift()!();
    await flush();
    expect(s.requests).toHaveLength(3);
    expect(lastIdOf(s.requests[2])).toBeUndefined();
    expect(stream.status()).toBe('open');
  });

  it('a 410 or 400 to a request that sent no id keeps the backoff and signals no resync', async () => {
    const s = setup([410, 400]);
    s.start();
    await flush();
    s.timers.shift()!();
    await flush();
    expect(s.delays).toEqual([1000, 2000]);
    expect(s.resyncs()).toBe(0);
  });

  it.each([404, 409, 429])('other 4xx (%i) keep the backoff and the last id, no resync', async (status) => {
    const { s } = await refusedResume(status);
    expect(s.resyncs()).toBe(0);
    expect(s.delays).toEqual([1000, 2000]);
    s.timers.shift()!();
    await flush();
    expect(lastIdOf(s.requests[2])).toBe('41');
  });

  it.each([401, 403])('a resume refused with %i stops without retrying or resyncing', async (status) => {
    const { s, stream } = await refusedResume(status);
    expect(stream.status()).toBe('unauthorized');
    expect(s.timers).toHaveLength(0);
    expect(s.resyncs()).toBe(0);
  });

  it('close() aborts the request and cancels a pending reconnect', async () => {
    const s = setup([500]);
    const stream = s.start();
    await flush();
    expect(s.timers).toHaveLength(1);
    stream.close();
    expect(s.timers).toHaveLength(0);
    expect((s.requests[0].init.signal as AbortSignal).aborted).toBe(true);
    expect(stream.status()).toBe('closed');
  });

  it('delivers nothing after close()', async () => {
    const s = setup();
    const stream = s.start();
    await flush();
    stream.close();
    s.streams[0].send(event(1, 'ctxt.runtime.job.completed'));
    await flush();
    expect(s.got).toEqual([]);
  });
});
