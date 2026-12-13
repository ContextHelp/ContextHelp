/** @jest-environment node */
/**
 * Capture mode in the worker (FR-20): every gesture on a page visit stages
 * a pending capture in that visit's sitting and sends nothing; "Capture N"
 * sends the sitting's pending captures as one batch, each its own body,
 * sharing the sitting id, with the carry applied to every one. Pending
 * captures outlive the page for 24 h and come back on return.
 */
import { createFakeAlarms, createFakeClock, createMemoryStorageAdapter } from '@exo/testing';
import { createApiClient } from '../api/client';
import type { ExtractResult } from '../content/protocol';
import { createCaptureJobs } from '../jobs/registry';
import { createCaptureStore } from '../models/captures';
import { createDailyLimit } from '../models/daily-limit';
import type { OutboundRules } from '../models/outbound';
import { SITTING_RETENTION_MS, createSittingStore } from '../models/sittings';
import { isLimitReached, type CaptureMeta } from '../services/contracts';
import { CaptureWorker, type CaptureSettings, type SelectionDraft, type TabFacts } from './capture';
import { PendingWorker } from './pending';

const SERVER = 'http://kb.test:8080';
const PAGE = 'https://example.com/post';
const OTHER = 'https://example.com/other';

const draft = (selection: string): SelectionDraft => ({
  selection,
  title: 'A post',
  stance: 'agree',
  anchor: { exact: selection, prefix: '', suffix: '' },
});

function world() {
  const clock = createFakeClock({ start: 1_000_000 });
  const adapter = createMemoryStorageAdapter();
  const calls: { path: string; body: Record<string, unknown> }[] = [];
  const settings: CaptureSettings = {
    serverUrl: SERVER,
    profile: '',
    defaultProfile: '',
    defaultPipeline: '',
    rules: { domainAllow: [], domainDeny: [], redactEnabled: true, redactCustom: [] } as OutboundRules,
  };
  let dailyLimit = 500;
  let target = 'work';
  const fetchImpl = async (url: string, init: RequestInit) => {
    calls.push({ path: new URL(url).pathname, body: JSON.parse(String(init.body)) as Record<string, unknown> });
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
    limit: createDailyLimit({ adapter, now: clock.now, limit: () => dailyLimit }),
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
  const pending = new PendingWorker({ captures, sittings, jobs, tabInfo, targetProfile: async () => target });
  const capture = new CaptureWorker({
    captures,
    jobs,
    tabs: { ensure: async () => undefined },
    tabInfo,
    content: {
      extract: async (): Promise<ExtractResult> => {
        if (!extracted) throw new Error('not used');
        return extracted;
      },
    },
    settings: async () => settings,
    server: async () => connect(),
    highlightStance: async () => 'neutral',
    isOwner: async () => true,
    sittingFor: (url, tabId) => pending.sittingFor(url, tabId),
    now: clock.now,
  });
  const stage = async (text: string, tabId = 1) =>
    (await capture.stageSelection({ tabId, url: tabs.get(tabId)!.url! }, draft(text))).captureId;
  /** A sidebar form request on tab 1, the content script answering with `r`. */
  const request = async (r: ExtractResult, meta: CaptureMeta) => {
    extracted = r;
    return (await capture.request({ kind: r.kind, tabId: 1, meta })).captureId;
  };
  return {
    adapter,
    tabInfo,
    request,
    clock,
    calls,
    captures,
    jobs,
    tabs,
    pending,
    stage,
    setTarget: (p: string) => (target = p),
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

  it('× removes one; Discard all leaves none; nothing is sent', async () => {
    const w = world();
    const [a] = [await w.stage('one'), await w.stage('two'), await w.stage('three')];
    await w.captures.discard(a);
    const view = (await w.pending.forTab(1))!;
    expect(view.captures.map((c) => c.quote)).toEqual(['two', 'three']);
    await w.pending.discardAll(view.sittingId);
    expect(await w.pending.forTab(1)).toBeNull();
    expect(await w.captures.list()).toEqual([]);
    expect(w.calls).toEqual([]);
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
      targetProfile: async () => 'work',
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
