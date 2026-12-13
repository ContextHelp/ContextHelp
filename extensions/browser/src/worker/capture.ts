import type { ApiClient } from '../api/client';
import type { ExtractKind, ExtractResult } from '../content/protocol';
import type { ServerCapture } from '../data/source';
import { outcomeOf } from '../jobs/job-poll';
import { ANCHOR_CONTEXT, type QuoteAnchor } from '../content/selection';
import { outboundCapture } from '../jobs/capture-submit';
import type { CaptureJobs } from '../jobs/registry';
import {
  GRANT_DENIED,
  isFeedbackList,
  isStanceValue,
  originOf,
  type Capture,
  type CaptureStore,
  type NewCapture,
  type Stance,
} from '../models/captures';
import { DAILY_CAPTURE_LIMIT } from '../models/daily-limit';
import {
  MAX_ANCHOR_EXACT_BYTES,
  MAX_NOTE_BYTES,
  MAX_SELECTION_BYTES,
  MAX_TITLE_CHARS,
  codePoints,
  utf8Bytes,
} from '../models/selection-draft';
import { effectiveServer } from '../env/server-url';
import { CaptureRefused, checkDomain, type OutboundRules } from '../models/outbound';
import { SETTINGS_DEFAULTS } from '../models/settings';
import { profileFor, type PickedProfile } from '../server-change';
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

/** A draft field the worker bounds. */
export type DraftField = 'selection' | 'title' | 'note' | 'anchor';

const TOO_LARGE_TEXT: Record<DraftField, string> = {
  selection: 'This selection is too large to capture.',
  title: 'The page title is too long to capture.',
  note: 'The note is too long to capture.',
  anchor: 'This selection is too large to capture.',
};

/**
 * A selection draft past a size limit (`models/selection-draft`). Nothing
 * was stored. Matched by name: it crosses RPC as plain data; the message is
 * fixed per field and never carries the draft.
 */
export class DraftTooLarge extends Error {
  override readonly name = 'DraftTooLarge';
  constructor(readonly field: DraftField) {
    super(TOO_LARGE_TEXT[field]);
  }
}

/** How long the card's defaults wait for the server to say whether the caller is the owner. */
export const OWNER_CHECK_TIMEOUT_MS = 1_000;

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
  /** The profile a capture that names none goes into: the session's (FR-22), else the options default. */
  profile: string;
  /** The options default profile, trimmed; empty when none. */
  defaultProfile: string;
  defaultPipeline: string;
  rules: OutboundRules;
}

