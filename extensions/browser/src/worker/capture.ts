import type { ApiClient } from '../api/client';
import type { ExtractKind, ExtractResult } from '../content/protocol';
import type { ServerCapture } from '../data/source';
import { outcomeOf } from '../jobs/job-poll';
import { ANCHOR_CONTEXT, type QuoteAnchor } from '../content/selection';
import { outboundCapture } from '../jobs/capture-submit';
import type { CaptureJobs } from '../jobs/registry';
import {
  GRANT_DENIED,
  isStanceValue,
  originOf,
  type Capture,
  type CaptureStore,
  type NewCapture,
  type Stance,
} from '../models/captures';
import { DAILY_CAPTURE_LIMIT } from '../models/daily-limit';
import { effectiveServer } from '../env/server-url';
import { CaptureRefused, checkDomain, type OutboundRules } from '../models/outbound';
import { SETTINGS_DEFAULTS } from '../models/settings';
import { LimitReached, type CaptureMeta, type CaptureRequest, type CaptureService } from '../services/contracts';
import { isValidMention } from '../hint';
import { REPO_PIPELINE, routePipeline } from '../services/pipeline';
import { fingerprint, isCapturable, sourceKey } from '../url/normalize';
import { readRules, type ApiServiceDeps } from './api';
import type { Store } from './settings';

/** A re-clip of the same content within this window answers the earlier capture. */
export const DEDUPE_WINDOW_MS = 60_000;

/** The user refused host access for the tab's site. Thrown by `TabAccess`; matched by name. */
export class GrantDenied extends Error {
  override readonly name = 'GrantDenied';
  constructor() {
    super(GRANT_DENIED);
  }
}

/**
 * Pending captures kept per profile and server origin: the daily limit, so
 * one day's worth (a long list page included) always fits.
 */
export const PENDING_CAPTURE_LIMIT = DAILY_CAPTURE_LIMIT;

/**
 * Staging refused: `PENDING_CAPTURE_LIMIT` captures already wait for this
 * profile and server. Nothing was stored. Matched by name: it crosses RPC
 * as plain data; the message is fixed.
 */
export class StagingFull extends Error {
  override readonly name = 'StagingFull';
  constructor() {
    super(`${PENDING_CAPTURE_LIMIT} captures are already waiting. Capture or discard some, then clip again.`);
  }
}

/** What the browser reports for a tab; `url` is absent when it is withheld. */
export interface TabFacts {
  url?: string;
  incognito: boolean;
}

/** Reads a tab's facts from the browser, never from its page. */
export interface TabInfo {
  get(tabId: number): Promise<TabFacts>;
}

const isGrantDenied = (e: unknown): e is GrantDenied =>
  typeof e === 'object' && e !== null && (e as { name?: unknown }).name === 'GrantDenied';

/** Makes a tab's content script answer extract requests. */
export interface TabAccess {
  /**
   * Host access for the tab's origin granted and the content script in
   * place. Rejects with `GrantDenied` when the user refuses; any other
   * rejection passes through to the caller.
   */
  ensure(tabId: number): Promise<void>;
}

/** The content script protocol, as the worker calls it per tab. */
export interface ContentClient {
  extract(tabId: number, kind: ExtractKind): Promise<ExtractResult>;
}

/** The settings a capture is staged with, read once per request. */
export interface CaptureSettings {
  /** The server in effect; the capture is bound to its origin. */
  serverUrl: string;
  defaultProfile: string;
  defaultPipeline: string;
  rules: OutboundRules;
}

export interface CaptureSettingsStores {
  serverUrl: Store<string>;
  /** Used when the saved server URL does not pass the check. */
  defaultServerUrl: string;
  defaultProfile: Store<string>;
  defaultPipeline: Store<string>;
  rules: ApiServiceDeps['rules'];
}

/**
 * The stance a new highlight starts with, as set in options; a stored value
 * outside the five reads as the default.
 */
export async function readHighlightStance(store: Store<Stance | null>): Promise<Stance | null> {
  await store.ready;
  const v: unknown = store.get();
  return v === null || isStanceValue(v) ? v : SETTINGS_DEFAULTS.defaultHighlightStance;
}

/** The capture settings in `stores`, read once each, after they load. */
export async function readCaptureSettings(stores: CaptureSettingsStores): Promise<CaptureSettings> {
  const { serverUrl, defaultServerUrl, defaultProfile, defaultPipeline } = stores;
  await Promise.all([serverUrl.ready, defaultProfile.ready, defaultPipeline.ready]);
  return {
    serverUrl: effectiveServer(serverUrl.get(), defaultServerUrl),
    defaultProfile: defaultProfile.get(),
    defaultPipeline: defaultPipeline.get(),
    rules: await readRules(stores.rules),
  };
}

