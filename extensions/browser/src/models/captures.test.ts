import { createMemoryStorageAdapter } from '@exo/testing';
import {
  type Capture,
  type CaptureState,
  type NewCapture,
  createCaptureStore,
  InvalidTransition,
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
};

function store(opts: { now?: () => number } = {}) {
  let n = 0;
  return createCaptureStore({
    adapter: createMemoryStorageAdapter(),
    now: opts.now ?? (() => 1000),
    newId: () => `cap-${++n}`,
    newKey: () => `key-${n}`,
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
    ['sent', 'done'],
    ['sent', 'failed'],
    ['failed', 'queued'],
    ['rejected', 'queued'],
    ['unauthorized', 'queued'],
  ];
  const states: CaptureState[] = ['pending', 'queued', 'sent', 'done', 'failed', 'rejected', 'unauthorized'];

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
    const s = createCaptureStore({ adapter: createMemoryStorageAdapter() });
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
});
