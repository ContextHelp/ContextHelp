/** @jest-environment node */
/**
 * Capture mode in the worker: every gesture on a page visit stages
 * a pending capture in that visit's sitting and sends nothing; "Capture N"
 * sends the sitting's pending captures as one batch, each its own body,
 * sharing the sitting id, with the carry applied to every one. Pending
 * captures outlive the page for 24 h and come back on return.
 */
import { createFakeAlarms, createFakeClock, createMemoryStorageAdapter } from '@exo/testing';
import { createApiClient } from '../api/client';
import type { CapturePreviewRequest } from '../api/types';
import type { ExtractResult, PreviewRequest } from '../content/protocol';
import { createCaptureJobs } from '../jobs/registry';
import { createCaptureStore } from '../models/captures';
import { seededCaptureCounter } from './testing/day-counter';
import type { OutboundRules } from '../models/outbound';
import { SITTING_RETENTION_MS, createSittingStore } from '../models/sittings';
import { isLimitReached, type CaptureMeta } from '../services/contracts';
import { CaptureWorker, PENDING_CAPTURE_LIMIT, type CaptureSettings, type TabFacts } from './capture';
import type { SelectionDraft } from './page-staging';
import { PendingWorker } from './pending';
import { FORM_HOLDER, IngestPreviews } from './preview';

const SERVER = 'http://kb.test:8080';
const PAGE = 'https://example.com/post';
const OTHER = 'https://example.com/other';
/** A code host: its preview label comes from the server's dry run, on a server on this computer. */
const REPO = 'https://github.com/octo-labs/splitbrain';

const draft = (selection: string): SelectionDraft => ({
  selection,
  title: 'A post',
  stance: 'agree',
  anchor: { exact: selection, prefix: '', suffix: '' },
});

