/** @jest-environment node */
/**
 * Capture orchestration in the worker: a gesture's tab is made ready, its
 * content script extracts, the worker stages a pending capture, and
 * "Capture N" sends it through the real job runtime and API client to a
 * fake server. Every body is asserted as posted.
 */
import { createFakeAlarms, createFakeClock, createMemoryStorageAdapter, type FakeClock } from '@exo/testing';
import { createApiClient } from '../api/client';
import type { ExtractKind, ExtractResult } from '../content/protocol';
import { createCaptureJobs, type CaptureJobs } from '../jobs/registry';
import { createCaptureStore, GRANT_DENIED, type CaptureStore } from '../models/captures';
import { createDailyLimit } from '../models/daily-limit';
import { CaptureOff, CaptureRefused, type OutboundRules } from '../models/outbound';
import { NotImplemented, isLimitReached, type CaptureMeta } from '../services/contracts';
import { fingerprint, sourceKey } from '../url/normalize';
import {
  CaptureWorker,
  DEDUPE_WINDOW_MS,
  GrantDenied,
  readCaptureSettings,
  type CaptureSettings,
  type TabFacts,
} from './capture';
import type { Store } from './settings';

const SERVER = 'http://kb.test:8080';
const CUSTOM = 'Project Nightjar';
const GH = 'ghp_' + 'c'.repeat(36);

const ARTICLE: ExtractResult = {
  kind: 'page',
  url: 'https://example.com/post',
  title: 'A post',
  content: '# A post\n\nBody text.',
};
const SEL_A: ExtractResult = {
  kind: 'selection',
  url: 'https://example.com/post',
  title: 'A post',
  selection: 'first quote',
  heading: 'Intro',
  anchor: { exact: 'first quote', prefix: 'before ', suffix: ' after' },
};
const SEL_B: ExtractResult = { ...SEL_A, selection: 'second quote', anchor: { exact: 'second quote', prefix: 'x ', suffix: ' y' } };
const ELEMENT: ExtractResult = {
  kind: 'element',
  url: 'https://example.com/post',
  title: 'A post',
  selector: 'main > table:nth-of-type(1)',
  content: '| a | b |\n|---|---|\n| 1 | 2 |',
};
const REPO: ExtractResult = {
  kind: 'page',
  url: 'https://github.com/acme/widgets',
  title: 'acme/widgets',
  content: '# widgets\n\nREADME text the server fetches itself.',
};

interface Call {
  path: string;
  body: Record<string, unknown>;
}

function world() {
  const clock: FakeClock = createFakeClock({ start: 1_000_000 });
  const adapter = createMemoryStorageAdapter();
  const calls: Call[] = [];
  const settings: CaptureSettings = {
    serverUrl: `${SERVER}/`,
    defaultProfile: '',
    defaultPipeline: '',
    rules: { domainAllow: [], domainDeny: [], redactEnabled: true, redactCustom: [] } as OutboundRules,
  };
  let dailyLimit = 500;
  const fetchImpl = async (url: string, init: RequestInit) => {
    calls.push({ path: new URL(url).pathname, body: JSON.parse(String(init.body)) as Record<string, unknown> });
    const text = JSON.stringify({ job_id: `job-${calls.length}` });
    return { status: 202, ok: true, text: async () => text } as Response;
  };
  const connect = () => ({
    serverUrl: settings.serverUrl,
    rules: settings.rules,
    api: createApiClient({ baseUrl: settings.serverUrl, token: 'tok', fetchImpl: fetchImpl as unknown as typeof fetch }),
  });
  const captures: CaptureStore = createCaptureStore({ adapter, now: clock.now });
  const limit = createDailyLimit({ adapter, now: clock.now, limit: () => dailyLimit });
  const jobs: CaptureJobs = createCaptureJobs({
    adapter,
    captures,
    limit,
    connect,
    alarms: createFakeAlarms(clock),
    now: clock.now,
  });

  /** What the content script of each tab answers. */
  const pages = new Map<number, ExtractResult>();
  /** What the browser reports for each tab; defaults to the page's URL, not incognito. */
  const tabFacts = new Map<number, TabFacts>();
  const tabInfo = {
    async get(tabId: number): Promise<TabFacts> {
      return tabFacts.get(tabId) ?? { url: pages.get(tabId)?.url, incognito: false };
    },
  };
  const ensured: number[] = [];
  const extracted: { tabId: number; kind: ExtractKind }[] = [];
  const tabs = {
    deny: undefined as GrantDenied | undefined,
    async ensure(tabId: number) {
      ensured.push(tabId);
      if (tabs.deny) throw tabs.deny;
    },
  };
  const content = {
    async extract(tabId: number, kind: ExtractKind): Promise<ExtractResult> {
      extracted.push({ tabId, kind });
      const r = pages.get(tabId);
      if (!r) throw new Error('no content script in tab');
      return { ...r, kind };
    },
  };
  const worker = new CaptureWorker({
    captures,
    jobs,
    tabs,
    tabInfo,
    content,
    settings: async () => settings,
    server: async () => connect(),
    now: clock.now,
  });

  return {
    clock,
    calls,
    settings,
    captures,
    jobs,
    limit,
    pages,
    tabs,
    tabFacts,
    ensured,
    extracted,
    worker,
    setDailyLimit: (n: number) => (dailyLimit = n),
    /** Stage a capture of `page` in tab 1 and return its id. */
    async request(page: ExtractResult, meta: CaptureMeta = {}, tabId = 1) {
      pages.set(tabId, page);
      return (await worker.request({ kind: page.kind, tabId, meta })).captureId;
    },
    /** "Capture N" and wait for the sends. */
    async send(...ids: string[]) {
      await worker.submit(ids);
      await jobs.settled();
    },
  };
}