/** The configured server and a client for it, read per call. */
export interface ServerAccess {
  serverUrl: string;
  api: Pick<ApiClient, 'recentCaptures'>;
}

export interface CaptureWorkerDeps {
  captures: CaptureStore;
  jobs: Pick<CaptureJobs, 'submit' | 'retry' | 'resend'>;
  server: () => Promise<ServerAccess>;
  tabs: TabAccess;
  tabInfo: TabInfo;
  content: ContentClient;
  settings: () => Promise<CaptureSettings>;
  /** The options default a highlight starts with (`readHighlightStance`). */
  highlightStance: () => Promise<Stance | null>;
  now?: () => number;
}

/** The captured text a capture of `r` stores and sends; a repository page sends none. */
function bodyOf(r: ExtractResult, pipeline: string | undefined): string {
  switch (r.kind) {
    case 'page':
      return pipeline === REPO_PIPELINE ? '' : (r.content ?? '');
    case 'selection':
      return r.selection ?? '';
    case 'element':
      return r.content ?? '';
  }
}

/**
 * The pipeline named in options, else host routing for a page; a selection
 * or element brings its own content, so no fetching pipeline is routed to
 * it and the server picks its default.
 */
function pipelineOf(kind: ExtractKind, url: string, defaultPipeline: string): string | undefined {
  if (defaultPipeline) return defaultPipeline;
  return kind === 'page' ? routePipeline(url) : undefined;
}

/**
 * SHA-256 of the body as it would be posted, redacted, without the
 * idempotency key; the anchor is included, so the same quote at another
 * place on the page is another capture.
 */
async function fingerprintOf(input: NewCapture, body: string, rules: OutboundRules): Promise<string> {
  const draft: Capture = { ...input, id: '', idempotencyKey: '', state: 'pending', createdAt: 0, updatedAt: 0 };
  const req = outboundCapture(draft, body, rules, { anchors: true });
  const { idempotency_key: _, ...rest } = req.body as { idempotency_key?: string };
  return fingerprint(JSON.stringify({ method: req.method, body: rest }));
}

const originOfPage = (url: string): string => new URL(url).origin;

/** The gesture's mentions; one that is not `@ns.name` is refused before anything is stored. */
export function checkedMentions(meta: Pick<CaptureMeta, 'mentions'>): string[] {
  const mentions = [...(meta.mentions ?? [])];
  for (const m of mentions) if (!isValidMention(m)) throw new Error('capture: invalid mention');
  return mentions;
}

/** The picked stance, as a field to spread; a value outside the five is refused. */
export function checkedStance(meta: Pick<CaptureMeta, 'stance'>): Pick<CaptureMeta, 'stance'> {
  if (meta.stance === undefined) return {};
  if (!isStanceValue(meta.stance)) throw new Error('capture: invalid stance');
  return { stance: meta.stance };
}

type Common = Pick<NewCapture, 'hints' | 'mentions' | 'profile' | 'note' | 'stance' | 'sittingId' | 'serverOrigin'>;

/** What every capture of a gesture carries besides the page itself. */
function commonOf(meta: CaptureMeta, defaultProfile: string, serverOrigin: string): Common {
  const profile = (meta.profile ?? defaultProfile).trim();
  const note = meta.note?.trim() ?? '';
  return {
    hints: [...(meta.hints ?? [])],
    mentions: checkedMentions(meta),
    ...(profile ? { profile } : {}),
    ...(note ? { note } : {}),
    ...checkedStance(meta),
    // Sittings (capture mode) are not built yet.
    sittingId: '',
    serverOrigin,
  };
}

/**
 * The tab's URL, or `CaptureRefused` for a tab never captured: incognito,
 * not http(s) (or withheld), or on the configured server. Every path that
 * sends something about a tab (capture, note to inbox) refuses through it.
 */
export function capturableUrl(tab: TabFacts, serverOrigin: string): string {
  if (tab.incognito) throw new CaptureRefused('incognito');
  if (!isCapturable(tab.url)) throw new CaptureRefused('scheme');
  if (originOfPage(tab.url) === serverOrigin) throw new CaptureRefused('server');
  return tab.url;
}

/**
 * Who asked to stage from a page, as the browser stamped the message:
 * the sender's tab and its document URL. Never taken from the message.
 */
export interface PageSender {
  tabId: number;
  url: string;
}

/** What the in-page card opens with: the highlight stance from options, nothing else. */
// Type alias, not an interface: it crosses the message bus.
export type SelectionDefaults = { stance: Stance | null };

/**
 * A selection the in-page card stages. The page URL and the tab are not in
 * it: they come from the sender. `stance` is null when none is picked.
 */