function world() {
  const clock = createFakeClock({ start: 1_000_000 });
  const adapter = createMemoryStorageAdapter();
  const calls: { origin: string; path: string; body: Record<string, unknown> }[] = [];
  const settings: CaptureSettings = {
    serverUrl: SERVER,
    // The worker's rule: the session's pick on this server, else the options default.
    profile: 'work',
    pipeline: '',
    rules: { domainAllow: [], domainDeny: [], redactPreset: 'default' as const, redactCustom: [] } as OutboundRules,
  };
  let dailyLimit = 500;
  const fetchImpl = async (url: string, init: RequestInit) => {
    calls.push({ origin: new URL(url).origin, path: new URL(url).pathname, body: JSON.parse(String(init.body)) as Record<string, unknown> });
    return { status: 202, ok: true, text: async () => JSON.stringify({ job_id: `job-${calls.length}` }) } as Response;
  };
  const connect = () => ({
    serverUrl: settings.serverUrl,
    rules: settings.rules,
    api: createApiClient({ baseUrl: settings.serverUrl, token: 'tok', fetchImpl: fetchImpl as unknown as typeof fetch }),
  });
  const captures = createCaptureStore({ adapter, now: clock.now });
  const jobs = createCaptureJobs({
    adapter,
    captures,
    limit: seededCaptureCounter({ adapter, now: clock.now, limit: () => dailyLimit }),
    connect,
    alarms: createFakeAlarms(clock),
    now: clock.now,
  });
  /** What the browser reports per tab; a missing tab is gone. */
  const tabs = new Map<number, TabFacts>([[1, { url: PAGE, incognito: false }]]);
  const tabInfo = {
    async get(tabId: number): Promise<TabFacts> {
      const t = tabs.get(tabId);
      if (!t) throw new Error('No tab with id');
      return t;
    },
  };
  /** What the content script extracts for a sidebar form request. */
  let extracted: ExtractResult | null = null;
  let n = 0;
  const sittings = createSittingStore({ adapter, now: clock.now, newId: () => `sit-${++n}` });
  /** Every unmark the worker asked of a tab's content script. */
  const unmarked: { tabId: number; captureIds: string[] }[] = [];
  /** Every items request a tab's picker got, and what it answers. */
  const itemAsks: { tabId: number; op: string; confirmed?: boolean }[] = [];
  const picker = { answer: { selected: 1, onPage: 4 } as { selected: number; onPage: number } | null };
  const content = {
    unmark: async (tabId: number, captureIds: string[]) => {
      unmarked.push({ tabId, captureIds: [...captureIds] });
      return captureIds.length;
    },
    items: async (tabId: number, op: 'scope' | 'all', opts?: { confirmed?: boolean }) => {
      itemAsks.push({ tabId, op, ...(opts?.confirmed ? { confirmed: true } : {}) });
      return picker.answer;
    },
  };
  /** Every preview request the tabs got, and every dry run sent. */
  const shown: { tabId: number; request: PreviewRequest }[] = [];
  const dryRuns: CapturePreviewRequest[] = [];
  const previews = new IngestPreviews({
    tabInfo,
    settings: async () => settings,
    content: {
      preview: async (tabId, request) => {
        shown.push({ tabId, request });
        return request.show !== 'none';
      },
    },
    dryRun: async (req) => {
      dryRuns.push(req);
      return { pipeline: req.pipeline ?? '', strategy: 'github_repo_fetcher', fetched: { source: req.url, steps: ['github_repo_fetcher'] }, word_estimate: 9 };
    },
    includeOf: (tabId: number, url: string): Promise<string[] | null> => pending.includeOf(tabId, url),
  });
  /** The embedder kind the worker knows per server origin; absent: not known. */
  const embeddings = new Map<string, 'none' | 'local' | 'hosted'>();
  const pending = new PendingWorker({
    captures,
    sittings,
    jobs,
    tabInfo,
    settings: async () => settings,
    content,
    previews,
    embedding: (origin) => embeddings.get(origin),
  });
  const capture = new CaptureWorker({
    captures,
    jobs,
    tabs: { ensure: async () => undefined },
    tabInfo,
    content: {
      selection: async () => null,
      stopPick: async () => undefined,
      // A sidebar form request: what `request` set; else the whole page, the readable page of the tab's document.
      extract: async (tabId: number, kind: string, opts?: { selector?: string; dropped?: boolean }): Promise<ExtractResult> => {
        // Include anyway: the dropped block the selector names.
        if (kind === 'element' && opts?.dropped) {
          return { kind: 'element', url: tabs.get(tabId)!.url!, title: 'A post', selector: opts.selector, content: `block ${opts.selector}` };
        }
        if (extracted) return extracted;
        if (kind !== 'page') throw new Error('not used');
        const url = tabs.get(tabId)!.url!;
        return { kind: 'page', url, title: 'A post', content: `the article at ${url}` };
      },
    },
    settings: async () => settings,
    server: async () => connect(),
    highlightStance: async () => 'neutral',
    stanceStyle: async () => 'swatch',
    isOwner: async () => true,
    sittingFor: (url, tabId) => pending.sittingFor(url, tabId),
    staged: (c, tabId) => pending.staged(c, tabId),
    purge: () => pending.purge(),
    heldPage: (tabId, url) => pending.heldPage(tabId, url),
    now: clock.now,
  });
  const stage = async (text: string, tabId = 1) =>
    (await capture.stageSelection({ tabId, url: tabs.get(tabId)!.url! }, draft(text))).captureId;
  /** A sidebar form request on tab 1, the content script answering with `r`. */
  const request = async (r: ExtractResult, meta: CaptureMeta) => {
    extracted = r;
    return (await capture.request({ kind: r.kind, tabId: 1, meta })).captureId;
  };
  const stageNote = async (text: string, tabId = 1) =>
    (await capture.stageNote({ tabId, url: tabs.get(tabId)!.url! }, { text, stance: null })).captureId;
  const stagePage = async (tabId = 1) =>
    (await capture.stagePage({ tabId, url: tabs.get(tabId)!.url! }, { stance: 'agree' })).captureId;
  const stageItems = async (titles: string[], tabId = 1) =>
    (
      await capture.stageItems(
        { tabId, url: tabs.get(tabId)!.url! },
        {
          stance: null,
          items: titles.map((t) => ({ content: `${t} text`, fields: { title: t, link: `https://example.com/${t}` } })),
          confirmed: true,
        },
      )
    ).captureIds as string[];
  /** Let the preview requests queued per tab run. */
  const settle = () => new Promise((r) => setTimeout(r, 0));
  return {
    adapter,
    tabInfo,
    sittings,
    request,
    clock,
    calls,
    captures,
    jobs,
    tabs,
    pending,
    capture,
    stage,
    stagePage,
    stageNote,
    stageItems,
    embeddings,
    itemAsks,
    picker,
    settle,
    previews,
    shown,
    dryRuns,
    unmarked,
    settings,
    setTarget: (p: string) => (settings.profile = p),
    setDailyLimit: (v: number) => (dailyLimit = v),
  };
}

