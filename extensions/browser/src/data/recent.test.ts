import { GRANT_DENIED } from '../models/captures';
import { RECENT_LIMIT, mergeRecent } from './recent';
import type { CaptureSummary, ServerCapture } from './source';

const at = (n: number) => new Date(Date.UTC(2026, 11, 1, 0, n)).toISOString();

function local(id: string, n: number, extra: Partial<CaptureSummary> = {}): CaptureSummary {
  return {
    id,
    kind: 'page',
    url: `https://example.test/${id}`,
    title: `Page ${id}`,
    profile: '',
    state: 'done',
    serverOrigin: 'https://ctxt.example.test',
    createdAt: at(n),
    updatedAt: at(n),
    ...extra,
  };
}

function job(id: string, n: number, extra: Partial<ServerCapture> = {}): ServerCapture {
  return { jobId: id, status: 'completed', url: `https://example.test/${id}`, createdAt: at(n), ...extra };
}

describe('mergeRecent', () => {
  it('lists local captures newest first, at most 20', () => {
    const many = Array.from({ length: 25 }, (_, i) => local(`c${i}`, i));
    const rows = mergeRecent(many, []);
    expect(RECENT_LIMIT).toBe(20);
    expect(rows).toHaveLength(20);
    expect(rows[0].captureId).toBe('c24');
    expect(rows.at(-1)!.captureId).toBe('c5');
  });

  it('folds a server job into the local capture that sent it', () => {
    const rows = mergeRecent([local('c1', 1, { state: 'sent', jobId: 'j1' })], [job('j1', 2, { objectId: 'o1' })]);
    expect(rows).toEqual([expect.objectContaining({ captureId: 'c1', state: 'done', objectId: 'o1', title: 'Page c1' })]);
  });

  it('a failed server job shows its local capture failed with the reason; a cancelled one shows it cancelled', () => {
    const rows = mergeRecent(
      [local('c1', 1, { state: 'sent', jobId: 'j1' }), local('c2', 2, { state: 'sent', jobId: 'j2' })],
      [job('j1', 1, { status: 'failed', error: 'pipeline broke' }), job('j2', 2, { status: 'cancelled' })],
    );
    expect(rows.map((r) => [r.captureId, r.state, r.error])).toEqual([
      ['c2', 'cancelled', undefined],
      ['c1', 'failed', 'pipeline broke'],
    ]);
  });

  it('a local state other than sent wins over the server job', () => {
    const rows = mergeRecent([local('c1', 1, { state: 'queued', jobId: 'j1' })], [job('j1', 1, { status: 'failed' })]);
    expect(rows[0].state).toBe('queued');
  });

  it('server jobs no local capture sent are rows of their own, without actions', () => {
    const rows = mergeRecent(
      [local('c1', 1)],
      [job('j9', 3, { status: 'running' }), job('j8', 2, { status: 'failed', error: 'x' })],
    );
    expect(rows.map((r) => [r.key, r.captureId, r.state, r.title])).toEqual([
      ['job:j9', undefined, 'sent', 'https://example.test/j9'],
      ['job:j8', undefined, 'failed', 'https://example.test/j8'],
      ['c1', 'c1', 'done', 'Page c1'],
    ]);
  });

  it('keeps the server a held capture was staged for', () => {
    const rows = mergeRecent([local('c1', 1, { state: 'held', serverOrigin: 'https://old.example.test' })], []);
    expect(rows[0]).toMatchObject({ state: 'held', serverOrigin: 'https://old.example.test' });
  });

  it('offers retry on client-side failures, retry and discard on refused, resend and discard on held, nothing else', () => {
    const rows = mergeRecent(
      [
        local('f', 6, { state: 'failed', error: 'network down' }),
        local('r', 5, { state: 'rejected' }),
        local('h', 4, { state: 'held', error: 'server-changed' }),
        local('g', 3, { state: 'rejected', error: GRANT_DENIED }),
        local('d', 2),
        local('q', 1, { state: 'queued' }),
      ],
      [],
    );
    expect(rows.map((r) => [r.key, r.actions])).toEqual([
      ['f', ['retry']],
      ['r', ['retry', 'discard']],
      ['h', ['resend', 'discard']],
      ['g', ['discard']],
      ['d', []],
      ['q', []],
    ]);
    expect(rows.find((r) => r.key === 'h')?.error).toBeUndefined();
    expect(rows.some((r) => r.serverFailed)).toBe(false);
  });

  it('a capture whose server job failed offers retry and discard, and says the server failed it', () => {
    const rows = mergeRecent(
      [
        local('settled', 3, { state: 'failed', jobId: 'j1', error: 'pipeline broke' }),
        local('s', 2, { state: 'sent', jobId: 'j2' }),
      ],
      [job('j2', 2, { status: 'failed' }), job('j9', 1, { status: 'failed' })],
    );
    // 's' is still sent locally until the worker settles it: nothing to act on yet.
    expect(rows.map((r) => [r.key, r.state, r.serverFailed, r.actions])).toEqual([
      ['settled', 'failed', true, ['retry', 'discard']],
      ['s', 'failed', true, []],
      ['job:j9', 'failed', true, []],
    ]);
  });

  it('a capture whose server job was cancelled offers discard only, and is not a server failure', () => {
    const rows = mergeRecent(
      [
        local('settled', 3, { state: 'cancelled', jobId: 'j1' }),
        local('s', 2, { state: 'sent', jobId: 'j2' }),
      ],
      [job('j2', 2, { status: 'cancelled' }), job('j9', 1, { status: 'cancelled' })],
    );
    // 's' is still sent locally until the worker settles it: nothing to act on yet.
    expect(rows.map((r) => [r.key, r.state, r.serverFailed, r.actions])).toEqual([
      ['settled', 'cancelled', undefined, ['discard']],
      ['s', 'cancelled', undefined, []],
      ['job:j9', 'cancelled', undefined, []],
    ]);
  });

  it('a capture with no title is shown by its URL', () => {
    expect(mergeRecent([local('c1', 1, { title: '  ' })], [])[0].title).toBe('https://example.test/c1');
  });
});
