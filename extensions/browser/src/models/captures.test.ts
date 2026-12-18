import { createMemoryStorageAdapter } from '@exo/testing';
import {
  type Capture,
  type CaptureState,
  type NewCapture,
  createCaptureStore,
  GRANT_DENIED,
  InvalidTransition,
  JOB_FAILED,
  SERVER_CHANGED,
  transition,
} from './captures';

const NEW: NewCapture = {
  kind: 'selection',
  url: 'https://example.com/a',
  title: 'A',
  sourceKey: 'https://example.com/a#sel-0123456789abcdef',
  fingerprint: 'f'.repeat(64),
  hints: ['go'],
  mentions: [],
  sittingId: 'sit-1',
  serverOrigin: 'https://a.example',
};

function store(opts: { now?: () => number; onChange?: () => void; onSettled?: (c: Capture) => void } = {}) {
  let n = 0;
  const adapter = createMemoryStorageAdapter();
  const now = opts.now ?? (() => 1000);
  return createCaptureStore({
    adapter,
    now,
    newId: () => `cap-${++n}`,
    newKey: () => `key-${n}`,
    onChange: opts.onChange,
    onSettled: opts.onSettled,
  });
}

function capture(state: CaptureState): Capture {
  return {
    ...NEW,
    id: 'c',
    idempotencyKey: 'k',
    state,
    createdAt: 1,
    updatedAt: 1,
  };
}

describe('transition', () => {
  const allowed: [CaptureState, CaptureState][] = [
    ['pending', 'queued'],
    ['queued', 'sent'],
    ['queued', 'done'],
    ['queued', 'failed'],
    ['queued', 'rejected'],
    ['queued', 'unauthorized'],
    ['queued', 'held'],
    ['sent', 'done'],
    ['sent', 'failed'],
    ['sent', 'cancelled'],
    ['failed', 'queued'],
    ['rejected', 'queued'],
    ['unauthorized', 'queued'],
    ['held', 'queued'],
  ];
  const states: CaptureState[] = [
    'pending',
    'queued',
    'sent',
    'done',
    'failed',
    'rejected',
    'unauthorized',
    'held',
    'cancelled',
  ];

  it.each(allowed)('%s -> %s is allowed', (from, to) => {
    const next = transition(capture(from), to, {}, 42);
    expect(next.state).toBe(to);
    expect(next.updatedAt).toBe(42);
  });

  const denied = states.flatMap((from) =>
    states
      .filter((to) => !allowed.some(([f, t]) => f === from && t === to))
      .map((to) => [from, to] as [CaptureState, CaptureState]),
  );

  it.each(denied)('%s -> %s throws', (from, to) => {
    expect(() => transition(capture(from), to, {}, 42)).toThrow(InvalidTransition);
  });

  it('applies the patch and leaves the input untouched', () => {
    const before = capture('queued');
    const next = transition(before, 'sent', { jobId: 'job-1' }, 42);
    expect(next.jobId).toBe('job-1');
    expect(before.state).toBe('queued');
    expect(before.jobId).toBeUndefined();
  });

  it('a patch cannot change identity or the idempotency key', () => {
    const next = transition(
      capture('queued'),
      'sent',
      { id: 'other', idempotencyKey: 'other', state: 'done' } as Partial<Capture>,
      42,
    );
    expect(next).toMatchObject({ id: 'c', idempotencyKey: 'k', state: 'sent' });
  });
});