describe('pending captures of a page visit', () => {
  it('three gestures stage three pending captures in one sitting and send nothing', async () => {
    const w = world();
    const ids = [await w.stage('one'), await w.stage('two'), await w.stage('three')];
    const view = await w.pending.forTab(1);
    expect(view?.captures.map((c) => c.id)).toEqual(ids);
    expect(view?.captures.map((c) => c.quote)).toEqual(['one', 'two', 'three']);
    expect(view?.captures[0]).toMatchObject({ kind: 'selection', title: 'A post', stance: 'agree' });
    const sittingIds = new Set((await w.captures.list()).map((c) => c.sittingId));
    expect([...sittingIds]).toEqual([view!.sittingId]);
    expect(w.calls).toEqual([]);
  });

  it("the target is the worker's profile rule: the session pick on this server, else the options default", async () => {
    const w = world();
    const id = await w.stage('one');
    w.settings.profile = 'client-b';
    const { sittingId, profile } = (await w.pending.forTab(1))!;
    expect(profile).toBe('client-b');
    await w.pending.capture(sittingId);
    await w.jobs.settled();
    expect((await w.captures.get(id))?.profile).toBe('client-b');
    expect(w.calls[0].body.profile).toBe('client-b');
  });

  it('a target profile that cannot be known: Capture N refuses before anything is counted or sent', async () => {
    const w = world();
    const id = await w.stage('one');
    const { sittingId } = (await w.pending.forTab(1))!;
    w.settings.profile = null;
    await expect(w.pending.capture(sittingId)).rejects.toMatchObject({ name: 'SettingsUnavailable' });
    await w.jobs.settled();
    expect((await w.captures.get(id))?.state).toBe('pending');
    expect(w.calls).toEqual([]);
  });

  it("Capture N after a server change keeps the profile stamped for the capture's own server; Resend there never sends the other server's pick", async () => {
    const w = world();
    const id = await w.stage('one');
    const { sittingId } = (await w.pending.forTab(1))!;
    w.settings.serverUrl = 'http://kb-b.test:8080';
    w.settings.profile = 'beta';
    await w.pending.capture(sittingId);
    await w.jobs.settled();
    expect(await w.captures.get(id)).toMatchObject({ state: 'held', error: 'server-changed', serverOrigin: SERVER, profile: 'work' });
    expect(w.calls).toEqual([]);
    w.settings.serverUrl = SERVER;
    w.settings.profile = '';
    await w.capture.resend(id);
    await w.jobs.settled();
    const toA = w.calls.filter((c) => c.origin === SERVER);
    expect(toA).toHaveLength(1);
    expect(toA[0].body.profile).toBe('work');
    expect(JSON.stringify(w.calls)).not.toMatch(/beta/);
  });

  it('Capture N on a sitting with captures of two servers stamps only those of the server in effect', async () => {
    const w = world();
    const onA = await w.stage('one');
    w.settings.serverUrl = 'http://kb-b.test:8080';
    w.settings.profile = 'beta';
    const onB = await w.stage('two');
    const { sittingId } = (await w.pending.forTab(1))!;
    w.settings.profile = 'gamma';
    await w.pending.capture(sittingId);
    await w.jobs.settled();
    expect(await w.captures.get(onA)).toMatchObject({ state: 'held', serverOrigin: SERVER, profile: 'work' });
    expect((await w.captures.get(onB))?.profile).toBe('gamma');
    expect(w.calls.map((c) => [c.origin, c.body.profile])).toEqual([['http://kb-b.test:8080', 'gamma']]);
  });

  it('the footer target is the target profile; a switch shows the new one', async () => {
    const w = world();
    await w.stage('one');
    expect((await w.pending.forTab(1))?.profile).toBe('work');
    w.setTarget('home');
    expect((await w.pending.forTab(1))?.profile).toBe('home');
  });

  it('Capture 3 posts three bodies sharing the sitting id, each its own key, carry applied to all', async () => {
    const w = world();
    const ids = [await w.stage('one'), await w.stage('two'), await w.stage('three')];
    const { sittingId } = (await w.pending.forTab(1))!;
    await w.pending.carry(sittingId, { hints: ['go', 'db'], mentions: ['@acme.widgets'] });
    w.setTarget('research');
    expect(await w.pending.capture(sittingId)).toEqual({ count: 3 });
    await w.jobs.settled();
    expect(w.calls.map((c) => c.path)).toEqual(Array(3).fill('/api/v1/capture/selection'));
    expect(w.calls.map((c) => c.body.selection)).toEqual(['one', 'two', 'three']);
    for (const c of w.calls) {
      expect(c.body).toMatchObject({ sitting_id: sittingId, hints: ['go', 'db'], profile: 'research' });
    }
    const keys = new Set(w.calls.map((c) => c.body.idempotency_key));
    expect(keys.size).toBe(3);
    for (const id of ids) expect((await w.captures.get(id))?.state).toBe('sent');
    expect(await w.pending.forTab(1)).toBeNull();
  });

  it('suggestions feedback staged on a pending capture survives the list and Capture N; no body carries it', async () => {
    const w = world();
    const fb = [
      { value: 'go', kind: 'tag' as const, accepted: true },
      { value: '@person.ada', kind: 'mention' as const, accepted: false },
    ];
    const id = await w.request({ kind: 'selection', url: PAGE, title: 'A post', selection: 'from the form' }, { suggestionsFeedback: fb });
    await w.stage('one');
    const { sittingId, captures } = (await w.pending.forTab(1))!;
    expect(captures.map((c) => c.id)).toContain(id);
    expect((await w.captures.get(id))?.suggestionsFeedback).toEqual(fb);
    await w.pending.carry(sittingId, { hints: ['db'], mentions: [] });
    expect(await w.pending.capture(sittingId)).toEqual({ count: 2 });
    await w.jobs.settled();
    expect(w.calls).toHaveLength(2);
    for (const c of w.calls) {
      expect(c.body).toMatchObject({ sitting_id: sittingId, hints: ['db'] });
      expect(c.body).not.toHaveProperty('suggestions_feedback');
    }
    expect(await w.captures.get(id)).toMatchObject({ state: 'sent', suggestionsFeedback: fb });
  });

  it('a batch past the daily limit is refused whole: nothing sent, all still pending, no carry written', async () => {
    const w = world();
    await w.stage('one');
    await w.stage('two');
    const { sittingId } = (await w.pending.forTab(1))!;
    await w.pending.carry(sittingId, { hints: ['go'], mentions: [] });
    w.setDailyLimit(1);
    const err = await w.pending.capture(sittingId).catch((e: unknown) => e);
    expect(isLimitReached(err)).toBe(true);
    expect(w.calls).toEqual([]);
    const view = (await w.pending.forTab(1))!;
    expect(view.captures).toHaveLength(2);
    for (const c of await w.captures.list()) expect(c.hints).toEqual([]);
  });

  it('× removes one and its mark in the tab; Discard all leaves none and clears their marks; nothing is sent', async () => {
    const w = world();
    const [a, b, c] = [await w.stage('one'), await w.stage('two'), await w.stage('three')];
    const { sittingId } = (await w.pending.forTab(1))!;
    await w.pending.remove(sittingId, a);
    const view = (await w.pending.forTab(1))!;
    expect(view.captures.map((x) => x.quote)).toEqual(['two', 'three']);
    expect(w.unmarked).toEqual([{ tabId: 1, captureIds: [a] }]);
    await w.pending.discardAll(view.sittingId);
    expect(await w.pending.forTab(1)).toBeNull();
    expect(await w.captures.list()).toEqual([]);
    expect(w.unmarked).toEqual([
      { tabId: 1, captureIds: [a] },
      { tabId: 1, captureIds: [b, c] },
    ]);
    expect(w.calls).toEqual([]);
  });

  it('× of a capture outside the sitting, or no longer pending, removes nothing and clears no mark', async () => {
    const w = world();
    const a = await w.stage('one');
    const { sittingId } = (await w.pending.forTab(1))!;
    w.tabs.set(2, { url: OTHER, incognito: false });
    const other = await w.stage('elsewhere', 2);
    await w.pending.remove(sittingId, other);
    expect((await w.captures.get(other))?.state).toBe('pending');
    await w.pending.capture(sittingId);
    await w.pending.remove(sittingId, a);
    expect((await w.captures.get(a))?.state).not.toBe('pending');
    expect(w.unmarked).toEqual([]);
  });

  it('a sitting whose tab left the page clears no marks there: that page is gone', async () => {
    const w = world();
    const a = await w.stage('one');
    const { sittingId } = (await w.pending.forTab(1))!;
    w.tabs.set(1, { url: OTHER, incognito: false });
    await w.pending.tabChanged(1);
    await w.pending.remove(sittingId, a);
    expect(await w.captures.get(a)).toBeNull();
    expect(w.unmarked).toEqual([]);
  });

  it('a tab with no content script any more: the captures still go', async () => {
    const w = world();
    await w.stage('one');
    const { sittingId } = (await w.pending.forTab(1))!;
    const quiet = new PendingWorker({
      captures: w.captures,
      sittings: createSittingStore({ adapter: w.adapter, now: w.clock.now }),
      jobs: w.jobs,
      tabInfo: w.tabInfo,
      settings: async () => w.settings,
      content: { unmark: async () => Promise.reject(new Error('Receiving end does not exist.')) },
    });
    await expect(quiet.discardAll(sittingId)).resolves.toBeUndefined();
    expect(await w.captures.list()).toEqual([]);
  });

  it('carry refuses a malformed mention', async () => {
    const w = world();
    await w.stage('one');
    const { sittingId } = (await w.pending.forTab(1))!;
    await expect(w.pending.carry(sittingId, { hints: [], mentions: ['@nope'] })).rejects.toThrow(/mention/);
  });

  it('pending is read again after the sidebar closes and the worker restarts (same storage)', async () => {
    const w = world();
    await w.stage('one');
    const again = new PendingWorker({
      captures: createCaptureStore({ adapter: w.adapter, now: w.clock.now }),
      sittings: createSittingStore({ adapter: w.adapter, now: w.clock.now }),
      jobs: w.jobs,
      tabInfo: w.tabInfo,
      settings: async () => w.settings,
    });
    expect((await again.forTab(1))?.captures.map((c) => c.quote)).toEqual(['one']);
  });

  it('navigation away keeps pending 24 h and offers it on return; the next gesture joins that sitting', async () => {
    const w = world();
    await w.stage('one');
    const first = (await w.pending.forTab(1))!.sittingId;
    w.tabs.set(1, { url: OTHER, incognito: false });
    await w.pending.tabChanged(1);
    expect(await w.pending.forTab(1)).toBeNull();
    w.clock.advance(SITTING_RETENTION_MS - 1);
    w.tabs.set(1, { url: PAGE, incognito: false });
    expect((await w.pending.forTab(1))?.captures).toHaveLength(1);
    await w.stage('two');
    const view = (await w.pending.forTab(1))!;
    expect(view.sittingId).toBe(first);
    expect(view.captures.map((c) => c.quote)).toEqual(['one', 'two']);
  });

  it('after 24 h away the pending captures are dropped, never sent', async () => {
    const w = world();
    await w.stage('one');
    w.tabs.set(1, { url: OTHER, incognito: false });
    await w.pending.tabChanged(1);
    w.clock.advance(SITTING_RETENTION_MS + 1);
    w.tabs.set(1, { url: PAGE, incognito: false });
    expect(await w.pending.forTab(1)).toBeNull();
    expect(await w.captures.list()).toEqual([]);
    expect(w.calls).toEqual([]);
  });

  it('a closed tab ends its sitting: kept 24 h, then dropped', async () => {
    const w = world();
    await w.stage('one');
    w.tabs.delete(1);
    await w.pending.tabChanged(1);
    w.tabs.set(2, { url: PAGE, incognito: false });
    expect((await w.pending.forTab(2))?.captures).toHaveLength(1);
    w.clock.advance(SITTING_RETENTION_MS + 1);
    expect(await w.pending.forTab(2)).toBeNull();
  });

  it('a page visit after Capture N starts a new sitting', async () => {
    const w = world();
    await w.stage('one');
    const first = (await w.pending.forTab(1))!.sittingId;
    await w.pending.capture(first);
    w.tabs.set(1, { url: OTHER, incognito: false });
    await w.pending.tabChanged(1);
    w.tabs.set(1, { url: PAGE, incognito: false });
    await w.stage('two');
    expect((await w.pending.forTab(1))!.sittingId).not.toBe(first);
  });

  it('no view for a tab that cannot be captured', async () => {
    const w = world();
    await w.stage('one');
    w.tabs.set(1, { url: PAGE, incognito: true });
    expect(await w.pending.forTab(1)).toBeNull();
    w.tabs.set(1, { url: 'chrome://settings', incognito: false });
    expect(await w.pending.forTab(1)).toBeNull();
  });
});

