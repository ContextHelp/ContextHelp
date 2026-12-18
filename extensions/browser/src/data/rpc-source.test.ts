/**
 * @jest-environment node
 */
import type { Capture } from '../models/captures';
import type { CaptureService } from '../services/contracts';
import type { KnowledgeService } from '../services/knowledge';
import { createRpcSource, watchActiveTab } from './rpc-source';

const never = (): never => {
  throw new Error('unused');
};

function knowledge(calls: string[]): KnowledgeService {
  const rec = <T>(name: string, value: T) => (...args: unknown[]) => {
    calls.push(`${name} ${JSON.stringify(args)}`);
    return Promise.resolve(value);
  };
  return {
    search: rec('search', { items: [] }),
    objects: { get: rec('objects.get', { id: 'o1' }), patch: rec('patch', {}), history: rec('history', { items: [] }) },
    entities: { get: rec('entities.get', { slug: 's' }), backlinks: rec('backlinks', { items: [] }) },
    lists: { get: rec('lists.get', { id: 'l', title: 't', items: [] }) },
    jobs: { list: rec('jobs.list', { items: [] }) },
  } as unknown as KnowledgeService;
}

function capture(id: string, createdAt: number, extra: Partial<Capture> = {}): Capture {
  return {
    id,
    idempotencyKey: `key-${id}`,
    kind: 'page',
    url: `https://example.test/${id}`,
    title: `Page ${id}`,
    sourceKey: '',
    fingerprint: '',
    hints: ['h'],
    mentions: [],
    sittingId: '',
    serverOrigin: 'https://ctxt.example.test',
    state: 'done',
    createdAt,
    updatedAt: createdAt,
    ...extra,
  };
}

function captureService(calls: string[], list: Capture[] = []): CaptureService {
  const rec = <T>(name: string, value: T) => (...args: unknown[]) => {
    calls.push(`${name} ${JSON.stringify(args)}`);
    return Promise.resolve(value);
  };
  return {
    request: rec('request', { captureId: '' }),
    submit: rec('submit', undefined),
    retry: rec('retry', undefined),
    resend: rec('resend', undefined),
    discard: rec('discard', undefined),
    list: rec('list', list),
    recent: rec('recent', []),
    pick: rec('pick', { selector: '', url: '', title: '', preview: '', label: '' }),
    selection: rec('selection', null),
    stopPick: rec('stopPick', undefined),
  };
}

const deps = (calls: string[] = [], list: Capture[] = []) => ({
  knowledge: knowledge(calls),
  capture: captureService(calls, list),
  profiles: async () => [],
});

describe('worker RPC capture source', () => {
  it('lists captures newest first as summaries: no key, body or hints', async () => {
    const s = createRpcSource(
      deps([], [capture('old', 1_000), capture('new', 2_000, { state: 'held', error: 'server-changed', jobId: 'j1' })]),
    );
    const rows = await s.captures.list();
    expect(rows.map((r) => r.id)).toEqual(['new', 'old']);
    expect(rows[0]).toEqual({
      id: 'new',
      kind: 'page',
      url: 'https://example.test/new',
      title: 'Page new',
      profile: '',
      state: 'held',
      jobId: 'j1',
      serverOrigin: 'https://ctxt.example.test',
      error: 'server-changed',
      createdAt: new Date(2_000).toISOString(),
      updatedAt: new Date(2_000).toISOString(),
    });
  });

  it('recent, retry, resend and discard go to the worker capture service', async () => {
    const calls: string[] = [];
    const s = createRpcSource(deps(calls));
    await s.captures.recent();
    await s.captures.retry('c1');
    await s.captures.resend('c2');
    await s.captures.discard('c3');
    expect(calls).toEqual(['recent []', 'retry ["c1"]', 'resend ["c2"]', 'discard ["c3"]']);
  });
});

