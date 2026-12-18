/** @jest-environment node */
/**
 * Capture orchestration in the worker: a gesture's tab is made ready, its
 * content script extracts, the worker stages a pending capture, and
 * "Capture N" sends it through the real job runtime and API client to a
 * fake server. Every body is asserted as posted.
 */
import { createBus, createMemoryHub, createMemoryTransport } from '@exo/messaging';
import { createFakeAlarms, createFakeClock, createMemoryStorageAdapter, type FakeClock } from '@exo/testing';
import { createApiClient } from '../api/client';
import type { ExtractKind, ExtractResult } from '../content/protocol';
import { createCaptureJobs, type CaptureJobs } from '../jobs/registry';
import { createCaptureStore, GRANT_DENIED, MAX_CAPTURE_ELEMENTS, type CaptureStore, type Stance } from '../models/captures';
import { MAX_ELEMENT_LABEL, MAX_SELECTOR_BYTES } from '../models/selection-draft';
import { DAILY_CAPTURE_LIMIT } from '../models/daily-limit';
import { CaptureOff, CaptureRefused, type OutboundRules } from '../models/outbound';
import type { PickedProfile } from '../server-change';
import { NotImplemented, PickerIdle, isLimitReached, type CaptureMeta } from '../services/contracts';
import { fingerprint, normalizeUrl, sourceKey } from '../url/normalize';
import { lookupQuery, lookupTerms, lookupUrl } from './lookup';
import {
  MAX_ANCHOR_EXACT_BYTES,
  MAX_NOTE_BYTES,
  MAX_SELECTION_BYTES,
  MAX_TITLE_CHARS,
} from '../models/selection-draft';
import { MAX_MARKDOWN_BYTES } from '../models/markdown';
import {
  CaptureWorker,
  DEDUPE_WINDOW_MS,
  GrantDenied,
  PENDING_CAPTURE_LIMIT,
  PICK_IDLE_MS,
  PICK_PREVIEW_CHARS,
  StagingFull,
  readCaptureSettings,
  readHighlightStance,
  type CaptureSettings,
  type TabFacts,
} from './capture';
import { DraftTooLarge, type SelectionDraft } from './page-staging';
import type { Store } from './settings';
import { SERVER, world, type World } from './testing/capture-world';
import { memoryGuarded } from './testing/storage';

function memoryStore<T>(initial: T): Store<T> & { value: T } {
  const s = { value: initial, ready: Promise.resolve(), get: () => s.value, set: async (v: T) => void (s.value = v) };
  return s;
}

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


async function keyOf(w: World, id: string) {
  return (await w.captures.get(id))!.idempotencyKey;
}