describe('deleted 24 h after the visit ends, whether or not anyone comes back', () => {
  /** Leave the page in tab 1: its sitting ends now. */
  const leave = async (w: ReturnType<typeof world>) => {
    w.tabs.set(1, { url: OTHER, incognito: false });
    await w.pending.tabChanged(1);
  };

  it('the sweep alone drops a sitting ended over 24 h ago: captures, payloads and the sitting record gone', async () => {
    const w = world();
    const id = await w.stagePage();
    const sittingId = (await w.captures.get(id))!.sittingId!;
    await leave(w);
    w.clock.advance(SITTING_RETENTION_MS - 1);
    await w.pending.purge();
    expect(await w.captures.get(id)).not.toBeNull();
    w.clock.advance(2);
    await w.pending.purge();
    expect(await w.captures.list()).toEqual([]);
    expect(await w.captures.body(id)).toBeNull();
    expect(await w.sittings.get(sittingId)).toBeNull();
    expect(w.calls).toEqual([]);
  });

  it('the sweep deletes an ended sitting with no pending captures left at once (Discard all, then leave)', async () => {
    const w = world();
    await w.stage('one');
    const sittingId = (await w.pending.forTab(1))!.sittingId;
    await w.pending.discardAll(sittingId);
    await leave(w);
    await w.pending.purge();
    expect(await w.sittings.list()).toEqual([]);
  });

  it('the sweep deletes an ended sitting whose captures all went with Capture N', async () => {
    const w = world();
    await w.stage('one');
    const sittingId = (await w.pending.forTab(1))!.sittingId;
    await w.pending.capture(sittingId);
    await leave(w);
    await w.pending.purge();
    expect(await w.sittings.get(sittingId)).toBeNull();
  });

  it('the sweep keeps an open sitting with no pending captures: later gestures on the visit join it', async () => {
    const w = world();
    await w.stage('one');
    const sittingId = (await w.pending.forTab(1))!.sittingId;
    await w.pending.capture(sittingId);
    await w.pending.purge();
    expect(await w.sittings.get(sittingId)).not.toBeNull();
  });

  it('an open sitting whose tab is gone is ended by the sweep, then dropped 24 h later', async () => {
    const w = world();
    await w.stage('one');
    const sittingId = (await w.pending.forTab(1))!.sittingId;
    w.tabs.delete(1);
    await w.pending.purge();
    expect((await w.sittings.get(sittingId))?.endedAt).toBe(w.clock.now());
    w.clock.advance(SITTING_RETENTION_MS + 1);
    await w.pending.purge();
    expect(await w.sittings.get(sittingId)).toBeNull();
    expect(await w.captures.list()).toEqual([]);
  });

  it('an open sitting whose tab now shows another page is ended by the sweep, then dropped 24 h later', async () => {
    const w = world();
    await w.stage('one');
    const sittingId = (await w.pending.forTab(1))!.sittingId;
    // The worker missed the navigation (it was not running).
    w.tabs.set(1, { url: OTHER, incognito: false });
    await w.pending.purge();
    expect((await w.sittings.get(sittingId))?.endedAt).toBe(w.clock.now());
    w.clock.advance(SITTING_RETENTION_MS + 1);
    await w.pending.purge();
    expect(await w.captures.list()).toEqual([]);
  });

  it('an open sitting whose tab still shows its page is left open', async () => {
    const w = world();
    await w.stage('one');
    const sittingId = (await w.pending.forTab(1))!.sittingId;
    w.clock.advance(SITTING_RETENTION_MS + 1);
    await w.pending.purge();
    expect((await w.sittings.get(sittingId))?.endedAt).toBeUndefined();
    expect(await w.captures.list()).toHaveLength(1);
  });

  it('expired pending captures do not count toward the 500 cap: the next stage purges first', async () => {
    const w = world();
    const s = await w.sittings.create('https://example.com/old', 7, 'work');
    for (let i = 0; i < PENDING_CAPTURE_LIMIT; i++) {
      await w.captures.stage(
        {
          kind: 'selection',
          url: 'https://example.com/old',
          title: 'Old',
          sourceKey: `sk-${i}`,
          fingerprint: `fp-${i}`,
          hints: [],
          mentions: [],
          profile: 'work',
          sittingId: s.id,
          serverOrigin: SERVER,
        },
        `q${i}`,
      );
    }
    await w.sittings.end(s.id);
    w.clock.advance(SITTING_RETENTION_MS + 1);
    await expect(w.stage('fresh')).resolves.toEqual(expect.any(String));
    expect((await w.captures.list()).map((c) => c.anchor?.exact)).toEqual(['fresh']);
  });

  it('concurrent sweeps drop each capture once', async () => {
    const w = world();
    await w.stage('one');
    await leave(w);
    w.clock.advance(SITTING_RETENTION_MS + 1);
    await expect(Promise.all([w.pending.purge(), w.pending.purge(), w.pending.purge()])).resolves.toBeDefined();
    expect(await w.captures.list()).toEqual([]);
    expect(await w.sittings.list()).toEqual([]);
  });
});