describe('worker RPC knowledge source', () => {
  it('reads knowledge through the worker knowledge service only', async () => {
    const calls: string[] = [];
    const s = createRpcSource(deps(calls));
    await s.search('q', { profile: 'work', limit: 20, cursor: 'c' });
    await s.objects.get('o1');
    await s.entities.get('people.ada');
    await s.entities.backlinks('people.ada', { cursor: 'c2' });
    await s.lists.get('l1', {});
    await s.jobs.list({});
    expect(calls).toEqual([
      'search ["q",{"profile":"work","limit":20,"cursor":"c"}]',
      'objects.get ["o1"]',
      'entities.get ["people.ada"]',
      'backlinks ["people.ada",{"cursor":"c2"}]',
      'lists.get ["l1",{}]',
      'jobs.list [{}]',
    ]);
  });

  it('has no this-page read without the page service, so pages hide it', () => {
    expect(createRpcSource(deps()).thisPage).toBeUndefined();
    expect(createRpcSource(deps()).uiLink).toBeUndefined();
  });

  it("reads the page through the worker with its own window, never a URL, title or profile", async () => {
    const calls: string[] = [];
    const page = {
      view: async (p: unknown) => (calls.push(`view ${JSON.stringify(p)}`), { url: 'https://example.com/post', title: 'T', total: 0 }),
      related: async (p: unknown) => (calls.push(`related ${JSON.stringify(p)}`), { items: [] }),
      captures: async (p: unknown) => (calls.push(`captures ${JSON.stringify(p)}`), { items: [], missing: [], overLimit: 0, moreOnServer: false }),
      stanceSpread: async (p: unknown) => (calls.push(`spread ${JSON.stringify(p)}`), { ownerOnly: true as const }),
      uiLink: async () => (calls.push('uiLink'), null),
    };
    let windowId = 4;
    const s = createRpcSource({ ...deps(), page, windowId: () => windowId });
    await s.thisPage!.view({ profile: 'evil' });
    await s.thisPage!.related({ profile: 'evil', objectId: 'o1' });
    await s.thisPage!.captures({ profile: 'evil' });
    await s.thisPage!.stanceSpread({ profile: 'evil', objectId: 'o1', slug: 'a.b' });
    await s.uiLink!();
    expect(calls).toEqual([
      'view {"windowId":4}',
      'related {"objectId":"o1","windowId":4}',
      'captures {"windowId":4}',
      'spread {"objectId":"o1","slug":"a.b","windowId":4}',
      'uiLink',
    ]);
    // The window it acts on moved (a popup window following focus): the next reads name the new one.
    windowId = 6;
    calls.length = 0;
    await s.thisPage!.view({});
    await s.thisPage!.captures({});
    expect(calls).toEqual(['view {"windowId":6}', 'captures {"windowId":6}']);
  });

  it('no window known: page reads name none (the worker takes the last focused)', async () => {
    const calls: unknown[] = [];
    const page = { view: async (p: unknown) => (calls.push(p), { url: 'https://example.com/post', title: 'T', total: 0 }) };
    const s = createRpcSource({ ...deps(), page: page as never, windowId: () => undefined });
    await s.thisPage!.view({});
    expect(calls).toEqual([{}]);
  });

  it('a tab change reaches subscribers as a page change, until they leave', () => {
    const tabs = new Set<() => void>();
    const s = createRpcSource({ ...deps(), tabChanged: (fn) => (tabs.add(fn), () => void tabs.delete(fn)) });
    const got: unknown[] = [];
    const off = s.subscribe!((c) => got.push(c));
    tabs.forEach((fn) => fn());
    expect(got).toEqual([{ kind: 'page' }]);
    off();
    expect(tabs.size).toBe(0);
  });

  it('the panel takes activeTab.changed for its own window only', () => {
    const got: number[] = [];
    let listener: ((m: { data: { windowId: number } }) => void) | undefined;
    const bus = { subscribe: jest.fn((_t: string, l: typeof listener) => ((listener = l), () => (listener = undefined))) };
    let windowId = 2;
    const off = watchActiveTab(bus as never, () => windowId)(() => got.push(1));
    expect(bus.subscribe).toHaveBeenCalledWith('activeTab.changed', expect.any(Function));
    listener!({ data: { windowId: 3 } });
    listener!({ data: { windowId: 2 } });
    expect(got).toEqual([1]);
    // Following another window: its changes count, the old one's do not.
    windowId = 3;
    listener!({ data: { windowId: 2 } });
    expect(got).toEqual([1]);
    listener!({ data: { windowId: 3 } });
    expect(got).toEqual([1, 1]);
    off();
    expect(listener).toBeUndefined();
  });

  it('reads and switches the active profile through the worker session service', async () => {
    const calls: string[] = [];
    const s = createRpcSource({
      ...deps(),
      session: {
        get: async () => (calls.push('session.get'), { activeProfile: 'work', defaultProfile: { status: 'ok' as const, value: 'work' }, server: 'ctxt.example.test' }),
        setActiveProfile: async (slug) => (
          calls.push(`session.setActiveProfile ${String(slug)}`),
          { activeProfile: slug, defaultProfile: { status: 'ok' as const, value: 'work' }, server: 'ctxt.example.test' }
        ),
      },
    });
    await expect(s.session.get()).resolves.toEqual({ activeProfile: 'work', defaultProfile: 'work', server: 'ctxt.example.test' });
    await s.session.setActiveProfile('research');
    expect(calls).toEqual(['session.get', 'session.setActiveProfile research']);
  });

  it('passes on the active server the worker names', async () => {
    const s = createRpcSource({
      ...deps(),
      session: {
        get: async () => ({
          activeProfile: null,
          defaultProfile: { status: 'ok' as const, value: '' },
          server: 'a.example.test',
          serverOrigin: 'https://a.example.test',
        }),
        setActiveProfile: async () => ({ activeProfile: null, defaultProfile: { status: 'ok' as const, value: '' }, server: 'a.example.test' }),
      },
    });
    await expect(s.session.get()).resolves.toEqual({
      activeProfile: null,
      defaultProfile: null,
      server: 'a.example.test',
      serverOrigin: 'https://a.example.test',
    });
  });

  it('"make default" writes defaultProfile through the settings service, and nothing else', async () => {
    const patches: unknown[] = [];
    const s = createRpcSource({
      ...deps(),
      settings: { update: async (p) => (patches.push(p), {} as never) },
    });
    await s.session.makeDefault!('research');
    expect(patches).toEqual([{ defaultProfile: 'research' }]);
  });

  it('without a settings service there is no "make default"', () => {
    expect(createRpcSource(deps()).session.makeDefault).toBeUndefined();
  });

  it('without a session service: no active profile, and switching is refused', async () => {
    const s = createRpcSource(deps());
    await expect(s.session.get()).resolves.toEqual({ activeProfile: null });
    await expect(s.session.setActiveProfile('work')).rejects.toMatchObject({ name: 'NotImplemented' });
  });

  it('an unreadable default reaches pages as no value, flagged', async () => {
    const s = createRpcSource({
      ...deps(),
      session: { get: async () => ({ activeProfile: null, defaultProfile: { status: 'invalid' as const }, server: null }), setActiveProfile: async () => never() },
    });
    await expect(s.session.get()).resolves.toEqual({ activeProfile: null, defaultProfile: null, defaultUnreadable: true, server: null });
  });

  it('a server that cannot be named reaches pages flagged unknown', async () => {
    const s = createRpcSource({
      ...deps(),
      session: {
        get: async () => ({ activeProfile: null, defaultProfile: { status: 'ok' as const, value: '' }, server: null, serverUnknown: true as const }),
        setActiveProfile: async () => never(),
      },
    });
    await expect(s.session.get()).resolves.toEqual({ activeProfile: null, defaultProfile: null, server: null, serverUnknown: true });
  });

  it('a settings change reaches subscribers as a session change and a page change (lookups, domain lists), until they leave', () => {
    const listeners = new Set<() => void>();
    const s = createRpcSource({ ...deps(), settingsChanged: (fn) => (listeners.add(fn), () => void listeners.delete(fn)) });
    const got: unknown[] = [];
    const off = s.subscribe!((c) => got.push(c));
    listeners.forEach((fn) => fn());
    expect(got).toEqual([{ kind: 'session' }, { kind: 'page' }]);
    off();
    expect(listeners.size).toBe(0);
  });

  it('without a settings watch there is nothing to subscribe to', () => {
    expect(createRpcSource(deps()).subscribe).toBeUndefined();
  });
});