describe('capture store', () => {
  it('stages a pending capture with its own key; the body lives in a sibling record', async () => {
    const s = store();
    const c = await s.stage(NEW, 'selected text');
    expect(c).toMatchObject({ id: 'cap-1', idempotencyKey: 'key-1', state: 'pending', createdAt: 1000 });
    expect(c).not.toHaveProperty('body');
    expect(await s.get('cap-1')).toEqual(c);
    expect(await s.body('cap-1')).toBe('selected text');
  });

  it('gives every capture a distinct idempotency key', async () => {
    const s = store();
    const a = await s.stage(NEW, 'a');
    const b = await s.stage(NEW, 'b');
    expect(a.idempotencyKey).not.toBe(b.idempotencyKey);
  });

  it('defaults to random UUID keys', async () => {
    const adapter = createMemoryStorageAdapter();
    const s = createCaptureStore({ adapter });
    const c = await s.stage(NEW, 'x');
    expect(c.idempotencyKey).toMatch(/^[0-9a-f-]{36}$/);
    expect(c.id).not.toBe(c.idempotencyKey);
  });

  it('persists transitions', async () => {
    let t = 1000;
    const s = store({ now: () => t });
    await s.stage(NEW, 'x');
    t = 2000;
    await s.transition('cap-1', 'queued');
    const sent = await s.transition('cap-1', 'sent', { jobId: 'job-9' });
    expect(sent).toMatchObject({ state: 'sent', jobId: 'job-9', updatedAt: 2000, createdAt: 1000 });
    expect(await s.get('cap-1')).toEqual(sent);
  });

  it('recordError keeps the state', async () => {
    const s = store();
    await s.stage(NEW, 'x');
    await s.transition('cap-1', 'queued');
    expect(await s.recordError('cap-1', 'down')).toMatchObject({ state: 'queued', error: 'down' });
    expect((await s.get('cap-1'))?.error).toBe('down');
  });

  it('rejects an invalid transition without writing', async () => {
    const s = store();
    await s.stage(NEW, 'x');
    await expect(s.transition('cap-1', 'sent')).rejects.toThrow(InvalidTransition);
    expect((await s.get('cap-1'))?.state).toBe('pending');
  });

  it('transition of an unknown capture throws', async () => {
    await expect(store().transition('nope', 'queued')).rejects.toThrow(/nope/);
  });

  it('retarget: a pending capture takes the sitting carry and target profile; key and body stay', async () => {
    const s = store();
    const c = await s.stage(NEW, 'body');
    const r = await s.retarget(c.id, { hints: ['go', 'db'], mentions: ['@acme.widgets'], profile: 'work' });
    expect(r).toMatchObject({ hints: ['go', 'db'], mentions: ['@acme.widgets'], profile: 'work', state: 'pending' });
    expect(r.idempotencyKey).toBe(c.idempotencyKey);
    expect(await s.body(c.id)).toBe('body');
    // An empty profile is the server's default: no field.
    expect(await s.retarget(c.id, { hints: [], mentions: [], profile: '' })).not.toHaveProperty('profile');
  });

  it('retarget refuses a capture that is no longer pending, and a malformed mention', async () => {
    const s = store();
    const c = await s.stage(NEW, 'body');
    await expect(s.retarget(c.id, { hints: [], mentions: ['@nope'], profile: '' })).rejects.toThrow(/mention/);
    await s.transition(c.id, 'queued');
    await expect(s.retarget(c.id, { hints: [], mentions: [], profile: '' })).rejects.toThrow(InvalidTransition);
  });

  it('include: a pending capture gains the selector, the new body and its fingerprint; key and state stay', async () => {
    const s = store();
    const c = await s.stage({ ...NEW, kind: 'page' }, 'body');
    const r = await s.include(c.id, { selector: 'div.ad', body: 'body\n\nad', fingerprint: 'a'.repeat(64) });
    expect(r).toMatchObject({ include: ['div.ad'], fingerprint: 'a'.repeat(64), state: 'pending', idempotencyKey: c.idempotencyKey });
    await s.include(c.id, { selector: 'aside', body: 'body\n\nad\n\naside', fingerprint: 'b'.repeat(64) });
    expect((await s.get(c.id))!.include).toEqual(['div.ad', 'aside']);
    expect(await s.body(c.id)).toBe('body\n\nad\n\naside');
  });

  it('include refuses a capture that is no longer pending; its body stays', async () => {
    const s = store();
    const c = await s.stage({ ...NEW, kind: 'page' }, 'body');
    await s.transition(c.id, 'queued');
    await expect(s.include(c.id, { selector: 'div.ad', body: 'changed', fingerprint: 'a'.repeat(64) })).rejects.toThrow(
      InvalidTransition,
    );
    expect(await s.body(c.id)).toBe('body');
    expect((await s.get(c.id))!.include).toBeUndefined();
  });

  it('retry: failed -> queued keeps the idempotency key and clears the error', async () => {
    const s = store();
    const c = await s.stage(NEW, 'x');
    await s.transition(c.id, 'queued');
    await s.transition(c.id, 'failed', { error: 'down' });
    const again = await s.retry(c.id);
    expect(again).toMatchObject({ state: 'queued', idempotencyKey: c.idempotencyKey });
    expect(again.error).toBeUndefined();
  });

  it('retry: rejected -> queued keeps the idempotency key', async () => {
    const s = store();
    const c = await s.stage(NEW, 'x');
    await s.transition(c.id, 'queued');
    await s.transition(c.id, 'rejected', { error: 'bad' });
    expect(await s.retry(c.id)).toMatchObject({ state: 'queued', idempotencyKey: c.idempotencyKey });
  });

  it('retry from any other state throws', async () => {
    const s = store();
    const c = await s.stage(NEW, 'x');
    await s.transition(c.id, 'queued');
    await s.transition(c.id, 'unauthorized');
    await expect(s.retry(c.id)).rejects.toThrow(InvalidTransition);
  });

  it('requeueUnauthorized: unauthorized -> queued keeps the idempotency key', async () => {
    const s = store();
    const c = await s.stage(NEW, 'x');
    await s.transition(c.id, 'queued');
    await s.transition(c.id, 'unauthorized', { error: 'token' });
    const again = await s.requeueUnauthorized(c.id);
    expect(again).toMatchObject({ state: 'queued', idempotencyKey: c.idempotencyKey });
    expect(again.error).toBeUndefined();
  });

  it('requeueUnauthorized from any other state throws', async () => {
    const s = store();
    const c = await s.stage(NEW, 'x');
    await s.transition(c.id, 'queued');
    await s.transition(c.id, 'failed');
    await expect(s.requeueUnauthorized(c.id)).rejects.toThrow(InvalidTransition);
  });

  it('discard removes the capture and its body', async () => {
    const s = store();
    const c = await s.stage(NEW, 'x');
    await s.transition(c.id, 'queued');
    await s.transition(c.id, 'failed');
    await s.discard(c.id);
    expect(await s.get(c.id)).toBeNull();
    expect(await s.body(c.id)).toBeNull();
    expect(await s.list()).toEqual([]);
  });

  it.each(['queued', 'sent'] as const)('discard refuses an in-flight (%s) capture', async (state) => {
    const s = store();
    const c = await s.stage(NEW, 'x');
    await s.transition(c.id, 'queued');
    if (state === 'sent') await s.transition(c.id, 'sent');
    await expect(s.discard(c.id)).rejects.toThrow(/in flight/);
    expect(await s.get(c.id)).not.toBeNull();
  });

  it('list returns every capture, oldest first', async () => {
    let t = 1;
    const s = store({ now: () => t++ });
    await s.stage(NEW, 'a');
    await s.stage({ ...NEW, kind: 'note', note: 'n' }, 'b');
    expect((await s.list()).map((c) => c.id)).toEqual(['cap-1', 'cap-2']);
  });

  it('refuses a malformed capture', async () => {
    const s = store();
    await expect(s.stage({ ...NEW, kind: 'video' } as unknown as NewCapture, 'x')).rejects.toThrow(/kind/);
    await expect(
      s.stage({ ...NEW, stance: 'maybe' } as unknown as NewCapture, 'x'),
    ).rejects.toThrow(/stance/);
  });

  it('keeps optional fields', async () => {
    const s = store();
    const c = await s.stage(
      {
        ...NEW,
        profile: 'work',
        note: 'why',
        stance: 'lean-agree',
        anchor: { exact: 'e', prefix: 'p', suffix: 's' },
        attachTo: 'obj-1',
      },
      'x',
    );
    expect(await s.get(c.id)).toMatchObject({
      profile: 'work',
      note: 'why',
      stance: 'lean-agree',
      anchor: { exact: 'e', prefix: 'p', suffix: 's' },
      attachTo: 'obj-1',
    });
  });

  it('stage records the server origin, not the full URL', async () => {
    const s = store();
    const c = await s.stage({ ...NEW, serverOrigin: 'https://a.example:8443/base/' }, 'x');
    expect(c.serverOrigin).toBe('https://a.example:8443');
  });

  it('stage refuses an invalid server URL', async () => {
    const s = store();
    await expect(s.stage({ ...NEW, serverOrigin: 'not a url' }, 'x')).rejects.toThrow(/server/);
    expect(await s.list()).toEqual([]);
  });

  async function held(s: ReturnType<typeof store>, input: NewCapture = NEW) {
    const c = await s.stage(input, 'x');
    await s.transition(c.id, 'queued');
    return s.transition(c.id, 'held', { error: SERVER_CHANGED });
  }

  it('held keeps the server-changed reason', async () => {
    const s = store();
    const c = await held(s);
    expect(c).toMatchObject({ state: 'held', error: 'server-changed', serverOrigin: 'https://a.example' });
  });

  it('resend: held -> queued, bound to the new server with what was stamped for it, same key, reason cleared', async () => {
    const s = store();
    const c = await held(s);
    const next = await s.resend(c.id, { serverUrl: 'https://b.example/', profile: 'beta', pipeline: 'b-pipe', fingerprint: 'fp-b' });
    expect(next).toMatchObject({
      state: 'queued',
      serverOrigin: 'https://b.example',
      idempotencyKey: c.idempotencyKey,
      profile: 'beta',
      pipeline: 'b-pipe',
      fingerprint: 'fp-b',
    });
    expect(next).not.toHaveProperty('error');
    expect(await s.get(c.id)).toEqual(next);
  });

  it('resend never keeps a staged profile or pipeline the stamp leaves out', async () => {
    const s = store();
    const c = await held(s, { ...NEW, profile: 'acme-matter', pipeline: 'a-pipe' });
    expect(c).toMatchObject({ profile: 'acme-matter', pipeline: 'a-pipe' });
    await s.resend(c.id, { serverUrl: 'https://b.example', fingerprint: 'fp-b' });
    const next = (await s.get(c.id))!;
    expect(next).not.toHaveProperty('profile');
    expect(next).not.toHaveProperty('pipeline');
  });

  it('resend from any other state throws', async () => {
    const s = store();
    const c = await s.stage(NEW, 'x');
    await expect(s.resend(c.id, { serverUrl: 'https://b.example', fingerprint: 'f' })).rejects.toThrow(InvalidTransition);
  });

  it('a held capture can be discarded', async () => {
    const s = store();
    const c = await held(s);
    await s.discard(c.id);
    expect(await s.get(c.id)).toBeNull();
    expect(await s.body(c.id)).toBeNull();
  });

  it('refuse records a capture that never got its content as rejected, with the reason', async () => {
    const s = store();
    const c = await s.refuse({ ...NEW, title: '', sourceKey: '', fingerprint: '' }, GRANT_DENIED);
    expect(c).toMatchObject({ state: 'rejected', error: GRANT_DENIED, idempotencyKey: 'key-1' });
    expect(await s.get(c.id)).toEqual(c);
    expect(await s.body(c.id)).toBe('');
  });

  it('a refused capture is not retried: it has nothing to send', async () => {
    const s = store();
    const c = await s.refuse(NEW, GRANT_DENIED);
    await expect(s.retry(c.id)).rejects.toThrow(GRANT_DENIED);
    expect(await s.get(c.id)).toMatchObject({ state: 'rejected' });
  });

  it('a refused capture can be discarded', async () => {
    const s = store();
    const c = await s.refuse(NEW, GRANT_DENIED);
    await s.discard(c.id);
    expect(await s.get(c.id)).toBeNull();
  });

  it('keeps the pipeline named at staging', async () => {
    const s = store();
    const c = await s.stage({ ...NEW, kind: 'page', pipeline: 'url.repo' }, '');
    expect((await s.get(c.id))?.pipeline).toBe('url.repo');
  });

  describe('settleJob (a server job outcome, worker only)', () => {
    async function sent(s: ReturnType<typeof store>, jobId: string, serverOrigin = 'https://a.example') {
      const c = await s.stage({ ...NEW, serverOrigin }, 'x');
      await s.transition(c.id, 'queued');
      return s.transition(c.id, 'sent', { jobId });
    }

    it.each([
      ['completed', 'done'],
      ['failed', 'failed'],
    ] as const)('%s: tells onSettled the settled capture, after it is saved', async (status, state) => {
      const seen: Array<[string, CaptureState | undefined]> = [];
      const s = store({
        onSettled: (c) => {
          void s.get(c.id).then((saved) => seen.push([c.url, saved?.state]));
        },
      });
      await sent(s, 'j1');
      await s.settleJob('https://a.example', 'j1', { status });
      await new Promise((r) => setTimeout(r, 0));
      expect(seen).toEqual([[NEW.url, state]]);
    });

    it('cancelled, or a job of another server: onSettled is not told', async () => {
      const onSettled = jest.fn();
      const s = store({ onSettled });
      await sent(s, 'j1');
      await sent(s, 'j2');
      await s.settleJob('https://a.example', 'j1', { status: 'cancelled' });
      await s.settleJob('https://b.example', 'j2', { status: 'completed' });
      expect(onSettled).not.toHaveBeenCalled();
    });

    it('completed: sent -> done with the object id', async () => {
      const s = store();
      const c = await sent(s, 'j1');
      expect(await s.settleJob('https://a.example', 'j1', { status: 'completed', objectId: 'o1' })).toEqual([c.id]);
      expect(await s.get(c.id)).toMatchObject({ state: 'done', objectId: 'o1', jobId: 'j1' });
    });

    it('failed: sent -> failed with the reason; the key stays for a retry', async () => {
      const s = store();
      const c = await sent(s, 'j1');
      await s.settleJob('https://a.example', 'j1', { status: 'failed', error: 'pipeline broke' });
      expect(await s.get(c.id)).toMatchObject({ state: 'failed', error: 'pipeline broke', idempotencyKey: c.idempotencyKey });
    });

    it('failed without a reason says the server job failed', async () => {
      const s = store();
      const c = await sent(s, 'j1');
      await s.settleJob('https://a.example', 'j1', { status: 'failed' });
      expect((await s.get(c.id))?.error).toBe(JOB_FAILED);
    });

    it('cancelled: sent -> cancelled, no failure reason made up; no retry, discard works', async () => {
      const s = store();
      const c = await sent(s, 'j1');
      expect(await s.settleJob('https://a.example', 'j1', { status: 'cancelled' })).toEqual([c.id]);
      const got = await s.get(c.id);
      expect(got).toMatchObject({ state: 'cancelled', jobId: 'j1' });
      expect(got?.error).toBeUndefined();
      await expect(s.retry(c.id)).rejects.toThrow(InvalidTransition);
      await s.discard(c.id);
      expect(await s.get(c.id)).toBeNull();
    });

    it('cancelled with a reason keeps it', async () => {
      const s = store();
      const c = await sent(s, 'j1');
      await s.settleJob('https://a.example', 'j1', { status: 'cancelled', error: 'cancelled by an admin' });
      expect(await s.get(c.id)).toMatchObject({ state: 'cancelled', error: 'cancelled by an admin' });
    });

    it("another server's job id is ignored, even when the id matches", async () => {
      const s = store();
      const c = await sent(s, 'j1', 'https://b.example');
      expect(await s.settleJob('https://a.example', 'j1', { status: 'completed' })).toEqual([]);
      expect((await s.get(c.id))?.state).toBe('sent');
    });

    it('a capture that is not sent is left alone (a late or replayed event)', async () => {
      const s = store();
      const c = await sent(s, 'j1');
      await s.settleJob('https://a.example', 'j1', { status: 'completed', objectId: 'o1' });
      expect(await s.settleJob('https://a.example', 'j1', { status: 'failed' })).toEqual([]);
      expect((await s.get(c.id))?.state).toBe('done');
    });

    it('an unknown job id changes nothing', async () => {
      const s = store();
      const c = await sent(s, 'j1');
      expect(await s.settleJob('https://a.example', 'j2', { status: 'completed' })).toEqual([]);
      expect((await s.get(c.id))?.state).toBe('sent');
    });

    it('waiting lists the sent captures bound to a server', async () => {
      const s = store();
      const a = await sent(s, 'j1');
      await sent(s, 'j2', 'https://b.example');
      await s.stage(NEW, 'y');
      expect((await s.waiting('https://a.example')).map((c) => c.id)).toEqual([a.id]);
    });
  });
});

describe('onChange', () => {
  it('is told after every write: stage, transition, record an error, discard', async () => {
    const onChange = jest.fn();
    const s = store({ onChange });
    const c = await s.stage(NEW, 'x');
    expect(onChange).toHaveBeenCalledTimes(1);
    await s.transition(c.id, 'queued');
    await s.recordError(c.id, 'offline');
    await s.transition(c.id, 'failed');
    expect(onChange).toHaveBeenCalledTimes(4);
    await s.discard(c.id);
    expect(onChange).toHaveBeenCalledTimes(5);
    await s.refuse(NEW, GRANT_DENIED);
    expect(onChange).toHaveBeenCalledTimes(6);
  });

  it('is not told by reads', async () => {
    const onChange = jest.fn();
    const s = store({ onChange });
    await s.list();
    await s.get('none');
    expect(onChange).not.toHaveBeenCalled();
  });
});