describe('capture request: one body per kind, as posted', () => {
  it('page: markdown and title from the readable page, no pipeline, auth_state unknown', async () => {
    const w = world();
    w.settings.profile = 'work';
    const id = await w.request(ARTICLE, { hints: ['go'], note: 'read later' });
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

  it('page from a URL with tracking keys and a fragment: counted by the lookup for its canonical URL, through source_key', async () => {
    const w = world();
    const raw = 'https://Example.com/post/?utm_source=feed&id=7#comments';
    const canon = lookupUrl(raw)!;
    w.tabFacts.set(1, { url: raw, incognito: false });
    const id = await w.request({ ...ARTICLE, url: normalizeUrl(raw) });
    await w.send(id);
    const body = w.calls[0].body;
    const [bySource, byKey] = lookupTerms(lookupQuery(canon));
    // A capture keeps the URL the browser reported (ADR-092 rule 8): the source term misses it...
    expect(body.url).toBe(raw);
    expect(body.url).not.toBe(bySource);
    // ...and the source_key term, the canonical URL, finds it.
    expect(body.source_key).toBe('https://example.com/post?id=7');
    expect(body.source_key).toBe(byKey);
  });

  it('selection from that URL: not counted by the lookup for its canonical URL', async () => {
    const w = world();
    const raw = 'https://Example.com/post/?utm_source=feed&id=7#comments';
    w.tabFacts.set(1, { url: raw, incognito: false });
    const id = await w.request({ ...SEL_A, url: normalizeUrl(raw) });
    await w.send(id);
    const body = w.calls[0].body;
    const terms = lookupTerms(lookupQuery(lookupUrl(raw)!));
    expect(body.source_key).toMatch(/^https:\/\/example\.com\/post\?id=7#sel:[0-9a-f]{16}$/);
    expect(terms).not.toContain(body.source_key);
    expect(terms).not.toContain(body.url);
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
          elements: [{ selector: 'main > table:nth-of-type(1)', content: ELEMENT.content }],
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
  it('the profile is the one the worker stamps; one the caller names is ignored', async () => {
    const w = world();
    w.settings.profile = 'research';
    const a = await w.request(ARTICLE);
    const b = await w.request(SEL_A, { profile: 'work' } as CaptureMeta);
    await w.send(a, b);
    expect(w.calls.map((x) => x.body.profile)).toEqual(['research', 'research']);
  });

  it('refuses before the tab is touched while the profile or the pipeline cannot be known', async () => {
    const w = world();
    w.settings.profile = null;
    await expect(w.request(ARTICLE)).rejects.toMatchObject({ kind: 'settings-unavailable', field: 'defaultProfile' });
    w.settings.profile = '';
    w.settings.pipeline = null;
    await expect(w.request(SEL_A)).rejects.toMatchObject({ kind: 'settings-unavailable', field: 'defaultPipeline' });
    expect(w.ensured).toEqual([]);
    expect(await w.captures.list()).toEqual([]);
  });

  it('the default pipeline from options wins over host routing, for every kind', async () => {
    const w = world();
    w.settings.pipeline = 'text.custom';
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

  it('suggestions feedback is staged with the capture; no body carries it while the switch is off', async () => {
    const w = world();
    const fb = [
      { value: 'go', kind: 'tag' as const, accepted: true },
      { value: '@person.ada', kind: 'mention' as const, accepted: false },
    ];
    const id = await w.request(ARTICLE, { suggestionsFeedback: fb });
    expect(w.calls).toEqual([]);
    expect((await w.captures.get(id))?.suggestionsFeedback).toEqual(fb);
    await w.send(id);
    expect(w.calls).toHaveLength(1);
    expect(w.calls[0].body).not.toHaveProperty('suggestions_feedback');
  });

  it.each([
    ['not a list', 'go'],
    ['a bad kind', [{ value: 'go', kind: 'topic', accepted: true }]],
    ['an empty value', [{ value: '', kind: 'tag', accepted: true }]],
    ['no decision', [{ value: 'go', kind: 'tag' }]],
    ['over 100 items', Array.from({ length: 101 }, (_, i) => ({ value: `t${i}`, kind: 'tag', accepted: true }))],
  ])('suggestions feedback that is %s is refused before anything is stored', async (_n, fb) => {
    const w = world();
    await expect(w.request(ARTICLE, { suggestionsFeedback: fb } as unknown as CaptureMeta)).rejects.toBeInstanceOf(TypeError);
    expect(await w.captures.list()).toEqual([]);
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

  it.each([['chrome://settings/'], ['file:///home/me/notes.txt'], ['about:blank']])(
    'a tab at %s (not http/https): CaptureRefused, nothing stored, nothing sent',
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

describe('URL withheld until host access: refused after ensure, before extract', () => {
  const WITHHELD: TabFacts = { url: undefined, incognito: false };

  /** Made ready, but nothing extracted, stored or sent. */
  async function expectNotRead(w: World) {
    expect(w.ensured).toEqual([1]);
    expect(w.extracted).toEqual([]);
    expect(await w.captures.list()).toEqual([]);
    expect(w.calls).toEqual([]);
  }

  async function reasonOf(w: World, page: ExtractResult = ARTICLE) {
    const err = await w.request(page).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(CaptureRefused);
    return (err as CaptureRefused).reason;
  }

  it('incognito is always readable: refused before ensure, even with the URL withheld', async () => {
    const w = world();
    w.tabFacts.set(1, { url: undefined, incognito: true });
    expect(await reasonOf(w)).toBe('incognito');
    expect(w.ensured).toEqual([]);
    expect(w.extracted).toEqual([]);
  });

  it('a page on the configured server, readable only once granted: refused before extract', async () => {
    const w = world();
    w.tabFacts.set(1, WITHHELD);
    w.factsAfterEnsure.set(1, { url: `${SERVER}/s/abc123`, incognito: false });
    expect(await reasonOf(w, { ...ARTICLE, url: `${SERVER}/s/abc123` })).toBe('server');
    await expectNotRead(w);
  });

  it.each([['chrome://settings/'], ['about:blank'], [undefined]])(
    'a tab at %s once granted (not http/https, or still withheld): refused before extract',
    async (url) => {
      const w = world();
      w.tabFacts.set(1, WITHHELD);
      w.factsAfterEnsure.set(1, { url, incognito: false });
      expect(await reasonOf(w)).toBe('scheme');
      await expectNotRead(w);
    },
  );

  it('a page the domain lists refuse, readable only once granted: CaptureOff before extract', async () => {
    const w = world();
    w.settings.rules.domainDeny = ['blocked.test'];
    w.tabFacts.set(1, WITHHELD);
    w.factsAfterEnsure.set(1, { url: 'https://blocked.test/post', incognito: false });
    await expect(w.request({ ...ARTICLE, url: 'https://blocked.test/post' })).rejects.toBeInstanceOf(CaptureOff);
    await expectNotRead(w);
  });

  it('readable only once granted, and allowed: staged with the URL the browser reports then', async () => {
    const w = world();
    w.tabFacts.set(1, WITHHELD);
    w.factsAfterEnsure.set(1, { url: 'https://example.com/post?id=7', incognito: false });
    const c = await w.captures.get(await w.request(ARTICLE));
    expect(c?.url).toBe('https://example.com/post?id=7');
    expect(w.extracted).toHaveLength(1);
  });

  it('a tab that moved to another origin while access was granted: refused before extract', async () => {
    const w = world();
    w.tabFacts.set(1, { url: 'https://example.com/post', incognito: false });
    w.factsAfterEnsure.set(1, { url: 'https://other.test/post', incognito: false });
    expect(await reasonOf(w, { ...ARTICLE, url: 'https://other.test/post' })).toBe('origin');
    await expectNotRead(w);
  });

  it('a tab that moved within its origin: staged with the URL it is at now', async () => {
    const w = world();
    w.tabFacts.set(1, { url: 'https://example.com/post', incognito: false });
    w.factsAfterEnsure.set(1, { url: 'https://example.com/other', incognito: false });
    const c = await w.captures.get(await w.request(ARTICLE));
    expect(c?.url).toBe('https://example.com/other');
  });

  it('grant denied with the URL withheld throughout: refused, no record kept', async () => {
    const w = world();
    w.tabFacts.set(1, WITHHELD);
    w.tabs.deny = new GrantDenied();
    expect(await reasonOf(w)).toBe('scheme');
    expect(await w.captures.list()).toEqual([]);
    expect(w.extracted).toEqual([]);
  });

  it('a readable page is still refused before ensure, so no grant is asked for it', async () => {
    const w = world();
    w.tabFacts.set(1, { url: `${SERVER}/ui`, incognito: false });
    expect(await reasonOf(w)).toBe('server');
    expect(w.ensured).toEqual([]);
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
    w.settings.profile = 'work';
    const id = await w.request(ARTICLE, { note: 'n' });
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

  it('retry of a capture the server failed, with no capture left today, is refused with LimitReached', async () => {
    const w = world();
    w.setDailyLimit(1);
    const id = await w.request(ARTICLE);
    await w.send(id);
    const jobId = (await w.captures.get(id))!.jobId!;
    await w.captures.settleJob(SERVER, jobId, { status: 'failed', error: 'pipeline broke' });
    const err = await w.worker.retry(id).catch((e: unknown) => e);
    expect(isLimitReached(err)).toBe(true);
    expect((err as Error).message).toBe(
      `Daily capture limit reached for ${SERVER}: 0 of 1 left today. Nothing was sent.`,
    );
    await w.jobs.settled();
    expect(w.calls).toHaveLength(1);
    expect((await w.captures.get(id))?.state).toBe('failed');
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
  const stores = (over: Partial<Record<'serverUrl' | 'defaultProfile' | 'defaultPipeline', string>> = {}, picked: PickedProfile | null = null) => ({
    serverUrl: memoryGuarded('serverUrl', over.serverUrl ?? 'https://kb.example'),
    defaultProfile: memoryGuarded('defaultProfile', over.defaultProfile ?? 'work'),
    defaultPipeline: memoryGuarded('defaultPipeline', over.defaultPipeline ?? ''),
    activeProfile: memoryStore<PickedProfile | null>(picked),
    rules: {
      domainAllow: memoryGuarded<string[]>('domainAllow', []),
      domainDeny: memoryGuarded('domainDeny', ['x.test']),
      redactPreset: memoryGuarded('redactPreset', 'default' as const),
      redactCustom: memoryGuarded<string[]>('redactCustom', []),
    },
  });

  it('reads the saved server, the stamped profile, the default pipeline and the outbound rules', async () => {
    await expect(readCaptureSettings(stores({ defaultProfile: ' work ' }))).resolves.toEqual({
      serverUrl: 'https://kb.example',
      profile: 'work',
      pipeline: '',
      rules: { domainAllow: [], domainDeny: ['x.test'], redactPreset: 'default' as const, redactCustom: [] },
    });
  });

  it("takes the session's pick on this server over the options default", async () => {
    await expect(readCaptureSettings(stores({}, { slug: 'research', serverOrigin: 'https://kb.example' }))).resolves.toMatchObject({
      profile: 'research',
    });
    await expect(readCaptureSettings(stores())).resolves.toMatchObject({ profile: 'work' });
  });

  it('ignores a session profile picked on another server: the options default applies', async () => {
    await expect(
      readCaptureSettings(stores({}, { slug: 'client-acme', serverOrigin: 'https://other.example' })),
    ).resolves.toMatchObject({ profile: 'work' });
  });

  it('refuses while the server setting cannot be read: never a build default', async () => {
    const s = stores();
    s.serverUrl.cause = 'invalid';
    await expect(readCaptureSettings(s)).rejects.toMatchObject({ kind: 'settings-unavailable', field: 'serverUrl' });
  });

  it('gives no profile or pipeline (null) for an unreadable default, so the stamp refuses; a pick still stands', async () => {
    const s = stores();
    s.defaultProfile.cause = 'unreadable';
    s.defaultPipeline.cause = 'invalid';
    await expect(readCaptureSettings(s)).resolves.toMatchObject({ profile: null, pipeline: null });
    s.activeProfile.value = { slug: 'research', serverOrigin: 'https://kb.example' };
    await expect(readCaptureSettings(s)).resolves.toMatchObject({ profile: 'research' });
  });
});

describe('capture request: stance and mentions', () => {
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

  it('keeps the mentions on the staged capture and sends them on the capture body', async () => {
    const w = world();
    const a = await w.request(ARTICLE, { mentions: ['@project.ctxt'] });
    expect((await w.captures.get(a))!.mentions).toEqual(['@project.ctxt']);
    await w.send(a);
    expect(w.calls[0].body).toMatchObject({ mentions: ['@project.ctxt'] });
  });

  it('a mention that is not @ns.name: refused, nothing staged', async () => {
    const w = world();
    const err = await w.request(ARTICLE, { mentions: ['@Nope'] }).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(Error);
    expect(await w.captures.list()).toHaveLength(0);
  });
});

describe('stance', () => {
  it('is sent as the typed value, on every kind', async () => {
    const w = world();
    const a = await w.request(ARTICLE, { stance: 'lean-disagree' });
    const b = await w.request(SEL_A, { stance: 'agree' });
    const c = await w.request(ELEMENT, { stance: 'neutral' });
    await w.send(a, b, c);
    expect(w.calls.map((x) => x.body.stance)).toEqual(['lean-disagree', 'agree', 'neutral']);
  });

  it('unset unless the gesture carries one: no stance key, whatever the kind', async () => {
    const w = world();
    const ids = [await w.request(ARTICLE), await w.request(SEL_A), await w.request(ELEMENT)];
    await w.send(...ids);
    for (const call of w.calls) expect(call.body).not.toHaveProperty('stance');
    for (const id of ids) expect((await w.captures.get(id))?.stance).toBeUndefined();
  });

  it('a value outside the five: refused, nothing staged', async () => {
    const w = world();
    await expect(w.request(ARTICLE, { stance: 'maybe' } as unknown as CaptureMeta)).rejects.toThrow(TypeError);
    expect(await w.captures.list()).toEqual([]);
  });

  it('the same passage re-captured with a new stance: same source_key, a new capture, no local dedupe', async () => {
    const w = world();
    const a = await w.request(SEL_A, { stance: 'agree' });
    const b = await w.request(SEL_A, { stance: 'disagree' });
    expect(b).not.toBe(a);
    await w.send(a, b);
    expect(w.calls.map((x) => x.body.stance)).toEqual(['agree', 'disagree']);
    expect(w.calls[1].body.source_key).toBe(w.calls[0].body.source_key);
  });
});

describe('stageSelection: staging from the in-page card', () => {
  const FROM = { tabId: 3, url: 'https://example.com/post#intro' };
  const DRAFT: SelectionDraft = {
    selection: 'first quote',
    title: 'A post',
    anchor: { exact: 'first quote', prefix: 'before ', suffix: ' after' },
    stance: 'lean-agree',
    note: '  my note  ',
  };

  function at(w: World, url: string | undefined, incognito = false, tabId = FROM.tabId) {
    w.tabFacts.set(tabId, { url, incognito });
  }

  it('stages a pending selection bound to the server: URL from the tab, typed stance, note, anchor', async () => {
    const w = world();
    at(w, 'https://example.com/post?id=7');
    const { captureId } = await w.worker.stageSelection(FROM, DRAFT);
    const c = (await w.captures.get(captureId))!;
    expect(c).toMatchObject({
      kind: 'selection',
      state: 'pending',
      url: 'https://example.com/post?id=7',
      title: 'A post',
      stance: 'lean-agree',
      note: 'my note',
      hints: [],
      anchor: DRAFT.anchor,
      serverOrigin: SERVER,
      sourceKey: await sourceKey('selection', 'https://example.com/post?id=7', 'first quote'),
    });
    expect(await w.captures.body(captureId)).toBe('first quote');
    // Staging never touches the tab or its content script.
    expect(w.ensured).toEqual([]);
    expect(w.extracted).toEqual([]);
  });

  it('sends nothing and counts nothing until Capture N; then the typed stance, no anchor', async () => {
    const w = world();
    at(w, 'https://example.com/post');
    const { captureId } = await w.worker.stageSelection(FROM, DRAFT);
    await w.jobs.settled();
    expect(w.calls).toEqual([]);
    expect(await w.limit.used(SERVER)).toBe(0);
    await w.send(captureId);
    expect(w.calls).toEqual([
      {
        path: '/api/v1/capture/selection',
        body: {
          url: 'https://example.com/post',
          title: 'A post',
          selection: 'first quote',
          note: 'my note',
          stance: 'lean-agree',
          auth_state: 'unknown',
          source_key: await sourceKey('selection', 'https://example.com/post', 'first quote'),
          idempotency_key: await keyOf(w, captureId),
        },
      },
    ]);
    for (const k of ['anchor', 'exact', 'prefix', 'suffix']) expect(JSON.stringify(w.calls)).not.toContain(`"${k}"`);
    expect(await w.limit.used(SERVER)).toBe(1);
  });

  it('counted against the same daily limit per server origin: a batch past it is refused whole', async () => {
    const w = world();
    at(w, 'https://example.com/post');
    w.setDailyLimit(1);
    const a = (await w.worker.stageSelection(FROM, DRAFT)).captureId;
    const b = (await w.worker.stageSelection(FROM, { ...DRAFT, selection: 'second quote' })).captureId;
    const err = await w.worker.submit([a, b]).catch((e: unknown) => e);
    expect(isLimitReached(err)).toBe(true);
    await w.jobs.settled();
    expect(w.calls).toEqual([]);
  });

  it('hints a page sends never reach the stored capture or the outbound request', async () => {
    const w = world();
    at(w, 'https://example.com/post');
    const planted = { ...DRAFT, hints: ['planted-tag', 'other'] } as SelectionDraft;
    const { captureId } = await w.worker.stageSelection(FROM, planted);
    expect((await w.captures.get(captureId))?.hints).toEqual([]);
    await w.send(captureId);
    expect(w.calls[0].body).not.toHaveProperty('hints');
    expect(JSON.stringify(w.calls)).not.toContain('planted-tag');
  });

  it('a card stage and a gesture stage of the same passage share one source key: the server keeps one object', async () => {
    // Server side, a keyed repeat lands on the stored object without a new
    // run: internal/server/http/handlers_capture_repeat_test.go
    // (TestCapture_KeyedRepeatAppliesSubmission, TestCapture_KeyedRepeatAppliesStance).
    const w = world();
    at(w, SEL_A.url);
    const card = (await w.worker.stageSelection(FROM, { ...DRAFT, selection: SEL_A.selection!, stance: 'agree' })).captureId;
    w.pages.set(FROM.tabId, SEL_A);
    const gesture = (await w.worker.request({ kind: 'selection', tabId: FROM.tabId, meta: {} })).captureId;
    expect(gesture).not.toBe(card);
    const [a, b] = [(await w.captures.get(card))!, (await w.captures.get(gesture))!];
    expect(a.sourceKey).toBe(b.sourceKey);
    await w.send(card, gesture);
    expect(w.calls.map((c) => c.body.source_key)).toEqual([a.sourceKey, a.sourceKey]);
  });

  it('a tab or URL inside the draft is never read', async () => {
    const w = world();
    at(w, 'https://example.com/post');
    at(w, 'https://bank.example/account', false, 99);
    const spoofed = { ...DRAFT, tabId: 99, url: 'https://bank.example/account' } as SelectionDraft;
    const { captureId } = await w.worker.stageSelection(FROM, spoofed);
    const c = (await w.captures.get(captureId))!;
    expect(c.url).toBe('https://example.com/post');
    expect(JSON.stringify(c)).not.toContain('bank.example');
  });

  it('no stance picked: none staged, none sent', async () => {
    const w = world();
    at(w, 'https://example.com/post');
    const { captureId } = await w.worker.stageSelection(FROM, { ...DRAFT, stance: null });
    expect((await w.captures.get(captureId))?.stance).toBeUndefined();
    await w.send(captureId);
    expect(w.calls[0].body).not.toHaveProperty('stance');
  });

  it('profile as for clips (the session pick, else the options default); the card picks none', async () => {
    const w = world();
    w.settings.profile = 'research';
    at(w, 'https://example.com/post');
    const { captureId } = await w.worker.stageSelection(FROM, DRAFT);
    expect((await w.captures.get(captureId))?.profile).toBe('research');
  });

  it('a profile in the draft is dropped, the options default included', async () => {
    const w = world();
    w.settings.profile = 'research';
    at(w, 'https://example.com/post');
    const named = { ...DRAFT, profile: 'work' } as unknown as SelectionDraft;
    const { captureId } = await w.worker.stageSelection(FROM, named);
    expect((await w.captures.get(captureId))?.profile).toBe('research');
  });

  it('re-staged with a new stance: same source key, another capture', async () => {
    const w = world();
    at(w, 'https://example.com/post');
    const a = (await w.worker.stageSelection(FROM, DRAFT)).captureId;
    const b = (await w.worker.stageSelection(FROM, { ...DRAFT, stance: 'disagree' })).captureId;
    const same = (await w.worker.stageSelection(FROM, { ...DRAFT, stance: 'disagree' })).captureId;
    expect(b).not.toBe(a);
    expect(same).toBe(b);
    expect((await w.captures.get(b))?.sourceKey).toBe((await w.captures.get(a))?.sourceKey);
  });

  describe('refusals stage nothing', () => {
    async function refused(w: World, from = FROM, draft: SelectionDraft = DRAFT) {
      const err = await w.worker.stageSelection(from, draft).catch((e: unknown) => e);
      expect(await w.captures.list()).toEqual([]);
      expect(w.calls).toEqual([]);
      return err;
    }

    it('an incognito tab', async () => {
      const w = world();
      at(w, 'https://example.com/post', true);
      expect(((await refused(w)) as CaptureRefused).reason).toBe('incognito');
    });

    it('a page on the configured server', async () => {
      const w = world();
      at(w, `${SERVER}/s/abc`);
      expect(((await refused(w, { tabId: 3, url: `${SERVER}/s/abc` })) as CaptureRefused).reason).toBe('server');
    });

    it.each([['chrome://settings/'], ['file:///home/me/a.txt'], ['about:blank'], [undefined]])(
      'a tab at %s',
      async (url) => {
        const w = world();
        at(w, url);
        expect(((await refused(w)) as CaptureRefused).reason).toBe('scheme');
      },
    );

    it('a sender document on another origin than its tab', async () => {
      const w = world();
      at(w, 'https://example.com/post');
      const err = await refused(w, { tabId: 3, url: 'https://ads.other.test/frame' });
      expect((err as CaptureRefused).reason).toBe('origin');
    });

    it.each([['about:blank'], ['about:srcdoc'], ['data:text/html,x']])('a sender document at %s', async (url) => {
      const w = world();
      at(w, 'https://example.com/post');
      expect(((await refused(w, { tabId: 3, url })) as CaptureRefused).reason).toBe('origin');
    });

    it('a page the domain lists refuse', async () => {
      const w = world();
      w.settings.rules.domainDeny = ['example.com'];
      at(w, 'https://example.com/post');
      expect(await refused(w)).toBeInstanceOf(CaptureOff);
    });

    it.each<[string, unknown]>([
      ['an empty selection', { ...DRAFT, selection: '   ' }],
      ['a selection that is not text', { ...DRAFT, selection: 7 }],
      ['a stance outside the five', { ...DRAFT, stance: 'maybe' }],
      ['a note that is not text', { ...DRAFT, note: {} }],
      ['a title that is not text', { ...DRAFT, title: null }],
      ['an anchor with a missing side', { ...DRAFT, anchor: { exact: 'a', prefix: 'b' } }],
      ['an anchor with more context than the card keeps', { ...DRAFT, anchor: { ...DRAFT.anchor, prefix: 'p'.repeat(33) } }],
      ['no draft at all', null],
    ])('%s', async (_, draft) => {
      const w = world();
      at(w, 'https://example.com/post');
      expect(await refused(w, FROM, draft as SelectionDraft)).toBeInstanceOf(TypeError);
    });
  });
});

describe('stageSelection: size limits, checked in the worker', () => {
  const FROM = { tabId: 3, url: 'https://example.com/post' };
  const DRAFT: SelectionDraft = { selection: 'first quote', title: 'A post', stance: null };
  /** `n` UTF-8 bytes of text: two-byte characters, so bytes are counted, not characters. */
  const bytes = (n: number) => 'é'.repeat(Math.floor(n / 2)) + (n % 2 ? 'a' : '');

  it('reuses the payload and anchor limits it shares with the rest of the extension and the server', () => {
    expect(MAX_SELECTION_BYTES).toBe(MAX_MARKDOWN_BYTES);
    expect(MAX_SELECTION_BYTES).toBe(512 * 1024);
    // The server's analyze note limit and stored anchor limit (internal/service, internal/storage).
    expect(MAX_NOTE_BYTES).toBe(2 * 1024 * 1024);
    expect(MAX_ANCHOR_EXACT_BYTES).toBe(16 * 1024);
    expect(MAX_TITLE_CHARS).toBe(1024);
  });

  it('a draft at every limit stages', async () => {
    const w = world();
    w.tabFacts.set(FROM.tabId, { url: FROM.url, incognito: false });
    const at = {
      selection: bytes(MAX_SELECTION_BYTES),
      title: 't'.repeat(MAX_TITLE_CHARS),
      note: bytes(MAX_NOTE_BYTES),
      anchor: { exact: bytes(MAX_ANCHOR_EXACT_BYTES), prefix: 'p', suffix: 's' },
      stance: null,
    };
    await expect(w.worker.stageSelection(FROM, at)).resolves.toEqual({ captureId: expect.any(String) });
  });

  it.each<[string, string, Partial<SelectionDraft>]>([
    ['a selection past 512 KiB', 'selection', { selection: bytes(MAX_SELECTION_BYTES + 1) }],
    ['a title past the limit', 'title', { title: 't'.repeat(MAX_TITLE_CHARS + 1) }],
    ['a note past the limit', 'note', { note: bytes(MAX_NOTE_BYTES + 1) }],
    [
      'an anchor quote past the limit',
      'anchor',
      { anchor: { exact: bytes(MAX_ANCHOR_EXACT_BYTES + 1), prefix: 'p', suffix: 's' } },
    ],
  ])('%s: DraftTooLarge, nothing stored, nothing sent', async (_, field, part) => {
    const w = world();
    w.tabFacts.set(FROM.tabId, { url: FROM.url, incognito: false });
    const err = await w.worker.stageSelection(FROM, { ...DRAFT, ...part }).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(DraftTooLarge);
    expect(err).toMatchObject({ name: 'DraftTooLarge', field });
    expect((err as Error).message).not.toMatch(/é|ttt/);
    expect(await w.captures.list()).toEqual([]);
    await w.jobs.settled();
    expect(w.calls).toEqual([]);
  });

  it('checked before the page is admitted: no setting read for an oversized draft', async () => {
    const w = world();
    w.tabFacts.set(FROM.tabId, { url: FROM.url, incognito: false });
    await expect(w.worker.stageSelection(FROM, { ...DRAFT, selection: bytes(MAX_SELECTION_BYTES + 1) })).rejects.toBeInstanceOf(
      DraftTooLarge,
    );
    expect(w.highlightReads()).toBe(0);
  });
});

describe('selectionDefaults: what the in-page card opens with', () => {
  const FROM = { tabId: 3, url: 'https://example.com/post#intro' };
  const at = (w: World, url: string | undefined, incognito = false) => w.tabFacts.set(FROM.tabId, { url, incognito });

  it('answers the highlight stance from options and whether the caller is the owner, and nothing else', async () => {
    const w = world();
    at(w, 'https://example.com/post');
    w.setHighlightStance('lean-disagree');
    const d = await w.worker.selectionDefaults(FROM);
    expect(d).toStrictEqual({ stance: 'lean-disagree', owner: true, stanceStyle: 'swatch', profile: '' });
    expect(Object.keys(d).sort()).toEqual(['owner', 'profile', 'stance', 'stanceStyle']);
    w.setHighlightStance(null);
    await expect(w.worker.selectionDefaults(FROM)).resolves.toStrictEqual({ stance: null, owner: true, stanceStyle: 'swatch', profile: '' });
  });

  it('answers the stance style from options, read again for each card', async () => {
    const w = world();
    at(w, 'https://example.com/post');
    w.setStanceStyle('face');
    await expect(w.worker.selectionDefaults(FROM)).resolves.toMatchObject({ stanceStyle: 'face' });
    w.setStanceStyle('emoji');
    await expect(w.worker.selectionDefaults(FROM)).resolves.toMatchObject({ stanceStyle: 'emoji' });
  });

  it('owner from the same source the sidebar uses: a restricted principal is not the owner', async () => {
    const w = world();
    at(w, 'https://example.com/post');
    w.setIsOwner(async () => false);
    await expect(w.worker.selectionDefaults(FROM)).resolves.toStrictEqual({ stance: 'neutral', owner: false, stanceStyle: 'swatch', profile: '' });
  });

  it('owner unknown (the server cannot say) answers not the owner', async () => {
    const w = world();
    at(w, 'https://example.com/post');
    w.setIsOwner(async () => Promise.reject(new Error('whoami: 503')));
    await expect(w.worker.selectionDefaults(FROM)).resolves.toStrictEqual({ stance: 'neutral', owner: false, stanceStyle: 'swatch', profile: '' });
  });

  it('owner not answered in time answers not the owner: the card does not wait on the server', async () => {
    const w = world();
    at(w, 'https://example.com/post');
    w.setIsOwner(() => new Promise<boolean>(() => undefined));
    await expect(w.worker.selectionDefaults(FROM)).resolves.toStrictEqual({ stance: 'neutral', owner: false, stanceStyle: 'swatch', profile: '' });
  });

  it('only a strict true is the owner', async () => {
    const w = world();
    at(w, 'https://example.com/post');
    w.setIsOwner(async () => 'yes' as unknown as boolean);
    await expect(w.worker.selectionDefaults(FROM)).resolves.toMatchObject({ owner: false });
  });

  it('the profile captures go into, as staging stamps it (the session pick, else the options default)', async () => {
    const w = world();
    at(w, 'https://example.com/post');
    w.settings.profile = 'research';
    await expect(w.worker.selectionDefaults(FROM)).resolves.toMatchObject({ profile: 'research' });
    // The server's default profile, or one that cannot be read: no name.
    w.settings.profile = '';
    await expect(w.worker.selectionDefaults(FROM)).resolves.toMatchObject({ profile: '' });
    w.settings.profile = null;
    await expect(w.worker.selectionDefaults(FROM)).resolves.toMatchObject({ profile: '' });
  });

  it.each([
    ['too long', 'p'.repeat(129)],
    ['a control character', 'research\u0007'],
    ['not text', 42 as unknown as string],
  ])('a profile name that is %s is not passed on', async (_, name) => {
    const w = world();
    at(w, 'https://example.com/post');
    w.settings.profile = name;
    await expect(w.worker.selectionDefaults(FROM)).resolves.toMatchObject({ profile: '' });
  });

  describe('captured before: when the page was first captured, as the lookups answer it', () => {
    /** The worker's clock for these: 2026-12-18 noon UTC. */
    const TODAY = Date.parse('2026-12-18T12:00:00Z');

    it("asked about the tab's own URL, as the browser reports it, never the sender's", async () => {
      const w = world();
      at(w, 'https://example.com/post');
      w.clock.set(TODAY);
      w.setCapturedBefore(async () => '2026-03-02T10:00:00Z');
      const d = await w.worker.selectionDefaults(FROM);
      expect(d.capturedAt).toBe('2026-03-02T10:00:00Z');
      expect(w.capturedAsks).toEqual(['https://example.com/post']);
    });

    it.each([
      ['up to 5 minutes ahead (a server clock ahead of this one)', '2026-12-18T12:05:00Z'],
      ['2000-01-01, the earliest', '2000-01-01T00:00:00Z'],
    ])('an answer %s is passed on', async (_, at2) => {
      const w = world();
      w.clock.set(TODAY);
      at(w, 'https://example.com/post');
      w.setCapturedBefore(async () => at2);
      expect((await w.worker.selectionDefaults(FROM)).capturedAt).toBe(at2);
    });

    it('no capture of the page (or lookups off, which answer none): no time, no field', async () => {
      const w = world();
      at(w, 'https://example.com/post');
      const d = await w.worker.selectionDefaults(FROM);
      expect('capturedAt' in d).toBe(false);
    });

    it.each([
      ['not a date', 'yesterday'],
      // A date a `Date` reads, past the length any ISO date needs.
    ['too long', 'Wed Mar 18 2026 12:00:00 GMT+0000 (Coordinated Universal Time)'],
      ['not text', 1_700_000_000 as unknown as string],
      ['empty', ''],
      ['more than 5 minutes ahead of this clock', '2026-12-18T12:05:01Z'],
      ['before 2000', '1999-12-31T23:59:59Z'],
    ])('an answer that is %s is dropped', async (_, at2) => {
      const w = world();
      w.clock.set(TODAY);
      at(w, 'https://example.com/post');
      w.setCapturedBefore(async () => at2);
      const d = await w.worker.selectionDefaults(FROM);
      expect('capturedAt' in d).toBe(false);
    });

    it('a lookup that fails or does not answer in time: no time, and the card does not wait', async () => {
      const w = world();
      at(w, 'https://example.com/post');
      w.setCapturedBefore(async () => Promise.reject(new Error('lookup: 503')));
      expect('capturedAt' in (await w.worker.selectionDefaults(FROM))).toBe(false);
      w.setCapturedBefore(() => new Promise<string | null>(() => undefined));
      expect('capturedAt' in (await w.worker.selectionDefaults(FROM))).toBe(false);
    });
  });

  it('stores nothing, touches no tab, sends nothing', async () => {
    const w = world();
    at(w, 'https://example.com/post');
    await w.worker.selectionDefaults(FROM);
    expect(await w.captures.list()).toEqual([]);
    expect(w.ensured).toEqual([]);
    expect(w.extracted).toEqual([]);
    expect(w.calls).toEqual([]);
  });

  describe('a refused page gets the refusal, not the defaults', () => {
    async function refused(w: World, from = FROM) {
      const err = await w.worker.selectionDefaults(from).catch((e: unknown) => e);
      expect(w.highlightReads()).toBe(0);
      expect(w.ownerAsks()).toBe(0);
      expect(w.capturedAsks).toEqual([]);
      return err;
    }

    it('an incognito tab', async () => {
      const w = world();
      at(w, 'https://example.com/post', true);
      expect(((await refused(w)) as CaptureRefused).reason).toBe('incognito');
    });

    it('a page on the configured server', async () => {
      const w = world();
      at(w, `${SERVER}/s/abc`);
      expect(((await refused(w, { tabId: 3, url: `${SERVER}/s/abc` })) as CaptureRefused).reason).toBe('server');
    });

    it.each([['chrome://settings/'], [undefined]])('a tab at %s', async (url) => {
      const w = world();
      at(w, url);
      expect(((await refused(w)) as CaptureRefused).reason).toBe('scheme');
    });

    it('a sender document on another origin than its tab', async () => {
      const w = world();
      at(w, 'https://example.com/post');
      expect(((await refused(w, { tabId: 3, url: 'https://ads.other.test/f' })) as CaptureRefused).reason).toBe('origin');
    });

    it('a page the domain lists refuse', async () => {
      const w = world();
      w.settings.rules.domainDeny = ['example.com'];
      at(w, 'https://example.com/post');
      expect(await refused(w)).toBeInstanceOf(CaptureOff);
    });
  });
});

describe('readHighlightStance', () => {
  it('reads the saved value, null included', async () => {
    await expect(readHighlightStance(memoryGuarded<Stance | null>('defaultHighlightStance', 'agree'))).resolves.toBe('agree');
    await expect(readHighlightStance(memoryGuarded<Stance | null>('defaultHighlightStance', null))).resolves.toBeNull();
  });

  it('a value that cannot be read is the default', async () => {
    const store = memoryGuarded<Stance | null>('defaultHighlightStance', 'agree');
    store.cause = 'invalid';
    await expect(readHighlightStance(store)).resolves.toBe('neutral');
  });
});

describe('staging cap: pending captures per profile and server', () => {
  const FROM = { tabId: 3, url: 'https://example.com/post' };
  const DRAFT: SelectionDraft = { selection: 'one more quote', title: 'A post', stance: null };

  /** Fill the store with `n` pending captures for `profile` on `serverOrigin`, without the worker. */
  async function fill(w: World, n: number, { profile = '', serverOrigin = SERVER } = {}) {
    for (let i = 0; i < n; i++) {
      await w.captures.stage(
        {
          kind: 'selection',
          url: 'https://example.com/post',
          title: 'A post',
          sourceKey: `sk-${profile}-${serverOrigin}-${i}`,
          fingerprint: `fp-${profile}-${serverOrigin}-${i}`,
          hints: [],
          mentions: [],
          ...(profile ? { profile } : {}),
          sittingId: '',
          serverOrigin,
        },
        `q${i}`,
      );
    }
  }

  it('is the daily capture limit: 500, so a long list page fits', () => {
    expect(PENDING_CAPTURE_LIMIT).toBe(DAILY_CAPTURE_LIMIT);
    expect(PENDING_CAPTURE_LIMIT).toBe(500);
  });

  it('the 500th pending capture stages', async () => {
    const w = world();
    await fill(w, PENDING_CAPTURE_LIMIT - 1);
    w.tabFacts.set(FROM.tabId, { url: FROM.url, incognito: false });
    await w.worker.stageSelection(FROM, DRAFT);
    expect((await w.captures.list()).filter((c) => c.state === 'pending')).toHaveLength(PENDING_CAPTURE_LIMIT);
  });

  it.each([
    ['a gesture (request)', (w: World): Promise<unknown> => w.request(SEL_A)],
    [
      'the in-page card (stageSelection)',
      (w: World): Promise<unknown> => {
        w.tabFacts.set(FROM.tabId, { url: FROM.url, incognito: false });
        return w.worker.stageSelection(FROM, DRAFT);
      },
    ],
  ])('past the cap, %s: StagingFull, nothing stored, nothing sent', async (_, stage) => {
    const w = world();
    await fill(w, PENDING_CAPTURE_LIMIT);
    const err = await Promise.resolve()
      .then(() => stage(w))
      .catch((e: unknown) => e);
    expect(err).toBeInstanceOf(StagingFull);
    expect(err).toMatchObject({
      name: 'StagingFull',
      message: '500 captures are already waiting. Capture or discard some, then clip again.',
    });
    expect(await w.captures.list()).toHaveLength(PENDING_CAPTURE_LIMIT);
    expect(w.calls).toEqual([]);
  });

  it('counts per profile: a full default profile leaves another profile room', async () => {
    const w = world();
    await fill(w, PENDING_CAPTURE_LIMIT);
    w.settings.profile = 'work';
    await expect(w.request(SEL_A)).resolves.toEqual(expect.any(String));
    w.settings.profile = '';
    await expect(w.request(SEL_B)).rejects.toBeInstanceOf(StagingFull);
  });

  it("the card counts against the profile it stages into, the clips' rule", async () => {
    const w = world();
    await fill(w, PENDING_CAPTURE_LIMIT, { profile: 'research' });
    w.tabFacts.set(FROM.tabId, { url: FROM.url, incognito: false });
    w.settings.profile = 'research';
    await expect(w.worker.stageSelection(FROM, DRAFT)).rejects.toBeInstanceOf(StagingFull);
    w.settings.profile = '';
    await expect(w.worker.stageSelection(FROM, DRAFT)).resolves.toEqual({ captureId: expect.any(String) });
  });

  it('counts per server: captures waiting for another server do not count', async () => {
    const w = world();
    await fill(w, PENDING_CAPTURE_LIMIT, { serverOrigin: 'https://other.test' });
    await expect(w.request(SEL_A)).resolves.toEqual(expect.any(String));
  });

  it('counts pending captures only: sent ones free their place', async () => {
    const w = world();
    await fill(w, PENDING_CAPTURE_LIMIT - 1);
    const a = await w.request(SEL_A);
    await expect(w.request(SEL_B)).rejects.toBeInstanceOf(StagingFull);
    await w.send(a);
    await expect(w.request(SEL_B)).resolves.toEqual(expect.any(String));
  });

  /**
   * The store holds each list answer until `n` reads wait (or 50 ms pass),
   * as a slow IndexedDB can: unserialized parallel stages all read before
   * any of them writes.
   */
  function slowList(w: World, n: number) {
    const list = w.captures.list.bind(w.captures);
    let waiting: (() => void)[] = [];
    const release = () => {
      const go = waiting;
      waiting = [];
      for (const f of go) f();
    };
    w.captures.list = () =>
      new Promise((r) => {
        waiting.push(() => r(list()));
        if (waiting.length >= n) release();
        else setTimeout(release, 50);
      });
  }

  it('parallel stages cannot pass the cap: staging is one at a time per profile and server', async () => {
    const w = world();
    await fill(w, PENDING_CAPTURE_LIMIT - 2);
    w.tabFacts.set(FROM.tabId, { url: FROM.url, incognito: false });
    slowList(w, 6);
    const results = await Promise.allSettled(
      Array.from({ length: 6 }, (_, i) => w.worker.stageSelection(FROM, { ...DRAFT, selection: `parallel quote ${i}` })),
    );
    expect(results.filter((r) => r.status === 'fulfilled')).toHaveLength(2);
    const refused = results.filter((r): r is PromiseRejectedResult => r.status === 'rejected');
    expect(refused).toHaveLength(4);
    for (const r of refused) expect(r.reason).toBeInstanceOf(StagingFull);
    expect((await w.captures.list()).filter((c) => c.state === 'pending')).toHaveLength(PENDING_CAPTURE_LIMIT);
  });

  it('parallel stages of the same passage stage it once', async () => {
    const w = world();
    w.tabFacts.set(FROM.tabId, { url: FROM.url, incognito: false });
    slowList(w, 3);
    const ids = await Promise.all([1, 2, 3].map(() => w.worker.stageSelection(FROM, DRAFT)));
    expect(new Set(ids.map((r) => r.captureId)).size).toBe(1);
    expect(await w.captures.list()).toHaveLength(1);
  });

  it('a refused stage does not hold up the next one', async () => {
    const w = world();
    w.tabFacts.set(FROM.tabId, { url: FROM.url, incognito: false });
    const [bad, good] = await Promise.allSettled([
      w.worker.stageSelection(FROM, { ...DRAFT, selection: 'x'.repeat(MAX_SELECTION_BYTES + 1) }),
      w.worker.stageSelection(FROM, DRAFT),
    ]);
    expect(bad.status).toBe('rejected');
    expect(good.status).toBe('fulfilled');
  });

  it('a re-clip within the dedupe window still answers the earlier capture at the cap', async () => {
    const w = world();
    await fill(w, PENDING_CAPTURE_LIMIT - 1);
    const a = await w.request(SEL_A);
    await expect(w.request(SEL_A)).resolves.toBe(a);
  });
});

describe('capture request: attach_to', () => {
  it('"Add to it": the object id is kept on the staged capture and sent as attach_to', async () => {
    const w = world();
    const a = await w.request(SEL_A, { attachTo: 'o9' });
    expect((await w.captures.get(a))!.attachTo).toBe('o9');
    await w.send(a);
    expect(w.calls[0].body).toMatchObject({ attach_to: 'o9' });
  });

  it('"New capture": no attach_to staged or sent', async () => {
    const w = world();
    const a = await w.request(ARTICLE);
    expect(await w.captures.get(a)).not.toHaveProperty('attachTo');
    await w.send(a);
    expect(w.calls[0].body).not.toHaveProperty('attach_to');
  });

  it.each([
    ['not text', 7],
    ['empty', ''],
    ['over 512 bytes', 'é'.repeat(257)],
  ])('an attach_to that is %s: refused, nothing staged', async (_, attachTo) => {
    const w = world();
    const err = await w.request(ARTICLE, { attachTo: attachTo as never }).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(TypeError);
    expect(await w.captures.list()).toHaveLength(0);
  });
});

describe('pick: the side panel picks an element, nothing staged', () => {
  it('starts the picker in the tab once ready and answers the element; nothing stored, nothing sent', async () => {
    const w = world();
    w.pages.set(7, ELEMENT);
    w.pages.set(7, { ...ELEMENT, label: 'table.data' });
    const picked = await w.worker.pick(7, ['figure']);
    expect(picked).toEqual({ selector: ELEMENT.selector, url: ELEMENT.url, title: 'A post', preview: ELEMENT.content, label: 'table.data' });
    expect(w.ensured).toEqual([7]);
    expect(w.extracted).toEqual([{ tabId: 7, kind: 'element', opts: { staged: ['figure'], frameId: 0 } }]);
    expect(await w.captures.list()).toEqual([]);
    await w.jobs.settled();
    expect(w.calls).toEqual([]);
  });

  it('no staged list: none staged yet', async () => {
    const w = world();
    w.pages.set(7, ELEMENT);
    await w.worker.pick(7);
    expect(w.extracted).toEqual([{ tabId: 7, kind: 'element', opts: { staged: [], frameId: 0 } }]);
  });

  it('a label the page answers is cut to its cap; none answered: the label is "element"', async () => {
    const w = world();
    w.pages.set(1, { ...ELEMENT, label: 'x'.repeat(200) });
    expect((await w.worker.pick(1)).label).toBe('x'.repeat(MAX_ELEMENT_LABEL));
    w.pages.set(1, ELEMENT);
    expect((await w.worker.pick(1)).label).toBe('element');
  });

  it('a label loses format characters (bidi overrides, zero-width): the page cannot make it read as something else', async () => {
    const w = world();
    w.pages.set(1, { ...ELEMENT, label: 'p.\u202Etxt.exe\u200B' });
    expect((await w.worker.pick(1)).label).toBe('p.txt.exe');
    w.pages.set(1, { ...ELEMENT, label: '\u202E\u200B' });
    expect((await w.worker.pick(1)).label).toBe('element');
  });

  it.each([
    ['not a list', 'figure'],
    ['a selector repeated', ['a', 'a']],
    ['an empty selector', [' ']],
    ['a selector with a class', ['figure.chart']],
    ['more than 50', Array.from({ length: MAX_CAPTURE_ELEMENTS + 1 }, (_, i) => `p:nth-of-type(${i + 1})`)],
  ])('a staged list that is %s: TypeError, the tab untouched', async (_name, staged) => {
    const w = world();
    w.pages.set(1, ELEMENT);
    await expect(w.worker.pick(1, staged as string[])).rejects.toBeInstanceOf(TypeError);
    expect(w.ensured).toEqual([]);
  });

  it("stopPick: the panel's Done picking goes to the tab; it reads nothing and stores nothing", async () => {
    const w = world();
    await w.worker.stopPick(3);
    expect(w.stopped).toEqual([3]);
    expect(await w.captures.list()).toEqual([]);
  });

  it(`the preview is the element's markdown cut to ${PICK_PREVIEW_CHARS} characters`, async () => {
    const w = world();
    w.pages.set(1, { ...ELEMENT, content: 'x'.repeat(PICK_PREVIEW_CHARS + 50) });
    expect((await w.worker.pick(1)).preview).toBe(`${'x'.repeat(PICK_PREVIEW_CHARS)}…`);
  });

  it.each([
    ['incognito', { url: ELEMENT.url, incognito: true }],
    ['server', { url: `${SERVER}/s/abc`, incognito: false }],
    ['scheme', { url: 'chrome://settings/', incognito: false }],
  ] as const)('a %s tab: CaptureRefused before the tab is touched', async (reason, facts) => {
    const w = world();
    w.tabFacts.set(1, facts);
    const err = await w.worker.pick(1).catch((e: unknown) => e);
    expect((err as CaptureRefused).reason).toBe(reason);
    expect(w.ensured).toEqual([]);
    expect(w.extracted).toEqual([]);
  });

  it('a site the domain lists refuse: CaptureOff, nothing read', async () => {
    const w = world();
    w.pages.set(1, ELEMENT);
    w.settings.rules.domainDeny = ['example.com'];
    await expect(w.worker.pick(1)).rejects.toBeInstanceOf(CaptureOff);
    expect(w.extracted).toEqual([]);
  });

  it('access not granted: GrantDenied, no record kept, nothing read', async () => {
    const w = world();
    w.pages.set(1, ELEMENT);
    w.tabs.deny = new GrantDenied();
    await expect(w.worker.pick(1)).rejects.toBeInstanceOf(GrantDenied);
    expect(await w.captures.list()).toEqual([]);
    expect(w.extracted).toEqual([]);
  });

  it('an answer from another origin, or with no selector: CaptureRefused', async () => {
    const w = world();
    w.pages.set(1, ELEMENT);
    w.setAnswer(() => ({ ...ELEMENT, url: 'https://evil.test/' }));
    await expect(w.worker.pick(1)).rejects.toBeInstanceOf(CaptureRefused);
    w.setAnswer(() => ({ ...ELEMENT, selector: undefined }));
    await expect(w.worker.pick(1)).rejects.toBeInstanceOf(CaptureRefused);
  });

  it.each([
    ['an id', '#user-jane'],
    ['a class', 'main > p.account-jsmith'],
    ['an attribute value', 'p[data-token="tok-kq7zvxbwpl"]'], // gitleaks:allow attribute value, not a key
    ['a name with a hyphen', 'main > user-card'],
    ['past the cap', Array.from({ length: 700 }, () => 'div').join(' > ')],
  ])('an answer whose selector holds %s, not tags and positions only: CaptureRefused, never shown', async (_name, selector) => {
    const w = world();
    w.pages.set(1, ELEMENT);
    w.setAnswer(() => ({ ...ELEMENT, selector }));
    await expect(w.worker.pick(1)).rejects.toBeInstanceOf(CaptureRefused);
  });

  it('the place in the staged list the page answers goes with the pick; one outside the list or not a whole number, none', async () => {
    const w = world();
    w.pages.set(1, { ...ELEMENT, stagedIndex: 1 });
    expect((await w.worker.pick(1, ['figure', 'table'])).stagedIndex).toBe(1);
    for (const stagedIndex of [2, -1, 0.5, '1', null]) {
      w.pages.set(1, { ...ELEMENT, stagedIndex: stagedIndex as never });
      expect(await w.worker.pick(1, ['figure', 'table'])).not.toHaveProperty('stagedIndex');
    }
    w.pages.set(1, { ...ELEMENT, stagedIndex: 0 });
    expect(await w.worker.pick(1)).not.toHaveProperty('stagedIndex');
  });

  it('a stop for the tab while the pick is on its way there: the tab is not asked, the pick ends as cancelled', async () => {
    const w = world();
    w.pages.set(1, ELEMENT);
    let open!: () => void;
    const gate = new Promise<void>((r) => (open = r));
    const ensure = w.tabs.ensure;
    w.tabs.ensure = async (tabId: number) => {
      await gate;
      return ensure(tabId);
    };
    const pending = w.worker.pick(1, ['figure']).catch((e: unknown) => e);
    await w.worker.stopPick(1);
    open();
    expect(((await pending) as Error).name).toBe('PickerCancelled');
    expect(w.extracted).toEqual([]);
    // The next pick is not held to that stop.
    w.tabs.ensure = ensure;
    await expect(w.worker.pick(1, ['figure'])).resolves.toMatchObject({ selector: ELEMENT.selector });
  });

  it('a round the user leaves idle ends as PickerIdle before the panel\'s call would time out; the round stays on the page', async () => {
    const w = world();
    w.pages.set(1, ELEMENT);
    w.setAnswer(() => new Promise<never>(() => undefined) as never);
    const err = await w.worker.pick(1).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(PickerIdle);
    expect((err as Error).name).toBe('PickerIdle');
    expect(w.stopped).toEqual([]);
  });

  it("the idle answer comes before the bus's round-trip limit that the panel's call is held to", async () => {
    // The panel's bus is created with the bus's defaults; the limit is read
    // off a call nobody answers, not copied.
    jest.useFakeTimers();
    try {
      const hub = createMemoryHub();
      type Unanswered = { unanswered: (request: Record<string, never>) => void };
      const worker = createBus<Unanswered>({ transport: createMemoryTransport({ hub }), context: 'background' });
      const panel = createBus<Unanswered>({ transport: createMemoryTransport({ hub }), context: 'sidepanel' });
      worker.onMessage('unanswered', () => new Promise<never>(() => undefined));
      const start = Date.now();
      let limit = -1;
      void panel.send('unanswered', {}).catch(() => (limit = Date.now() - start));
      await jest.runAllTimersAsync();
      expect(limit).toBeGreaterThan(0);
      expect(PICK_IDLE_MS).toBeLessThan(limit);
    } finally {
      jest.useRealTimers();
    }
  });

  it('Esc in the page passes the cancel through', async () => {
    const w = world();
    w.pages.set(1, ELEMENT);
    const cancelled = Object.assign(new Error('element picker cancelled'), { name: 'PickerCancelled' });
    w.setAnswer(() => {
      throw cancelled;
    });
    await expect(w.worker.pick(1)).rejects.toBe(cancelled);
  });
});

describe('selection: the side panel reads what is selected, nothing staged or sent', () => {
  it('once the tab is ready, answers what the content script reads; nothing stored, nothing sent', async () => {
    const w = world();
    w.pages.set(7, ELEMENT);
    w.selections.set(7, { text: 'Apples grow on trees.', length: 21 });
    await expect(w.worker.selection(7)).resolves.toEqual({ text: 'Apples grow on trees.', length: 21 });
    expect(w.ensured).toEqual([7]);
    expect(w.peeked).toEqual([7]);
    expect(await w.captures.list()).toEqual([]);
    await w.jobs.settled();
    expect(w.calls).toEqual([]);
  });

  it('no answer from the tab: null', async () => {
    const w = world();
    w.pages.set(7, ELEMENT);
    await expect(w.worker.selection(7)).resolves.toBeNull();
  });

  it.each([
    ['incognito', { url: ELEMENT.url, incognito: true }],
    ['server', { url: `${SERVER}/s/abc`, incognito: false }],
    ['scheme', { url: 'chrome://settings/', incognito: false }],
  ] as const)('a %s tab: null, the tab is not read', async (_, facts) => {
    const w = world();
    w.tabFacts.set(1, facts);
    w.selections.set(1, { text: 'secret', length: 6 });
    await expect(w.worker.selection(1)).resolves.toBeNull();
    expect(w.peeked).toEqual([]);
  });

  it('a site the domain lists refuse: null, nothing read', async () => {
    const w = world();
    w.pages.set(1, ELEMENT);
    w.selections.set(1, { text: 'secret', length: 6 });
    w.settings.rules.domainDeny = ['example.com'];
    await expect(w.worker.selection(1)).resolves.toBeNull();
    expect(w.peeked).toEqual([]);
  });

  it('access not granted: null, nothing read, nothing asked', async () => {
    const w = world();
    w.pages.set(1, ELEMENT);
    w.selections.set(1, { text: 'secret', length: 6 });
    w.tabs.deny = new GrantDenied();
    await expect(w.worker.selection(1)).resolves.toBeNull();
    expect(w.peeked).toEqual([]);
  });

  it('the tab moved to another site while it was read: null, the text is dropped', async () => {
    const w = world();
    w.pages.set(1, ELEMENT);
    w.selections.set(1, { text: 'from the next site', length: 18 });
    w.whilePeeking((tabId) => w.tabFacts.set(tabId, { url: 'https://other.test/inbox', incognito: false }));
    await expect(w.worker.selection(1)).resolves.toBeNull();
    expect(w.peeked).toEqual([1]);
  });

  it('the domain lists refuse the site once it was read: null, the text is dropped', async () => {
    const w = world();
    w.pages.set(1, ELEMENT);
    w.selections.set(1, { text: 'secret', length: 6 });
    w.whilePeeking(() => (w.settings.rules.domainDeny = ['example.com']));
    await expect(w.worker.selection(1)).resolves.toBeNull();
    expect(w.peeked).toEqual([1]);
  });

  it('the tab moved within the same site while it was read: the text is kept', async () => {
    const w = world();
    w.pages.set(1, ELEMENT);
    w.selections.set(1, { text: 'kept', length: 4 });
    w.whilePeeking((tabId) => w.tabFacts.set(tabId, { url: new URL('/elsewhere', ELEMENT.url).href, incognito: false }));
    await expect(w.worker.selection(1)).resolves.toEqual({ text: 'kept', length: 4 });
  });
});

describe('capture request: elements already picked', () => {
  /** The tab answers each selector with its own element (top frame only). */
  const page = (w: ReturnType<typeof world>, contents: Record<string, string>) => {
    w.pages.set(1, ELEMENT);
    w.setAnswer((_tabId, kind, opts) => {
      const selector = opts?.selector ?? '';
      if (!(selector in contents)) throw new Error('ElementNotFound');
      return { ...ELEMENT, kind, selector, content: contents[selector] };
    });
  };

  it('reads the named element in the top frame without the picker; sent with the note and hints', async () => {
    const w = world();
    w.pages.set(1, ELEMENT);
    const { captureId } = await w.worker.request({
      kind: 'element',
      tabId: 1,
      selectors: [ELEMENT.selector!],
      meta: { note: 'why it matters', hints: ['tables'] },
    });
    expect(w.extracted).toEqual([{ tabId: 1, kind: 'element', opts: { selector: ELEMENT.selector, frameId: 0 } }]);
    await w.send(captureId);
    expect(w.calls).toHaveLength(1);
    expect(w.calls[0].path).toBe('/api/v1/capture/element');
    expect(w.calls[0].body).toMatchObject({
      elements: [{ selector: ELEMENT.selector, content: ELEMENT.content }],
      note: 'why it matters',
      hints: ['tables'],
    });
  });

  it('several elements: each read in order, one capture, sent as elements[] in that order with one stance', async () => {
    const w = world();
    page(w, { 'main > figure': 'Reading pace by chapter', blockquote: 'A question is a note', 'main > table': '| a |' });
    const { captureId } = await w.worker.request({
      kind: 'element',
      tabId: 1,
      selectors: ['main > figure', 'blockquote', 'main > table'],
      meta: { stance: 'agree' },
    });
    expect(w.extracted.map((e) => e.opts)).toEqual([
      { selector: 'main > figure', frameId: 0 },
      { selector: 'blockquote', frameId: 0 },
      { selector: 'main > table', frameId: 0 },
    ]);
    expect(await w.captures.list()).toHaveLength(1);
    expect(await w.captures.get(captureId)).toMatchObject({ kind: 'element', selectors: ['main > figure', 'blockquote', 'main > table'] });
    await w.send(captureId);
    expect(w.calls).toHaveLength(1);
    expect(w.calls[0].body).toMatchObject({
      elements: [
        { selector: 'main > figure', content: 'Reading pace by chapter' },
        { selector: 'blockquote', content: 'A question is a note' },
        { selector: 'main > table', content: '| a |' },
      ],
      stance: 'agree',
    });
  });

  it('the same elements in another order are another capture; the same order again answers the first', async () => {
    const w = world();
    page(w, { a: 'one', b: 'two' });
    const first = await w.worker.request({ kind: 'element', tabId: 1, selectors: ['a', 'b'], meta: {} });
    const again = await w.worker.request({ kind: 'element', tabId: 1, selectors: ['a', 'b'], meta: {} });
    const swapped = await w.worker.request({ kind: 'element', tabId: 1, selectors: ['b', 'a'], meta: {} });
    expect(again.captureId).toBe(first.captureId);
    expect(swapped.captureId).not.toBe(first.captureId);
  });

  it('an answer for another element: CaptureRefused, nothing stored', async () => {
    const w = world();
    w.pages.set(1, { ...ELEMENT, selector: 'main > p' });
    await expect(w.worker.request({ kind: 'element', tabId: 1, selectors: [ELEMENT.selector!], meta: {} })).rejects.toBeInstanceOf(
      CaptureRefused,
    );
    expect(await w.captures.list()).toEqual([]);
  });

  it('one element of several gone from the page: the error passes, nothing stored', async () => {
    const w = world();
    page(w, { a: 'one' });
    await expect(w.worker.request({ kind: 'element', tabId: 1, selectors: ['a', 'b'], meta: {} })).rejects.toThrow('ElementNotFound');
    expect(await w.captures.list()).toEqual([]);
  });

  it.each([
    ['on any other kind', { kind: 'page' as const, selectors: ['main'] }],
    ['an empty list', { kind: 'element' as const, selectors: [] }],
    ['an empty selector', { kind: 'element' as const, selectors: ['a', ' '] }],
    ['a selector repeated', { kind: 'element' as const, selectors: ['a', 'b', 'a'] }],
    ['more than 50', { kind: 'element' as const, selectors: Array.from({ length: MAX_CAPTURE_ELEMENTS + 1 }, (_, i) => `p:nth-of-type(${i + 1})`) }],
    ['a selector over the cap', { kind: 'element' as const, selectors: ['a'.repeat(MAX_SELECTOR_BYTES + 1)] }],
    ['not a list', { kind: 'element' as const, selectors: 'main' as unknown as string[] }],
    ['with a class', { kind: 'element' as const, selectors: ['main > figure.chart'] }],
    ['with an id', { kind: 'element' as const, selectors: ['#me'] }],
    ['with an attribute', { kind: 'element' as const, selectors: ['p[title="x"]'] }],
  ])('selectors %s: TypeError, the tab untouched', async (_name, req) => {
    const w = world();
    w.pages.set(1, ARTICLE);
    await expect(w.worker.request({ ...req, tabId: 1, meta: {} })).rejects.toBeInstanceOf(TypeError);
    expect(w.ensured).toEqual([]);
  });

  it('50 elements are accepted', async () => {
    const w = world();
    const selectors = Array.from({ length: MAX_CAPTURE_ELEMENTS }, (_, i) => `p:nth-of-type(${i + 1})`);
    page(w, Object.fromEntries(selectors.map((sel, i) => [sel, `para ${i}`])));
    await expect(w.worker.request({ kind: 'element', tabId: 1, selectors, meta: {} })).resolves.toEqual({ captureId: expect.any(String) });
  });
});