describe('the ingest preview of a pending page capture', () => {
  /** The requests tab `tabId` got, in order: 'page', 'server' or 'none'. */
  const shows = (w: ReturnType<typeof world>, tabId = 1) => w.shown.filter((x) => x.tabId === tabId).map((x) => x.request.show);

  it('staging a page capture holds its tab as capture:<id>: the preview is drawn; a selection or note holds nothing', async () => {
    const w = world();
    const hold = jest.spyOn(w.previews, 'hold');
    await w.stage('one');
    await w.stageNote('a thought');
    await w.settle();
    expect(hold).not.toHaveBeenCalled();
    const id = await w.stagePage();
    await w.settle();
    expect(hold.mock.calls).toEqual([[1, `capture:${id}`]]);
    expect(shows(w)).toEqual(['page']);
    expect(w.calls).toEqual([]);
  });

  it.each<[string, (w: ReturnType<typeof world>, sittingId: string, id: string) => Promise<unknown>]>([
    ['×', (w, sittingId, id) => w.pending.remove(sittingId, id)],
    ['Discard all', (w, sittingId) => w.pending.discardAll(sittingId)],
    ['Capture N', (w, sittingId) => w.pending.capture(sittingId)],
  ])('%s releases the hold: the preview comes off', async (_, act) => {
    const w = world();
    const release = jest.spyOn(w.previews, 'release');
    await w.stage('one');
    const id = await w.stagePage();
    const { sittingId } = (await w.pending.forTab(1))!;
    await act(w, sittingId, id);
    await w.settle();
    expect(release.mock.calls).toEqual([[1, `capture:${id}`]]);
    expect(shows(w)).toEqual(['page', 'none']);
  });

  it('a batch refused at the daily limit keeps the hold: the capture is still pending', async () => {
    const w = world();
    const release = jest.spyOn(w.previews, 'release');
    await w.stagePage();
    const { sittingId } = (await w.pending.forTab(1))!;
    w.setDailyLimit(0);
    await expect(w.pending.capture(sittingId)).rejects.toBeDefined();
    await w.settle();
    expect(release).not.toHaveBeenCalled();
    expect(shows(w)).toEqual(['page']);
  });

  it('× of a selection releases nothing; the page capture still holds the preview', async () => {
    const w = world();
    const release = jest.spyOn(w.previews, 'release');
    const a = await w.stage('one');
    await w.stagePage();
    const { sittingId } = (await w.pending.forTab(1))!;
    await w.pending.remove(sittingId, a);
    await w.settle();
    expect(release).not.toHaveBeenCalled();
    expect(shows(w)).toEqual(['page']);
  });

  it('the form holding the same tab keeps the preview on after the pending capture lets go', async () => {
    const w = world();
    await w.previews.hold(1, `${FORM_HOLDER}:1`);
    const id = await w.stagePage();
    const { sittingId } = (await w.pending.forTab(1))!;
    await w.pending.remove(sittingId, id);
    await w.settle();
    expect(shows(w)).toEqual(['page', 'page', 'page']);
    await w.previews.release(1, `${FORM_HOLDER}:1`);
    expect(shows(w)).toEqual(['page', 'page', 'page', 'none']);
  });

  it('include anyway: offered while the page capture holds the preview, added to that capture, gone once it lets go', async () => {
    const w = world();
    const req = () => w.shown.filter((x) => x.tabId === 1).map((x) => x.request);
    await w.previews.hold(1, `${FORM_HOLDER}:1`);
    // The form alone: nothing to include into.
    expect(req()).toStrictEqual([{ show: 'page' }]);
    expect(w.pending.heldPage(1, PAGE)).toBeUndefined();
    await expect(w.capture.include({ tabId: 1, url: PAGE }, { selector: 'div.ad' })).rejects.toMatchObject({ name: 'NothingToInclude' });

    const id = await w.stagePage();
    await w.settle();
    expect(req().at(-1)).toStrictEqual({ show: 'page', includable: true });
    expect(w.pending.heldPage(1, `${PAGE}#comments`)).toBe(id);
    expect(w.pending.heldPage(2, PAGE)).toBeUndefined();
    expect(w.pending.heldPage(1, OTHER)).toBeUndefined();

    await expect(w.capture.include({ tabId: 1, url: PAGE }, { selector: 'div.ad' })).resolves.toEqual({ captureId: id });
    expect(await w.pending.includeOf(1, PAGE)).toEqual(['div.ad']);
    expect(await w.captures.body(id)).toBe(`the article at ${PAGE}\n\nblock div.ad`);
    // A preview drawn again starts from what is included.
    await w.previews.hold(1, `${FORM_HOLDER}:2`);
    expect(req().at(-1)).toStrictEqual({ show: 'page', includable: true, include: ['div.ad'] });
    expect(w.calls).toEqual([]);

    const { sittingId } = (await w.pending.forTab(1))!;
    await w.pending.capture(sittingId);
    await w.settle();
    expect(w.pending.heldPage(1, PAGE)).toBeUndefined();
    expect(await w.pending.includeOf(1, PAGE)).toBeNull();
    expect(req().at(-1)).toStrictEqual({ show: 'page' });
    await w.jobs.settled();
    expect(w.calls.map((c) => c.body.content)).toEqual([`the article at ${PAGE}\n\nblock div.ad`]);
  });

  it('the tab leaving the page releases the hold there; the pending capture is kept', async () => {
    const w = world();
    const release = jest.spyOn(w.previews, 'release');
    const id = await w.stagePage();
    w.tabs.set(1, { url: OTHER, incognito: false });
    await w.pending.tabChanged(1);
    await w.settle();
    expect(release.mock.calls).toEqual([[1, `capture:${id}`]]);
    expect((await w.captures.get(id))?.state).toBe('pending');
  });

  it('a repository page on a local server: one dry run for the root, however many holds (once per repo)', async () => {
    const w = world();
    w.settings.serverUrl = 'http://127.0.0.1:8484';
    w.tabs.set(1, { url: `${REPO}/tree/main?tab=readme`, incognito: false });
    await w.previews.hold(1, `${FORM_HOLDER}:1`);
    const id = await w.stagePage();
    const { sittingId } = (await w.pending.forTab(1))!;
    await w.pending.remove(sittingId, id);
    await w.stagePage();
    await w.settle();
    // Form, capture, drawn again when the capture let go (the form stays), the next capture.
    expect(shows(w)).toEqual(['server', 'server', 'server', 'server']);
    expect(w.dryRuns).toEqual([{ url: REPO, pipeline: 'url.repo' }]);
  });

  it('a repository page on a remote server: the label without any dry run', async () => {
    const w = world();
    w.tabs.set(1, { url: REPO, incognito: false });
    await w.stagePage();
    await w.settle();
    expect(shows(w)).toEqual(['server']);
    expect(w.dryRuns).toEqual([]);
  });
});