type World = ReturnType<typeof world>;

async function keyOf(w: World, id: string) {
  return (await w.captures.get(id))!.idempotencyKey;
}

describe('capture request: one body per kind, as posted', () => {
  it('page: markdown and title from the readable page, no pipeline, auth_state unknown', async () => {
    const w = world();
    const id = await w.request(ARTICLE, { profile: 'work', hints: ['go'], note: 'read later' });
    await w.send(id);
    expect(w.calls).toEqual([
      {
        path: '/api/v1/capture/page',
        body: {
          url: 'https://example.com/post',
          title: 'A post',
          content: '# A post\n\nBody text.',
          hints: ['go'],
          note: 'read later',
          profile: 'work',
          auth_state: 'unknown',
          source_key: 'https://example.com/post',
          idempotency_key: await keyOf(w, id),
        },
      },
    ]);
  });

  it('page on a code host: pipeline url.repo, URL and title only, no page content', async () => {
    const w = world();
    const id = await w.request(REPO);
    await w.send(id);
    expect(w.calls).toEqual([
      {
        path: '/api/v1/capture/page',
        body: {
          url: 'https://github.com/acme/widgets',
          title: 'acme/widgets',
          content: '',
          pipeline: 'url.repo',
          auth_state: 'unknown',
          source_key: 'https://github.com/acme/widgets',
          idempotency_key: await keyOf(w, id),
        },
      },
    ]);
    expect(await w.captures.body(id)).toBe('');
    expect(JSON.stringify(w.calls)).not.toContain('README');
  });

  it('selection: the text and its source key; no anchor reaches the client', async () => {
    const w = world();
    const id = await w.request(SEL_A);
    await w.send(id);
    expect(w.calls).toEqual([
      {
        path: '/api/v1/capture/selection',
        body: {
          url: 'https://example.com/post',
          title: 'A post',
          selection: 'first quote',
          auth_state: 'unknown',
          source_key: await sourceKey('selection', SEL_A.url, 'first quote'),
          idempotency_key: await keyOf(w, id),
        },
      },
    ]);
    const sent = JSON.stringify(w.calls);
    for (const k of ['anchor', 'exact', 'prefix', 'suffix']) expect(sent).not.toContain(`"${k}"`);
    // Staged with the capture, for repainting later.
    expect((await w.captures.get(id))?.anchor).toEqual(SEL_A.anchor);
  });

  it('a selection on a code host carries no pipeline: its content would conflict with a fetch', async () => {
    const w = world();
    const id = await w.request({ ...SEL_A, url: 'https://github.com/acme/widgets' });
    await w.send(id);
    expect(w.calls[0].body).not.toHaveProperty('pipeline');
    expect(w.calls[0].body.selection).toBe('first quote');
  });

  it('element: the selector and its markdown', async () => {
    const w = world();
    const id = await w.request(ELEMENT);
    await w.send(id);
    expect(w.calls).toEqual([
      {
        path: '/api/v1/capture/element',
        body: {
          url: 'https://example.com/post',
          title: 'A post',
          selector: 'main > table:nth-of-type(1)',
          content: ELEMENT.content,
          auth_state: 'unknown',
          source_key: await sourceKey('element', ELEMENT.url, ELEMENT.selector),
          idempotency_key: await keyOf(w, id),
        },
      },
    ]);
  });

  it('two selections on one page: two captures, distinct source keys', async () => {
    const w = world();
    const a = await w.request(SEL_A);
    const b = await w.request(SEL_B);
    expect(a).not.toBe(b);
    await w.send(a, b);
    const keys = w.calls.map((c) => c.body.source_key);
    expect(new Set(keys).size).toBe(2);
    expect(keys[0]).toMatch(/^https:\/\/example\.com\/post#sel:[0-9a-f]{16}$/);
  });

  it('asks for the kind the gesture named, in the tab it named, after making the tab ready', async () => {
    const w = world();
    await w.request(ELEMENT, {}, 7);
    expect(w.ensured).toEqual([7]);
    expect(w.extracted).toEqual([{ tabId: 7, kind: 'element' }]);
  });
});

describe('capture request: settings', () => {
  it('profile defaults to the one set in options; the gesture overrides it', async () => {
    const w = world();
    w.settings.defaultProfile = 'research';
    const a = await w.request(ARTICLE);
    const b = await w.request(SEL_A, { profile: 'work' });
    await w.send(a, b);
    expect(w.calls.map((c) => c.body.profile)).toEqual(['research', 'work']);
  });

  it('the default pipeline from options wins over host routing, for every kind', async () => {
    const w = world();
    w.settings.defaultPipeline = 'text.custom';
    const a = await w.request(REPO);
    const b = await w.request(SEL_A);
    await w.send(a, b);
    expect(w.calls.map((c) => c.body.pipeline)).toEqual(['text.custom', 'text.custom']);
    // Not a repository route: the page content goes along.
    expect(w.calls[0].body.content).toBe(REPO.content);
  });

  it('binds the capture to the server origin from the settings, never one the caller sent', async () => {
    const w = world();
    const id = await w.request(ARTICLE, { serverOrigin: 'https://evil.test' } as CaptureMeta);
    expect((await w.captures.get(id))?.serverOrigin).toBe(SERVER);
  });

  it('a page the domain lists refuse: CaptureOff, nothing staged, nothing sent', async () => {
    const w = world();
    w.settings.rules.domainDeny = ['example.com'];
    await expect(w.request(ARTICLE)).rejects.toBeInstanceOf(CaptureOff);
    expect(await w.captures.list()).toEqual([]);
    expect(w.calls).toEqual([]);
  });

  it('redaction applies to what is posted, not to what is staged', async () => {
    const w = world();
    w.settings.rules.redactCustom = [CUSTOM];
    const id = await w.request(
      { ...ARTICLE, title: `${CUSTOM} memo`, content: `key ${GH} and ${CUSTOM}` },
      { note: `about ${CUSTOM}`, hints: [CUSTOM] },
    );
    await w.send(id);
    expect(w.calls[0].body).toMatchObject({
      title: '[REDACTED] memo',
      content: 'key [GITHUB_PAT_REDACTED] and [REDACTED]',
      note: 'about [REDACTED]',
      hints: ['[REDACTED]'],
    });
  });

  it('the fingerprint is the SHA-256 of the redacted body, without the idempotency key', async () => {
    const w = world();
    w.settings.rules.redactCustom = [CUSTOM];
    const id = await w.request({ ...ARTICLE, content: CUSTOM });
    const c = (await w.captures.get(id))!;
    await w.send(id);
    const { idempotency_key: _, ...body } = w.calls[0].body;
    expect(c.fingerprint).toBe(await fingerprint(JSON.stringify({ method: 'capturePage', body })));
  });
});

describe('local dedupe', () => {
  it('a re-clip of the same content within 60 s answers the earlier capture', async () => {
    const w = world();
    const a = await w.request(SEL_A);
    w.clock.advance(DEDUPE_WINDOW_MS - 1);
    const b = await w.request(SEL_A);
    expect(b).toBe(a);
    expect(await w.captures.list()).toHaveLength(1);
  });

  it('after 60 s the same content stages a new capture', async () => {
    const w = world();
    const a = await w.request(SEL_A);
    w.clock.advance(DEDUPE_WINDOW_MS);
    const b = await w.request(SEL_A);
    expect(b).not.toBe(a);
    expect(await w.captures.list()).toHaveLength(2);
  });

  it('a re-clip with another note is another capture', async () => {
    const w = world();
    const a = await w.request(SEL_A, { note: 'one' });
    const b = await w.request(SEL_A, { note: 'two' });
    expect(b).not.toBe(a);
  });

  it('the same quote at another place on the page is another capture', async () => {
    const w = world();
    const a = await w.request(SEL_A);
    const b = await w.request({ ...SEL_A, anchor: { ...SEL_A.anchor!, prefix: 'elsewhere ' } });
    expect(b).not.toBe(a);
  });

  it('dedupes an already sent capture too: no second post', async () => {
    const w = world();
    const a = await w.request(SEL_A);
    await w.send(a);
    expect(await w.request(SEL_A)).toBe(a);
    expect(w.calls).toHaveLength(1);
  });

  it('does not dedupe across servers', async () => {
    const w = world();
    const a = await w.request(SEL_A);
    w.settings.serverUrl = 'https://other.test';
    expect(await w.request(SEL_A)).not.toBe(a);
  });
});

describe('refused before the tab is touched', () => {
  /** Nothing made ready, extracted, stored or sent. */
  async function expectUntouched(w: World) {
    expect(w.ensured).toEqual([]);
    expect(w.extracted).toEqual([]);
    expect(await w.captures.list()).toEqual([]);
    expect(w.calls).toEqual([]);
  }

  async function refusal(w: World, page: ExtractResult = ARTICLE) {
    const err = await w.request(page).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(CaptureRefused);
    expect((err as Error).name).toBe('CaptureRefused');
    return err as CaptureRefused;
  }

  it('an incognito tab: CaptureRefused, nothing stored, nothing sent', async () => {
    const w = world();
    w.tabFacts.set(1, { url: ARTICLE.url, incognito: true });
    expect((await refusal(w)).reason).toBe('incognito');
    await expectUntouched(w);
  });

  it('a page on the configured server: CaptureRefused, nothing stored, nothing sent', async () => {
    const w = world();
    w.tabFacts.set(1, { url: `${SERVER}/s/abc123`, incognito: false });
    expect((await refusal(w, { ...ARTICLE, url: `${SERVER}/s/abc123` })).reason).toBe('server');
    await expectUntouched(w);
  });

  it.each([['chrome://settings/'], ['file:///home/me/notes.txt'], ['about:blank'], [undefined]])(
    'a tab at %s (not http/https, or not readable): CaptureRefused, nothing stored, nothing sent',
    async (url) => {
      const w = world();
      w.tabFacts.set(1, { url, incognito: false });
      expect((await refusal(w)).reason).toBe('scheme');
      await expectUntouched(w);
    },
  );

  it('the refusal message names no URL', async () => {
    const w = world();
    w.tabFacts.set(1, { url: `${SERVER}/s/secret-share`, incognito: false });
    expect((await refusal(w)).message).not.toMatch(/secret-share|kb\.test/);
  });
});

describe('the page URL comes from the tab, not the content answer', () => {
  it('stages the URL the browser reports for the tab', async () => {
    const w = world();
    w.tabFacts.set(1, { url: 'https://example.com/post?id=7', incognito: false });
    const id = await w.request(ARTICLE);
    const c = await w.captures.get(id);
    expect(c?.url).toBe('https://example.com/post?id=7');
    expect(c?.sourceKey).toBe(await sourceKey('page', 'https://example.com/post?id=7'));
  });

  it('a content answer from another origin: CaptureRefused, nothing staged, nothing sent', async () => {
    const w = world();
    w.tabFacts.set(1, { url: 'https://example.com/post', incognito: false });
    const err = await w.request({ ...ARTICLE, url: 'https://other.test/post' }).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(CaptureRefused);
    expect((err as CaptureRefused).reason).toBe('origin');
    expect(await w.captures.list()).toEqual([]);
    expect(w.calls).toEqual([]);
  });

  it('a page the domain lists refuse, by the tab URL: CaptureOff before the tab is made ready', async () => {
    const w = world();
    w.settings.rules.domainDeny = ['blocked.test'];
    w.tabFacts.set(1, { url: 'https://blocked.test/post', incognito: false });
    await expect(w.request(ARTICLE)).rejects.toBeInstanceOf(CaptureOff);
    expect(w.ensured).toEqual([]);
    expect(await w.captures.list()).toEqual([]);
    expect(w.calls).toEqual([]);
  });
});

describe('grant denied', () => {
  it('a denied page the domain lists refuse: CaptureOff, no record stored', async () => {
    const w = world();
    w.settings.rules.domainDeny = ['example.com'];
    w.tabs.deny = new GrantDenied();
    await expect(w.request(ARTICLE)).rejects.toBeInstanceOf(CaptureOff);
    expect(await w.captures.list()).toEqual([]);
    expect(w.calls).toEqual([]);
  });

  it('records the capture as rejected with a clear reason, keeping only the origin; no extraction, nothing sent', async () => {
    const w = world();
    w.tabs.deny = new GrantDenied();
    const id = await w.request(ARTICLE, { profile: 'work', note: 'n' });
    expect(await w.captures.get(id)).toMatchObject({
      state: 'rejected',
      error: GRANT_DENIED,
      kind: 'page',
      url: 'https://example.com',
      serverOrigin: SERVER,
    });
    expect(GRANT_DENIED).toMatch(/not granted/);
    expect(w.extracted).toEqual([]);
    expect(w.calls).toEqual([]);
  });

  it('a denied capture is not retried', async () => {
    const w = world();
    w.tabs.deny = new GrantDenied();
    const id = await w.request(ARTICLE);
    await expect(w.worker.retry(id)).rejects.toThrow(GRANT_DENIED);
    await w.jobs.settled();
    expect(w.calls).toEqual([]);
  });

  it('a tab the worker cannot prepare yet is no capture: the refusal passes through', async () => {
    const w = world();
    const err = new NotImplemented('capture: content script in tab');
    w.tabs.ensure = async () => {
      throw err;
    };
    await expect(w.request(ARTICLE)).rejects.toBe(err);
    expect(await w.captures.list()).toEqual([]);
  });
});

describe('staging and submit', () => {
  it('a request only stages: pending, not counted, nothing sent until Capture N', async () => {
    const w = world();
    const id = await w.request(ARTICLE);
    await w.jobs.settled();
    expect((await w.captures.get(id))?.state).toBe('pending');
    expect(await w.limit.used(SERVER)).toBe(0);
    expect(w.calls).toEqual([]);
    await w.send(id);
    expect((await w.captures.get(id))?.state).toBe('sent');
    expect(await w.limit.used(SERVER)).toBe(1);
  });

  it('a batch over the daily limit is refused whole with LimitReached; all stay pending', async () => {
    const w = world();
    w.setDailyLimit(1);
    const a = await w.request(ARTICLE);
    const b = await w.request(SEL_A);
    const err = await w.worker.submit([a, b]).catch((e: unknown) => e);
    expect(isLimitReached(err)).toBe(true);
    expect((err as Error).message).toBe(
      `Daily capture limit reached for ${SERVER}: 1 of 1 left today. Nothing was sent.`,
    );
    await w.jobs.settled();
    expect(w.calls).toEqual([]);
    expect((await w.captures.list()).map((c) => c.state)).toEqual(['pending', 'pending']);
  });

  it('manual retry of a rejected capture sends it again with the same idempotency key', async () => {
    const w = world();
    // Staged while allowed, refused at send time by a list changed since.
    const id = await w.request(ARTICLE);
    w.settings.rules.domainDeny = ['example.com'];
    await w.send(id);
    expect((await w.captures.get(id))?.state).toBe('rejected');
    w.settings.rules.domainDeny = [];
    await w.worker.retry(id);
    await w.jobs.settled();
    expect(w.calls).toHaveLength(1);
    expect(w.calls[0].body.idempotency_key).toBe(await keyOf(w, id));
  });

  it('list answers every capture, oldest first', async () => {
    const w = world();
    const a = await w.request(ARTICLE);
    w.clock.advance(1);
    const b = await w.request(SEL_A);
    expect((await w.worker.list()).map((c) => c.id)).toEqual([a, b]);
  });
});

describe('the exact redaction text never leaves the worker', () => {
  it('not in requests, logs or error text', async () => {
    const logged: unknown[] = [];
    const spies = (['log', 'info', 'warn', 'error', 'debug'] as const).map((m) =>
      jest.spyOn(console, m).mockImplementation((...a: unknown[]) => void logged.push(...a)),
    );
    try {
      const w = world();
      w.settings.rules.redactCustom = [CUSTOM];
      const page = { ...ARTICLE, title: CUSTOM, content: `${CUSTOM} body` };
      const errors: unknown[] = [];
      const id = await w.request(page, { note: CUSTOM, hints: [CUSTOM] });
      await w.send(id);
      // Refusals: limit, domain lists, grant.
      w.setDailyLimit(1);
      const other = await w.request({ ...SEL_A, selection: CUSTOM });
      errors.push(await w.worker.submit([other]).catch((e: unknown) => e));
      w.settings.rules.domainDeny = ['example.com'];
      errors.push(await w.request({ ...SEL_B, selection: `${CUSTOM} again` }).catch((e: unknown) => e));
      w.settings.rules.domainDeny = [];
      w.tabs.deny = new GrantDenied();
      const denied = await w.request({ ...SEL_B, selection: CUSTOM }, { note: CUSTOM });

      const errorText = errors.map((e) => `${(e as Error).name}: ${(e as Error).message}`).join('\n');
      expect(errors.every((e) => e instanceof Error)).toBe(true);
      expect(errorText).not.toContain(CUSTOM);
      expect((await w.captures.get(denied))?.error).not.toContain(CUSTOM);
      expect(JSON.stringify(w.calls)).not.toContain(CUSTOM);
      expect(JSON.stringify(logged)).not.toContain(CUSTOM);
    } finally {
      for (const s of spies) s.mockRestore();
    }
  });
});

describe('readCaptureSettings', () => {
  const store = <T>(value: T): Store<T> => ({ ready: Promise.resolve(), get: () => value, set: async () => undefined });
  const rules = {
    domainAllow: store<string[]>([]),
    domainDeny: store(['x.test']),
    redactEnabled: store(true),
    redactCustom: store<string[]>([]),
  };

  it('reads the server in effect, the defaults and the outbound rules', async () => {
    await expect(
      readCaptureSettings({
        serverUrl: store('https://kb.example/'),
        defaultServerUrl: 'http://localhost:8080',
        defaultProfile: store('work'),
        defaultPipeline: store(''),
        rules,
      }),
    ).resolves.toEqual({
      serverUrl: 'https://kb.example',
      defaultProfile: 'work',
      defaultPipeline: '',
      rules: { domainAllow: [], domainDeny: ['x.test'], redactEnabled: true, redactCustom: [] },
    });
  });

  it('falls back to the build default for an unusable saved server URL', async () => {
    const s = await readCaptureSettings({
      serverUrl: store('javascript:alert(1)'),
      defaultServerUrl: 'http://localhost:8080',
      defaultProfile: store(''),
      defaultPipeline: store(''),
      rules,
    });
    expect(s.serverUrl).toBe('http://localhost:8080');
  });
});

describe('capture request: stance and mentions (FR-5, FR-16)', () => {
  it('sends the picked stance as the typed value, on every kind', async () => {
    const w = world();
    const a = await w.request(ARTICLE, { stance: 'agree' });
    const b = await w.request(SEL_A, { stance: 'lean-disagree' });
    const c = await w.request(ELEMENT, { stance: 'neutral' });
    await w.send(a, b, c);
    expect(w.calls.map((x) => x.body.stance)).toEqual(['agree', 'lean-disagree', 'neutral']);
  });

  it('sends no stance unless one was picked', async () => {
    const w = world();
    const a = await w.request(ARTICLE);
    const b = await w.request(SEL_A);
    const c = await w.request(ELEMENT);
    await w.send(a, b, c);
    for (const call of w.calls) expect(call.body).not.toHaveProperty('stance');
  });

  it('a re-capture of the same page with a new stance is a new capture with the same source_key', async () => {
    const w = world();
    const a = await w.request(ARTICLE, { stance: 'agree' });
    const b = await w.request(ARTICLE, { stance: 'disagree' });
    expect(b).not.toBe(a);
    await w.send(a, b);
    expect(w.calls.map((x) => x.body.stance)).toEqual(['agree', 'disagree']);
    expect(w.calls[1].body.source_key).toBe(w.calls[0].body.source_key);
    expect(w.calls[0].body.source_key).toBe(await sourceKey('page', ARTICLE.url));
  });

  it('a value outside the five stances: refused, nothing staged', async () => {
    const w = world();
    const err = await w.request(ARTICLE, { stance: 'maybe' as never }).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(Error);
    expect(await w.captures.list()).toHaveLength(0);
  });

  it('keeps the mentions on the staged capture; capture bodies carry none (the routes have no such field)', async () => {
    const w = world();
    const a = await w.request(ARTICLE, { mentions: ['@project.ctxt'] });
    expect((await w.captures.get(a))!.mentions).toEqual(['@project.ctxt']);
    await w.send(a);
    expect(w.calls[0].body).not.toHaveProperty('mentions');
  });

  it('a mention that is not @ns.name: refused, nothing staged', async () => {
    const w = world();
    const err = await w.request(ARTICLE, { mentions: ['@Nope'] }).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(Error);
    expect(await w.captures.list()).toHaveLength(0);
  });
});