export interface CaptureSettingsStores {
  serverUrl: Store<string>;
  /** Used when the saved server URL does not pass the check. */
  defaultServerUrl: string;
  defaultProfile: Store<string>;
  /** The session's active profile (src/models/session.ts); null or picked on another server: the options default. */
  activeProfile: Store<PickedProfile | null>;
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
  const { serverUrl, defaultServerUrl, defaultProfile, activeProfile, defaultPipeline } = stores;
  await Promise.all([serverUrl.ready, defaultProfile.ready, defaultPipeline.ready, activeProfile.ready]);
  const server = effectiveServer(serverUrl.get(), defaultServerUrl);
  return {
    serverUrl: server,
    profile: profileFor(activeProfile.get(), server) ?? defaultProfile.get(),
    defaultProfile: defaultProfile.get().trim(),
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
  /**
   * Whether the stored token is the server owner's: the worker's api
   * service (`ApiService.isOwner`), the source the sidebar's note hint uses.
   */
  isOwner: () => Promise<boolean>;
  /**
   * The sitting (page visit, FR-20) a capture staged now from `url` in
   * `tabId` joins (`PendingWorker.sittingFor`). Absent: captures are staged
   * outside any sitting.
   */
  sittingFor?: (url: string, tabId: number) => Promise<string>;
  /** `OWNER_CHECK_TIMEOUT_MS` unless set (tests). */
  ownerTimeoutMs?: number;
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
  // Neither the key nor the sitting: a re-clip on another visit is the same content.
  const { idempotency_key: _, sitting_id: _s, ...rest } = req.body as { idempotency_key?: string; sitting_id?: string };
  return fingerprint(JSON.stringify({ method: req.method, body: rest }));
}

const originOfPage = (url: string): string => new URL(url).origin;

/**
 * The profile a capture or note goes into. A profile the page names is
 * kept only when it is the session's on the server in effect or the
 * options default; any other (a sidebar still showing a pick made on
 * another server) is dropped, as if none was named (FR-22).
 */
export function profileOf(named: string | undefined, s: Pick<CaptureSettings, 'profile' | 'defaultProfile'>): string {
  const fallback = s.profile.trim();
  const n = named?.trim() ?? '';
  return n !== '' && (n === fallback || n === s.defaultProfile) ? n : fallback;
}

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

type Common = Pick<
  NewCapture,
  'hints' | 'mentions' | 'profile' | 'note' | 'stance' | 'suggestionsFeedback' | 'sittingId' | 'serverOrigin'
>;

/** The gesture's suggestions feedback, copied; a malformed list is refused before anything is stored. */
function checkedFeedback(meta: Pick<CaptureMeta, 'suggestionsFeedback'>): Pick<CaptureMeta, 'suggestionsFeedback'> {
  const fb = meta.suggestionsFeedback;
  if (fb === undefined) return {};
  if (!isFeedbackList(fb)) throw new TypeError('capture: invalid suggestions feedback');
  return fb.length ? { suggestionsFeedback: fb.map(({ value, kind, accepted }) => ({ value, kind, accepted })) } : {};
}

/**
 * What every capture of a gesture carries besides the page itself; the
 * profile by `profileOf`, the same rule on every path.
 */
function commonOf(meta: CaptureMeta, s: Pick<CaptureSettings, 'profile' | 'defaultProfile'>, serverOrigin: string): Common {
  const profile = profileOf(meta.profile, s);
  const note = meta.note?.trim() ?? '';
  return {
    hints: [...(meta.hints ?? [])],
    mentions: checkedMentions(meta),
    ...(profile ? { profile } : {}),
    ...(note ? { note } : {}),
    ...checkedStance(meta),
    ...checkedFeedback(meta),
    // Set when staged (`sittingFor`).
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

/**
 * What the in-page card opens with: the highlight stance from options, and
 * whether the caller is the server owner (which note notice it shows,
 * FR-16; false when unknown). Nothing else.
 */
// Type alias, not an interface: it crosses the message bus.
export type SelectionDefaults = { stance: Stance | null; owner: boolean };

/**
 * A selection the in-page card stages. The page URL and the tab are not in
 * it: they come from the sender. `stance` is null when none is picked. No
 * hints: the card has none to give, and a page must not add fields the
 * user never typed. Each field is bounded (`models/selection-draft`).
 */
// Type alias, not an interface: it crosses the message bus.
export type SelectionDraft = {
  selection: string;
  title: string;
  anchor?: QuoteAnchor;
  stance: Stance | null;
  note?: string;
};

const isText = (v: unknown): v is string => typeof v === 'string';

function invalid(what: string): never {
  throw new TypeError(`capture: invalid selection draft (${what})`);
}

/**
 * The draft's fields, checked, bounded and copied: it comes from a script
 * that shares the page's process. Unknown fields (hints included) are
 * dropped; a field past its limit is `DraftTooLarge`.
 */
function checkDraft(d: unknown): SelectionDraft {
  if (typeof d !== 'object' || d === null) invalid('not an object');
  const v = d as Record<string, unknown>;
  if (!isText(v.selection) || !v.selection.trim()) invalid('selection');
  if (!isText(v.title)) invalid('title');
  if (v.note !== undefined && !isText(v.note)) invalid('note');
  if (v.stance !== null && !isStanceValue(v.stance)) invalid('stance');
  let anchor: QuoteAnchor | undefined;
  if (v.anchor !== undefined) {
    const a = v.anchor as Record<string, unknown> | null;
    if (typeof a !== 'object' || a === null || !isText(a.exact) || !isText(a.prefix) || !isText(a.suffix)) invalid('anchor');
    if (codePoints(a.prefix) > ANCHOR_CONTEXT || codePoints(a.suffix) > ANCHOR_CONTEXT) invalid('anchor context');
    if (utf8Bytes(a.exact) > MAX_ANCHOR_EXACT_BYTES) throw new DraftTooLarge('anchor');
    anchor = { exact: a.exact, prefix: a.prefix, suffix: a.suffix };
  }
  if (utf8Bytes(v.selection) > MAX_SELECTION_BYTES) throw new DraftTooLarge('selection');
  if (codePoints(v.title) > MAX_TITLE_CHARS) throw new DraftTooLarge('title');
  if (v.note !== undefined && utf8Bytes(v.note) > MAX_NOTE_BYTES) throw new DraftTooLarge('note');
  return {
    selection: v.selection,
    title: v.title,
    stance: v.stance,
    ...(anchor ? { anchor } : {}),
    ...(v.note !== undefined ? { note: v.note } : {}),
  };
}

/** `p`, or `fallback` when it rejects or takes longer than `ms`. */
function within<T>(p: Promise<T>, ms: number, fallback: T): Promise<T> {
  return new Promise((resolve) => {
    const timer = setTimeout(() => resolve(fallback), ms);
    p.then(
      (v) => {
        clearTimeout(timer);
        resolve(v);
      },
      () => {
        clearTimeout(timer);
        resolve(fallback);
      },
    );
  });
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
 * server; one more is refused with `StagingFull`, on every path. Stages
 * for one profile and server run one at a time, so parallel calls cannot
 * pass the limit or stage one passage twice.
 */
export class CaptureWorker implements CaptureService {
  private readonly now: () => number;
  /** The tail of the stages running per profile and server origin. */
  private readonly staging = new Map<string, Promise<unknown>>();

  constructor(private readonly deps: CaptureWorkerDeps) {
    this.now = deps.now ?? Date.now;
  }

  async request({ kind, tabId, meta }: CaptureRequest): Promise<{ captureId: string }> {
    const { captures, tabs, tabInfo, content } = this.deps;
    if (meta.stance !== undefined && !isStanceValue(meta.stance)) throw new TypeError('capture: invalid stance');
    const s = await this.deps.settings();
    // Stamped here from the settings, never from the caller.
    const serverOrigin = originOf(s.serverUrl);
    const common = commonOf(meta, s, serverOrigin);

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
    return this.stage({ ...r, kind }, url, common, s, tabId);
  }

  /**
   * Stage a selection from the in-page card in the sender's tab. The draft
   * is checked and bounded first (`TypeError`, `DraftTooLarge`), before any
   * setting is read. Identity is the sender's: the tab facts come from the
   * browser for `from.tabId`, and `from.url` (the sending document) must be
   * on the tab's origin. The same refusals as `request`, before anything is
   * stored; nothing is sent.
   */
  async stageSelection(from: PageSender, draft: SelectionDraft): Promise<{ captureId: string }> {
    const d = checkDraft(draft);
    const { s, serverOrigin, url } = await this.admit(from);
    const meta: CaptureMeta = {
      ...(d.note !== undefined ? { note: d.note } : {}),
      ...(d.stance ? { stance: d.stance } : {}),
    };
    const r: ExtractResult = {
      kind: 'selection',
      url,
      title: d.title,
      selection: d.selection,
      ...(d.anchor ? { anchor: d.anchor } : {}),
    };
    return this.stage(r, url, commonOf(meta, s, serverOrigin), s, from.tabId);
  }

  /**
   * What the in-page card in the sender's tab opens with. A page refused
   * for staging is refused here too, the same way: to decide that, the
   * server URL and the domain lists are read (`admit`); the highlight
   * stance is not read and the owner not asked until the page is
   * admitted, and nothing is stored. A refused page gets the refusal, not
   * the defaults. `owner` is true only when the server says so in time
   * (`OWNER_CHECK_TIMEOUT_MS`); an error or no answer is false, so the card
   * shows the restricted note wording (FR-16).
   */
  async selectionDefaults(from: PageSender): Promise<SelectionDefaults> {
    await this.admit(from);
    const [stance, owner] = await Promise.all([
      this.deps.highlightStance(),
      within(this.deps.isOwner(), this.deps.ownerTimeoutMs ?? OWNER_CHECK_TIMEOUT_MS, false),
    ]);
    return { stance, owner: owner === true };
  }

  /**
   * The sender's page, if it may be captured: reads the server URL and the
   * domain lists from the settings, the tab's facts from the browser,
   * checks the sending document is on the tab's origin. Throws
   * `CaptureRefused` or `CaptureOff`; reads nothing from the page and
   * stores nothing.
   */
  private async admit(from: PageSender): Promise<{ s: CaptureSettings; serverOrigin: string; url: string }> {
    const s = await this.deps.settings();
    const serverOrigin = originOf(s.serverUrl);
    const url = capturableUrl(await this.deps.tabInfo.get(from.tabId), serverOrigin);
    if (!isCapturable(from.url) || originOfPage(from.url) !== originOfPage(url)) throw new CaptureRefused('origin');
    checkDomain(url, s.rules);
    return { s, serverOrigin, url };
  }

  /** Stage `r` from the page at `url` in `tabId`, or answer a recent duplicate. */
  private async stage(
    r: ExtractResult,
    url: string,
    common: Common,
    s: CaptureSettings,
    tabId: number,
  ): Promise<{ captureId: string }> {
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
    const profile = input.profile ?? '';
    return this.serially(`${common.serverOrigin}\n${profile}`, () => this.stageChecked(input, body, profile, tabId));
  }

  /** Run `fn` after every earlier stage for `key` settled, whatever their outcome. */
  private serially<T>(key: string, fn: () => Promise<T>): Promise<T> {
    const run = (this.staging.get(key) ?? Promise.resolve()).then(fn);
    const tail = run.catch(() => undefined);
    this.staging.set(key, tail);
    void tail.then(() => {
      if (this.staging.get(key) === tail) this.staging.delete(key);
    });
    return run;
  }

  /**
   * The dedupe answer, the cap and the write, for one stage at a time per
   * profile and server. The sitting is joined (or opened) only for a
   * capture actually written.
   */
  private async stageChecked(input: NewCapture, body: string, profile: string, tabId: number): Promise<{ captureId: string }> {
    const all = await this.deps.captures.list();
    const since = this.now() - DEDUPE_WINDOW_MS;
    const recent = all.find(
      (c) => c.fingerprint === input.fingerprint && c.serverOrigin === input.serverOrigin && c.createdAt > since,
    );
    if (recent) return { captureId: recent.id };
    const waiting = all.filter(
      (c) => c.state === 'pending' && c.serverOrigin === input.serverOrigin && (c.profile ?? '') === profile,
    ).length;
    if (waiting >= PENDING_CAPTURE_LIMIT) throw new StagingFull();
    const sittingId = this.deps.sittingFor ? await this.deps.sittingFor(input.url, tabId) : '';
    return { captureId: (await this.deps.captures.stage({ ...input, sittingId }, body)).id };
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