// Type alias, not an interface: it crosses the message bus.
export type SelectionDraft = {
  selection: string;
  title: string;
  anchor?: QuoteAnchor;
  stance: Stance | null;
  note?: string;
  hints?: string[];
};

const isText = (v: unknown): v is string => typeof v === 'string';
const codePoints = (s: string) => Array.from(s).length;

function invalid(what: string): never {
  throw new TypeError(`capture: invalid selection draft (${what})`);
}

/**
 * The draft's fields, checked and copied: it comes from a script that
 * shares the page's process. Unknown fields are dropped.
 */
function checkDraft(d: unknown): SelectionDraft {
  if (typeof d !== 'object' || d === null) invalid('not an object');
  const v = d as Record<string, unknown>;
  if (!isText(v.selection) || !v.selection.trim()) invalid('selection');
  if (!isText(v.title)) invalid('title');
  if (v.note !== undefined && !isText(v.note)) invalid('note');
  if (v.hints !== undefined && !(Array.isArray(v.hints) && v.hints.every(isText))) invalid('hints');
  if (v.stance !== null && !isStanceValue(v.stance)) invalid('stance');
  let anchor: QuoteAnchor | undefined;
  if (v.anchor !== undefined) {
    const a = v.anchor as Record<string, unknown> | null;
    if (typeof a !== 'object' || a === null || !isText(a.exact) || !isText(a.prefix) || !isText(a.suffix)) invalid('anchor');
    if (codePoints(a.prefix) > ANCHOR_CONTEXT || codePoints(a.suffix) > ANCHOR_CONTEXT) invalid('anchor context');
    anchor = { exact: a.exact, prefix: a.prefix, suffix: a.suffix };
  }
  return {
    selection: v.selection,
    title: v.title,
    stance: v.stance,
    ...(anchor ? { anchor } : {}),
    ...(v.note !== undefined ? { note: v.note } : {}),
    ...(v.hints !== undefined ? { hints: [...v.hints] } : {}),
  };
}

/**
 * Capture staging and submit, served by the worker to extension pages. A
 * gesture names a tab and a kind; the worker reads the tab's facts from the
 * browser and refuses an incognito tab, a page that is not http(s) or one
 * on the configured server, and a page the domain lists refuse, before the
 * tab is touched or anything is stored. It then makes the tab ready, asks its
 * content script for the content, stages a pending capture bound to the
 * configured server and returns its id. Nothing is sent until "Capture N"
 * (`submit`), which counts against the daily limit (ADR-092 rules 4, 27).
 * The domain lists and redaction apply when staging (the fingerprint) and
 * again on every send. `stageSelection` is the in-page card's way in: the
 * same refusals and staging, for a selection the card already holds;
 * `selectionDefaults` answers what the card opens with, behind the same
 * refusals. At most `PENDING_CAPTURE_LIMIT` captures wait per profile and
 * server; one more is refused with `StagingFull`, on every path.
 */
export class CaptureWorker implements CaptureService {
  private readonly now: () => number;

  constructor(private readonly deps: CaptureWorkerDeps) {
    this.now = deps.now ?? Date.now;
  }

  async request({ kind, tabId, meta }: CaptureRequest): Promise<{ captureId: string }> {
    const { captures, tabs, tabInfo, content } = this.deps;
    if (meta.stance !== undefined && !isStanceValue(meta.stance)) throw new TypeError('capture: invalid stance');
    const s = await this.deps.settings();
    // Stamped here from the settings, never from the caller.
    const serverOrigin = originOf(s.serverUrl);
    const common = commonOf(meta, s.defaultProfile, serverOrigin);

    // The page URL is the browser's, never the content script's.
    const url = capturableUrl(await tabInfo.get(tabId), serverOrigin);
    checkDomain(url, s.rules);

    try {
      await tabs.ensure(tabId);
    } catch (e) {
      if (!isGrantDenied(e)) throw e;
      // Kept until discarded, so only the site, not the page.
      const refused = await captures.refuse(
        { ...common, kind, url: originOfPage(url), title: '', sourceKey: '', fingerprint: '' },
        GRANT_DENIED,
      );
      return { captureId: refused.id };
    }

    const r = await content.extract(tabId, kind);
    if (!isCapturable(r.url) || originOfPage(r.url) !== originOfPage(url)) throw new CaptureRefused('origin');
    return this.stage({ ...r, kind }, url, common, s);
  }