describe('list items in the sitting', () => {
  it('picked items are pending captures of kind item in the page visit, listed by title; nothing sent', async () => {
    const w = world();
    const sel = await w.stage('one');
    const ids = await w.stageItems(['a', 'b']);
    const view = (await w.pending.forTab(1))!;
    expect(view.captures.map((c) => c.id)).toEqual([sel, ...ids]);
    expect(view.captures.slice(1)).toEqual([
      { id: ids[0], kind: 'item', title: 'a' },
      { id: ids[1], kind: 'item', title: 'b' },
    ]);
    expect(new Set((await w.captures.list()).map((c) => c.sittingId))).toEqual(new Set([view.sittingId]));
    expect(w.calls).toEqual([]);
  });

  it('Scope: N selected is the pending items; M on the page comes from the picker in the tab', async () => {
    const w = world();
    await w.stageItems(['a', 'b']);
    w.picker.answer = { selected: 2, onPage: 12 };
    expect((await w.pending.forTab(1))!.scope).toEqual({ selected: 2, onPage: 12 });
    expect(w.itemAsks).toEqual([{ tabId: 1, op: 'scope' }]);
  });

  it('Scope: no answer from the page shows the selected count alone; no item pending, no Scope and no ask', async () => {
    const w = world();
    await w.stage('one');
    expect((await w.pending.forTab(1))!.scope).toBeUndefined();
    expect(w.itemAsks).toEqual([]);
    await w.stageItems(['a']);
    w.picker.answer = null;
    expect((await w.pending.forTab(1))!.scope).toEqual({ selected: 1 });
  });

  it('all on this page: the sitting tab’s picker is asked to select every candidate', async () => {
    const w = world();
    await w.stageItems(['a']);
    const { sittingId } = (await w.pending.forTab(1))!;
    w.picker.answer = { selected: 4, onPage: 4 };
    await w.pending.selectAllItems(sittingId);
    expect(w.itemAsks.at(-1)).toEqual({ tabId: 1, op: 'all' });
  });

  it('all on this page: a tab that does not answer, or a sitting that ended, is refused with a reason', async () => {
    const w = world();
    await w.stageItems(['a']);
    const { sittingId } = (await w.pending.forTab(1))!;
    w.picker.answer = null;
    await expect(w.pending.selectAllItems(sittingId)).rejects.toThrow(/pick an item on the page again/i);
    w.tabs.set(1, { url: OTHER, incognito: false });
    await w.pending.tabChanged(1);
    w.itemAsks.length = 0;
    await expect(w.pending.selectAllItems(sittingId)).rejects.toThrow();
    expect(w.itemAsks).toEqual([]);
  });

  it('Capture N sends every item and the other captures as one batch sharing the sitting id, each counted', async () => {
    const w = world();
    await w.stage('one');
    await w.stageItems(['a', 'b']);
    const { sittingId } = (await w.pending.forTab(1))!;
    await expect(w.pending.capture(sittingId)).resolves.toEqual({ count: 3 });
    await w.jobs.settled();
    expect(w.calls.map((c) => c.path).sort()).toEqual(['/api/v1/capture/item', '/api/v1/capture/item', '/api/v1/capture/selection']);
    expect(new Set(w.calls.map((c) => c.body.sitting_id))).toEqual(new Set([sittingId]));
  });

  it("Capture N after a server change holds the items staged for the other server with their own profile; those of the server in effect get its pick", async () => {
    const w = world();
    const [onA] = await w.stageItems(['a']);
    w.settings.serverUrl = 'http://kb-b.test:8080';
    w.settings.profile = 'beta';
    const [onB] = await w.stageItems(['b']);
    const { sittingId } = (await w.pending.forTab(1))!;
    w.settings.profile = 'gamma';
    await w.pending.capture(sittingId);
    await w.jobs.settled();
    expect(await w.captures.get(onA)).toMatchObject({ state: 'held', error: 'server-changed', serverOrigin: SERVER, profile: 'work' });
    expect((await w.captures.get(onB))?.profile).toBe('gamma');
    expect(w.calls.map((c) => [c.origin, c.path, c.body.profile])).toEqual([['http://kb-b.test:8080', '/api/v1/capture/item', 'gamma']]);
  });

  describe('more than 50 items at once need the user\'s yes (spend bound)', () => {
    const titles = (n: number) => Array.from({ length: n }, (_, i) => `p${i}`);

    it('the view names the embedder kind the worker knows for the server; null while not known', async () => {
      const w = world();
      await w.stageItems(['a']);
      expect((await w.pending.forTab(1))!.embedding).toBeNull();
      w.embeddings.set(SERVER, 'hosted');
      expect((await w.pending.forTab(1))!.embedding).toBe('hosted');
    });

    it('Capture N with 50 items sends without a yes', async () => {
      const w = world();
      await w.stageItems(titles(50));
      await w.stage('one');
      const { sittingId } = (await w.pending.forTab(1))!;
      await expect(w.pending.capture(sittingId)).resolves.toEqual({ count: 51 });
      await w.jobs.settled();
      expect(w.calls).toHaveLength(51);
    });

    it('Capture N with 51 items and no yes is refused whole: NeedsConfirmation, nothing counted or sent, all still pending', async () => {
      const w = world();
      await w.stageItems(titles(51));
      const { sittingId } = (await w.pending.forTab(1))!;
      await expect(w.pending.capture(sittingId)).rejects.toMatchObject({ name: 'NeedsConfirmation' });
      await expect(w.pending.capture(sittingId, { confirmed: false })).rejects.toMatchObject({ name: 'NeedsConfirmation' });
      await w.jobs.settled();
      expect(w.calls).toEqual([]);
      expect((await w.captures.list()).every((c) => c.state === 'pending')).toBe(true);
    });

    it('Capture N with 51 items and the yes sends all 51', async () => {
      const w = world();
      await w.stageItems(titles(51));
      const { sittingId } = (await w.pending.forTab(1))!;
      await expect(w.pending.capture(sittingId, { confirmed: true })).resolves.toEqual({ count: 51 });
      await w.jobs.settled();
      expect(w.calls.filter((c) => c.path === '/api/v1/capture/item')).toHaveLength(51);
    });

    it('all on this page confirmed in the sidebar tells the picker, which asks no more', async () => {
      const w = world();
      await w.stageItems(['a']);
      const { sittingId } = (await w.pending.forTab(1))!;
      w.picker.answer = { selected: 51, onPage: 51 };
      await w.pending.selectAllItems(sittingId, { confirmed: true });
      expect(w.itemAsks.at(-1)).toEqual({ tabId: 1, op: 'all', confirmed: true });
    });

    it('a confirmed option that is not a boolean is refused', async () => {
      const w = world();
      await w.stageItems(['a']);
      const { sittingId } = (await w.pending.forTab(1))!;
      await expect(w.pending.capture(sittingId, { confirmed: 'yes' } as never)).rejects.toThrow(TypeError);
      await expect(w.pending.selectAllItems(sittingId, { confirmed: 1 } as never)).rejects.toThrow(TypeError);
    });
  });

  it('unstage (toggle off): drops only pending items of the sender tab’s open visit of its page', async () => {
    const w = world();
    const sel = await w.stage('one');
    const [a, b] = await w.stageItems(['a', 'b']);
    w.tabs.set(2, { url: PAGE, incognito: false });
    // Another tab on the same page, a selection, an unknown id: skipped.
    await expect(w.pending.unstage({ tabId: 2, url: PAGE }, { captureIds: [a] })).resolves.toEqual({ removed: 0 });
    await expect(w.pending.unstage({ tabId: 1, url: `${PAGE}#x` }, { captureIds: [sel, 'nope', a] })).resolves.toEqual({ removed: 1 });
    expect((await w.captures.list()).map((c) => c.id).sort()).toEqual([sel, b].sort());
    // A malformed request removes nothing.
    await expect(w.pending.unstage({ tabId: 1, url: PAGE }, { captureIds: 'x' } as never)).rejects.toBeInstanceOf(TypeError);
    expect(w.unmarked).toEqual([]);
    expect(w.calls).toEqual([]);
  });

  it('× on an item in the sidebar removes it and tells the page, which deselects it', async () => {
    const w = world();
    const [a] = await w.stageItems(['a', 'b']);
    const { sittingId } = (await w.pending.forTab(1))!;
    await w.pending.remove(sittingId, a);
    expect(w.unmarked).toEqual([{ tabId: 1, captureIds: [a] }]);
  });
});
