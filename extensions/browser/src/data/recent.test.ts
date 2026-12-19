import { GRANT_DENIED } from '../models/captures';
import { RECENT_LIMIT, filterRecent, groupRecent, mergeRecent, statusOf, type RecentRow } from './recent';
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

  it('offers retry on client-side failures, retry and discard on refused and queued, resend and discard on held, nothing else', () => {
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
      ['q', ['retry', 'discard']],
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

describe('statusOf: three statuses for every state', () => {
  it.each([
    ['done', 'sent'],
    ['sent', 'sent'],
    ['pending', 'queued'],
    ['queued', 'queued'],
    ['unauthorized', 'queued'],
    ['held', 'queued'],
    ['failed', 'failed'],
    ['rejected', 'failed'],
    ['cancelled', 'failed'],
  ] as const)('%s is %s', (state, status) => {
    expect(statusOf(state)).toBe(status);
  });

  it('rows carry their status and the kind of a local capture', () => {
    const rows = mergeRecent([local('c1', 2, { kind: 'element', state: 'unauthorized' })], [job('j9', 1, { status: 'failed' })]);
    expect(rows.map((r) => [r.key, r.status, r.kind])).toEqual([
      ['c1', 'queued', 'element'],
      ['job:j9', 'failed', undefined],
    ]);
  });
});

describe('groupRecent', () => {
  const HOME = 'https://ctxt.example.test';
  const WORK = 'https://ctxt.work.example';
  // Local times: Today and Earlier follow the device's calendar day.
  const NOW = new Date(2026, 11, 18, 9, 30);
  const day = (d: number, h = 0, m = 0) => new Date(2026, 11, d, h, m).toISOString();
  const row = (key: string, at: string, extra: Partial<RecentRow> = {}): RecentRow => ({
    key,
    captureId: key,
    title: key,
    url: `https://example.test/${key}`,
    state: 'done',
    status: 'sent',
    serverOrigin: HOME,
    at,
    actions: [],
    ...extra,
  });

  it("splits the active server's rows at the start of the local day, order kept", () => {
    const g = groupRecent([row('a', day(18, 9)), row('b', day(18, 0, 0)), row('c', day(17, 23, 59)), row('d', day(1))], { activeOrigin: HOME, now: NOW });
    expect(g.today.map((r) => r.key)).toEqual(['a', 'b']);
    expect(g.earlier.map((r) => r.key)).toEqual(['c', 'd']);
    expect(g.others).toEqual([]);
  });

  it("a held capture staged for another server goes in that server's group, one group per server", () => {
    const g = groupRecent(
      [
        row('w1', day(18, 9), { state: 'held', status: 'queued', serverOrigin: WORK }),
        row('h1', day(18, 8)),
        row('x1', day(17), { state: 'held', status: 'queued', serverOrigin: 'https://x.example' }),
        row('w2', day(16), { state: 'held', status: 'queued', serverOrigin: WORK }),
      ],
      { activeOrigin: HOME, now: NOW },
    );
    expect(g.others.map((o) => [o.origin, o.rows.map((r) => r.key)])).toEqual([
      [WORK, ['w1', 'w2']],
      ['https://x.example', ['x1']],
    ]);
    expect(g.today.map((r) => r.key)).toEqual(['h1']);
    expect(g.earlier).toEqual([]);
  });

  it('a held capture for the active server (a setting could not be read) stays in the main list', () => {
    const g = groupRecent([row('h', day(18, 9), { state: 'held', status: 'queued', serverOrigin: HOME })], { activeOrigin: HOME, now: NOW });
    expect(g.others).toEqual([]);
    expect(g.today.map((r) => r.key)).toEqual(['h']);
  });

  it('only held captures move: a sent row from an earlier server stays in the main list', () => {
    const g = groupRecent([row('s', day(18, 9), { serverOrigin: WORK })], { activeOrigin: HOME, now: NOW });
    expect(g.others).toEqual([]);
    expect(g.today.map((r) => r.key)).toEqual(['s']);
  });

  it("with the active server unknown, a capture held because the server changed still goes in its server's group", () => {
    const g = groupRecent(
      [
        row('w', day(18, 9), { state: 'held', status: 'queued', serverOrigin: WORK, serverChanged: true }),
        row('u', day(18, 8), { state: 'held', status: 'queued', serverOrigin: HOME }),
      ],
      { activeOrigin: null, now: NOW },
    );
    expect(g.others.map((o) => [o.origin, o.rows.map((r) => r.key)])).toEqual([[WORK, ['w']]]);
    expect(g.today.map((r) => r.key)).toEqual(['u']);
  });
});

describe('filterRecent', () => {
  const rows = mergeRecent(
    [local('a', 3, { title: 'Field notes on slow reading' }), local('b', 2, { title: 'Pacing chart', url: 'https://charts.example/pace' })],
    [job('j1', 1)],
  );

  it('an empty or blank query keeps every row', () => {
    expect(filterRecent(rows, '')).toBe(rows);
    expect(filterRecent(rows, '   ')).toBe(rows);
  });

  it('matches the title or the address, ignoring case and surrounding space', () => {
    expect(filterRecent(rows, ' SLOW ').map((r) => r.key)).toEqual(['a']);
    expect(filterRecent(rows, 'pacing CHART').map((r) => r.key)).toEqual(['b']);
    expect(filterRecent(rows, 'charts.example').map((r) => r.key)).toEqual(['b']);
    expect(filterRecent(rows, 'example.test/j1').map((r) => r.key)).toEqual(['job:j1']);
  });

  it('nothing matching is an empty list', () => {
    expect(filterRecent(rows, 'zzz-nothing')).toEqual([]);
  });
});