  /**
   * Stage a selection from the in-page card in the sender's tab. Identity
   * is the sender's: the tab facts come from the browser for `from.tabId`,
   * and `from.url` (the sending document) must be on the tab's origin. The
   * same refusals as `request`, before anything is stored; nothing is sent.
   */
  async stageSelection(from: PageSender, draft: SelectionDraft): Promise<{ captureId: string }> {
    const d = checkDraft(draft);
    const { s, serverOrigin, url } = await this.admit(from);
    const meta: CaptureMeta = {
      ...(d.note !== undefined ? { note: d.note } : {}),
      ...(d.hints ? { hints: d.hints } : {}),
      ...(d.stance ? { stance: d.stance } : {}),
    };
    const r: ExtractResult = {
      kind: 'selection',
      url,
      title: d.title,
      selection: d.selection,
      ...(d.anchor ? { anchor: d.anchor } : {}),
    };
    return this.stage(r, url, commonOf(meta, s.defaultProfile, serverOrigin), s);
  }

  /**
   * What the in-page card in the sender's tab opens with. A page refused
   * for staging is refused here too, the same way, before any setting is
   * read: a refused page gets the refusal, not the defaults.
   */
  async selectionDefaults(from: PageSender): Promise<SelectionDefaults> {
    await this.admit(from);
    return { stance: await this.deps.highlightStance() };
  }

  /**
   * The sender's page, if it may be captured: the tab's facts from the
   * browser, the sending document on the tab's origin, the domain lists.
   * Throws `CaptureRefused` or `CaptureOff`; reads nothing from the page.
   */
  private async admit(from: PageSender): Promise<{ s: CaptureSettings; serverOrigin: string; url: string }> {
    const s = await this.deps.settings();
    const serverOrigin = originOf(s.serverUrl);
    const url = capturableUrl(await this.deps.tabInfo.get(from.tabId), serverOrigin);
    if (!isCapturable(from.url) || originOfPage(from.url) !== originOfPage(url)) throw new CaptureRefused('origin');
    checkDomain(url, s.rules);
    return { s, serverOrigin, url };
  }

  /** Stage `r` from the page at `url`, or answer a recent duplicate. */
  private async stage(r: ExtractResult, url: string, common: Common, s: CaptureSettings): Promise<{ captureId: string }> {
    const { kind } = r;
    const pipeline = pipelineOf(kind, url, s.defaultPipeline);
    const body = bodyOf(r, pipeline);
    const discriminator = kind === 'selection' ? body : kind === 'element' ? (r.selector ?? '') : undefined;
    const input: NewCapture = {
      ...common,
      kind,
      url,
      title: r.title,
      sourceKey: await sourceKey(kind, url, discriminator),
      fingerprint: '',
      ...(pipeline ? { pipeline } : {}),
      ...(kind === 'selection' && r.anchor ? { anchor: { ...r.anchor } } : {}),
      ...(kind === 'element' && r.selector ? { selector: r.selector } : {}),
    };
    // Throws CaptureOff, before anything is stored, for a page the lists refuse.
    input.fingerprint = await fingerprintOf(input, body, s.rules);

    const all = await this.deps.captures.list();
    const since = this.now() - DEDUPE_WINDOW_MS;
    const recent = all.find(
      (c) => c.fingerprint === input.fingerprint && c.serverOrigin === common.serverOrigin && c.createdAt > since,
    );
    if (recent) return { captureId: recent.id };
    const profile = input.profile ?? '';
    const waiting = all.filter(
      (c) => c.state === 'pending' && c.serverOrigin === common.serverOrigin && (c.profile ?? '') === profile,
    ).length;
    if (waiting >= PENDING_CAPTURE_LIMIT) throw new StagingFull();
    return { captureId: (await this.deps.captures.stage(input, body)).id };
  }

  async submit(captureIds: string[]): Promise<void> {
    const r = await this.deps.jobs.submit(captureIds);
    if (!r.ok) throw new LimitReached(r);
  }

  retry(captureId: string): Promise<void> {
    return this.deps.jobs.retry(captureId);
  }

  async resend(captureId: string): Promise<void> {
    const r = await this.deps.jobs.resend(captureId);
    if (!r.ok) throw new LimitReached(r);
  }

  discard(captureId: string): Promise<void> {
    return this.deps.captures.discard(captureId);
  }

  list(): Promise<Capture[]> {
    return this.deps.captures.list();
  }

  async recent(): Promise<ServerCapture[]> {
    const { captures } = this.deps;
    const { serverUrl, api } = await this.deps.server();
    const origin = originOf(serverUrl);
    const { items } = await api.recentCaptures();
    const out: ServerCapture[] = [];
    for (const j of items) {
      // A capture still sent here whose job finished while no page was open.
      const outcome = outcomeOf(j);
      if (outcome) await captures.settleJob(origin, j.id, outcome);
      out.push({
        jobId: j.id,
        status: j.status,
        url: j.source,
        ...(j.result_id ? { objectId: j.result_id } : {}),
        ...(j.error ? { error: j.error } : {}),
        createdAt: j.created_at,
      });
    }
    return out;
  }
}
