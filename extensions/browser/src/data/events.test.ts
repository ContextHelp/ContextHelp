import { createEventFeed, createSseParser, type ServerEvent } from './events';

declare const require: (id: string) => unknown;
const { TextDecoder: NodeTextDecoder, TextEncoder: NodeTextEncoder } = require('node:util') as {
  TextDecoder: typeof TextDecoder;
  TextEncoder: typeof TextEncoder;
};
(globalThis as { TextDecoder?: unknown }).TextDecoder ??= NodeTextDecoder;
const encode = (s: string) => new NodeTextEncoder().encode(s);

describe('createSseParser', () => {
  it('splits events across chunk boundaries and line endings', () => {
    const p = createSseParser();
    expect(p.push('id: 7\nda')).toEqual([]);
    expect(p.push('ta: {"a":\r\ndata: 1}\r\n\r\n: heartbeat\n\ndata: x\n')).toEqual([
      { id: '7', data: '{"a":\n1}' },
    ]);
    expect(p.push('\n')).toEqual([{ id: undefined, data: 'x' }]);
  });

  it('ignores comments and blank blocks', () => {
    expect(createSseParser().push(': hb\n\n\n')).toEqual([]);
  });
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
const event = (id: number, type: string) =>
  `id: ${id}\ndata: ${JSON.stringify({ id: `e${id}`, type, specversion: '1.0' })}\n\n`;

describe('createEventFeed', () => {
  function setup(statuses: number[] = [200, 200, 200]) {
    const streams: Array<ReturnType<typeof stream>> = [];
    const opens: Array<{ signal: AbortSignal; lastEventId?: string }> = [];
    const timers: Array<() => void> = [];
    const feed = createEventFeed({
      open: async (signal, lastEventId) => {
        opens.push({ signal, lastEventId });
        const s = stream(statuses[streams.length] ?? 200);
        streams.push(s);
        return s.response;
      },
      schedule: (fn) => {
        timers.push(fn);
        return () => timers.splice(timers.indexOf(fn), 1);
      },
    });
    return { feed, streams, opens, timers };
  }

  it('opens one stream for many subscribers and fans events out to each', async () => {
    const { feed, streams, opens } = setup();
    const a: ServerEvent[] = [];
    const b: ServerEvent[] = [];
    feed.subscribe((e) => a.push(e));
    feed.subscribe((e) => b.push(e));
    await flush();
    streams[0].send(event(1, 'ctxt.runtime.object.updated'));
    await flush();
    expect(opens).toHaveLength(1);
    expect(a.map((e) => e.type)).toEqual(['ctxt.runtime.object.updated']);
    expect(b).toEqual(a);
    expect(feed.status()).toBe('open');
  });

  it('stays open while any subscriber remains and closes after the last', async () => {
    const { feed, opens } = setup();
    const offA = feed.subscribe(() => {});
    const offB = feed.subscribe(() => {});
    await flush();
    offA();
    expect(opens[0].signal.aborted).toBe(false);
    offB();
    expect(opens[0].signal.aborted).toBe(true);
    expect(feed.status()).toBe('idle');
  });

  it('reconnects after the stream ends, resuming after the last event id', async () => {
    const { feed, streams, opens, timers } = setup();
    feed.subscribe(() => {});
    await flush();
    streams[0].send(event(41, 'ctxt.runtime.job.completed'));
    streams[0].end();
    await flush();
    expect(feed.status()).toBe('retrying');
    timers.shift()!();
    await flush();
    expect(opens.map((o) => o.lastEventId)).toEqual([undefined, '41']);
  });

  it('stops on 401 and does not retry', async () => {
    const { feed, opens, timers } = setup([401]);
    feed.subscribe(() => {});
    await flush();
    expect(feed.status()).toBe('unauthorized');
    expect(timers).toHaveLength(0);
    expect(opens).toHaveLength(1);
  });

  it('skips malformed events and survives a throwing subscriber', async () => {
    const { feed, streams } = setup();
    const got: string[] = [];
    feed.subscribe(() => {
      throw new Error('boom');
    });
    feed.subscribe((e) => got.push(e.id));
    await flush();
    streams[0].send('data: not json\n\n' + event(2, 'ctxt.runtime.object.deleted'));
    await flush();
    expect(got).toEqual(['e2']);
  });
});
