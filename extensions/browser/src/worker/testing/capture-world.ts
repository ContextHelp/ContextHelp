/**
 * The capture worker's test world: real capture store, job runtime and API
 * client against a fake server that records every body; tabs, their
 * content scripts and the browser's tab facts are fakes the test sets.
 */
import { createFakeAlarms, createFakeClock, createMemoryStorageAdapter, type FakeClock } from '@exo/testing';
import { createApiClient } from '../../api/client';
import type { Embedding } from '../../assist/suggest';
import type { ExtractKind, ExtractResult, SelectionPeek } from '../../content/protocol';
import { createCaptureJobs, type CaptureJobs } from '../../jobs/registry';
import { createCaptureStore, type CaptureStore, type Stance } from '../../models/captures';
import type { StanceStyle } from '../../ui/stance';
import { seededCaptureCounter } from './day-counter';
import type { OutboundRules } from '../../models/outbound';
import type { CaptureMeta } from '../../services/contracts';
import { CaptureWorker, type CaptureSettings, type ExtractOptions, type GrantDenied, type TabFacts } from '../capture';

export const SERVER = 'http://kb.test:8080';

export interface Call {
  path: string;
  body: Record<string, unknown>;
}

export function world() {
  const clock: FakeClock = createFakeClock({ start: 1_000_000 });
  const adapter = createMemoryStorageAdapter();
  const calls: Call[] = [];
  const settings: CaptureSettings = {
    serverUrl: `${SERVER}/`,
    // Stamped by the worker: the session's pick on this server, else the options default.
    profile: '',
    pipeline: '',
    rules: { domainAllow: [], domainDeny: [], redactPreset: 'default' as const, redactCustom: [] } as OutboundRules,
  };
  let dailyLimit = 500;
  /** The options default a highlight starts with, as the worker reads it. */
  let highlightStance: Stance | null = 'neutral';
  let highlightReads = 0;
  /** The stance style from options, as the worker reads it. */
  let stanceStyle: StanceStyle = 'swatch';
  /** Whether the stored token is the owner's, as the worker's api answers it. */
  let isOwner: () => Promise<boolean> = async () => true;
  let ownerAsks = 0;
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
  const limit = seededCaptureCounter({ adapter, now: clock.now, limit: () => dailyLimit });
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
  /**
   * What the browser reports for a tab once `ensure` ran: the URL is
   * withheld until host access is granted, and the tab may have moved on.
   */
  const factsAfterEnsure = new Map<number, TabFacts>();
  const ensured: number[] = [];
  const extracted: { tabId: number; kind: ExtractKind; opts?: ExtractOptions }[] = [];
  const tabs = {
    deny: undefined as GrantDenied | undefined,
    async ensure(tabId: number) {
      ensured.push(tabId);
      const after = factsAfterEnsure.get(tabId);
      if (after) tabFacts.set(tabId, after);
      if (tabs.deny) throw tabs.deny;
    },
  };
  /** What each tab's content script answers a selection read; absent: no answer. */
  const selections = new Map<number, SelectionPeek | null>();
  const peeked: number[] = [];
  /** Runs as a tab's selection is read: the tab may move on, a setting change, meanwhile. */
  let duringPeek: (tabId: number) => void = () => undefined;
  /** Set: what every content script answers, as is (kind included). */
  let answer: ((tabId: number, kind: ExtractKind, opts?: ExtractOptions) => ExtractResult) | undefined;
  const stopped: number[] = [];
  const content = {
    async stopPick(tabId: number) {
      stopped.push(tabId);
    },
    async extract(tabId: number, kind: ExtractKind, opts?: ExtractOptions): Promise<ExtractResult> {
      extracted.push({ tabId, kind, ...(opts ? { opts } : {}) });
      if (answer) return answer(tabId, kind, opts);
      const r = pages.get(tabId);
      if (!r) throw new Error('no content script in tab');
      return { ...r, kind };
    },
    async selection(tabId: number): Promise<SelectionPeek | null> {
      peeked.push(tabId);
      duringPeek(tabId);
      return selections.has(tabId) ? selections.get(tabId)! : null;
    },
  };
  /** The pending page capture holding the tab's preview, as the pending list answers it; none by default. */
  let heldPage: (tabId: number, url: string) => string | undefined = () => undefined;
  /** The embedder kind the worker knows per server origin; absent: not known. */
  const embeddings = new Map<string, Embedding>();
  /** When the page was first captured, as the lookups answer it; none by default. */
  let capturedBefore: (url: string) => Promise<string | null> = async () => null;
  const capturedAsks: string[] = [];
  const worker = new CaptureWorker({
    captures,
    jobs,
    tabs,
    tabInfo,
    content,
    settings: async () => settings,
    server: async () => connect(),
    highlightStance: async () => {
      highlightReads++;
      return highlightStance;
    },
    stanceStyle: async () => stanceStyle,
    isOwner: () => {
      ownerAsks++;
      return isOwner();
    },
    capturedBefore: (url) => {
      capturedAsks.push(url);
      return capturedBefore(url);
    },
    ownerTimeoutMs: 20,
    pickIdleMs: 20,
    heldPage: (tabId, url) => heldPage(tabId, url),
    embedding: (origin) => embeddings.get(origin),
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
    selections,
    peeked,
    /** Set what happens while a selection is read. */
    whilePeeking: (f: (tabId: number) => void) => (duringPeek = f),
    tabs,
    tabFacts,
    factsAfterEnsure,
    ensured,
    extracted,
    stopped,
    worker,
    embeddings,
    setDailyLimit: (n: number) => (dailyLimit = n),
    /** Answer every extract with `fn`'s result, unchecked. */
    setAnswer: (fn: typeof answer) => (answer = fn),
    setHeldPage: (fn: typeof heldPage) => (heldPage = fn),
    setHighlightStance: (v: typeof highlightStance) => (highlightStance = v),
    highlightReads: () => highlightReads,
    setStanceStyle: (v: StanceStyle) => (stanceStyle = v),
    setIsOwner: (f: () => Promise<boolean>) => (isOwner = f),
    ownerAsks: () => ownerAsks,
    setCapturedBefore: (f: typeof capturedBefore) => (capturedBefore = f),
    /** The URLs the worker asked a captured-before time for. */
    capturedAsks,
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

export type World = ReturnType<typeof world>;
