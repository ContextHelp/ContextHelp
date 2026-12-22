import type { ApiClient } from '../api/client';
import { MAX_PREVIEW_INCLUDE, type ExtractKind, type ExtractResult, type SelectionPeek } from '../content/protocol';
import type { ServerCapture } from '../data/source';
import { outcomeOf } from '../jobs/job-poll';
import { outboundCapture } from '../jobs/capture-submit';
import type { CaptureJobs } from '../jobs/registry';
import {
  GRANT_DENIED,
  MAX_CAPTURE_ELEMENTS,
  ResendNeedsRecapture,
  elementBody,
  isFeedbackList,
  isStanceValue,
  originOf,
  type Capture,
  type CaptureStore,
  type NewCapture,
  type ResendStamp,
  type Stance,
} from '../models/captures';
import { boundedDate } from '../models/captured-at';
import { DAILY_CAPTURE_LIMIT } from '../models/daily-limit';
import { MAX_MARKDOWN_BYTES } from '../models/markdown';
import type { StanceStyle } from '../ui/stance';
import {
  MAX_ANCHOR_EXACT_BYTES,
  MAX_NOTE_BYTES,
  MAX_SELECTION_BYTES,
  MAX_ELEMENT_LABEL,
  MAX_TITLE_CHARS,
  codePoints,
  isPositionSelector,
  utf8Bytes,
} from '../models/selection-draft';
import { CaptureRefused, checkDomain, type OutboundRules } from '../models/outbound';
import { SETTINGS_CAPS, SETTINGS_DEFAULTS, SettingsUnavailable } from '../models/settings';
import { profileFor, type PickedProfile } from '../server-change';
import { LimitReached, PickerIdle, type CaptureMeta, type CaptureRequest, type CaptureService, type PickedElement } from '../services/contracts';
import { isValidMention } from '../hint';
import { REPO_PIPELINE, routePipeline } from '../services/pipeline';
import { fingerprint, isCapturable, sourceKey } from '../url/normalize';
import type { Embedding } from '../assist/suggest';
import type { ItemsDraft, StagedItems } from '../models/item-draft';
import { checkConfirmed, checkItemsDraft, itemInputs } from './items';
import { readRules, readServer, type ApiServiceDeps } from './api';
import {
  DraftTooLarge,
  checkElementDraft,
  checkIncludeDraft,
  checkNoteDraft,
  checkPageDraft,
  checkSelectionDraft,
  type ElementDraft,
  type IncludeDraft,
  type NoteDraft,
  type PageDraft,
  type PageSender,
  type SelectionDefaults,
  type SelectionDraft,
} from './page-staging';
import type { Store } from './settings';
import type { GuardedStore } from './settings-store';

/** How much of a picked element's markdown the side panel is shown (`pick`). */
export const PICK_PREVIEW_CHARS = 280;

/**
 * How long a pick round waits for the user's click before it answers
 * `PickerIdle` (the round stays up; the panel asks again). Under the
 * message bus's round-trip limit (30 s), which the panel's call to the
 * worker is held to.
 */
export const PICK_IDLE_MS = 20_000;

/** A pick stopped before it reached the tab: it ends as the picker's own cancel does (matched by name). */
class PickStopped extends Error {
  override readonly name = 'PickerCancelled';
  constructor() {
    super('element picker cancelled');
  }
}

/** `text`, cut to `PICK_PREVIEW_CHARS` code points with an ellipsis when longer. */
function previewOf(text: string): string {
  const cps = [...text.trim()];
  return cps.length > PICK_PREVIEW_CHARS ? `${cps.slice(0, PICK_PREVIEW_CHARS).join('')}…` : cps.join('');
}

/** A picked element's selector as a request may name it: the picker's shape, tag names and positions, within `MAX_SELECTOR_BYTES`. */
const isSelector = isPositionSelector;

/** Picked elements as a request may name them: 1 to `MAX_CAPTURE_ELEMENTS` selectors, none repeated. */
const isSelectorList = (v: unknown): v is string[] =>
  Array.isArray(v) && v.length > 0 && v.length <= MAX_CAPTURE_ELEMENTS && v.every(isSelector) && new Set(v).size === v.length;

/** Access to the tab's site is not held (`readyTab`); `site` is its URL, kept only as an origin. */
class Denied extends Error {
  constructor(readonly site: string) {
    super(GRANT_DENIED);
  }
}

/** A re-clip of the same content within this window answers the earlier capture. */
export const DEDUPE_WINDOW_MS = 60_000;

/** Host access for the tab's site (or `scripting`) is not held. Thrown by `TabAccess`; matched by name. */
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

/**
 * Include anyway found no block to add to: no pending page capture with a
 * body holds the sender's tab on its page (none staged, already submitted
 * or discarded, a page the server fetches), or the block has no text.
 * Nothing was changed. Matched by name; the message is fixed.
 */
export class NothingToInclude extends Error {
  override readonly name = 'NothingToInclude';
  constructor() {
    super('There is no pending page capture to add this block to. Clip the page, then include it.');
  }
}

/** How long the card's defaults wait for the server to say whether the caller is the owner. */
export const OWNER_CHECK_TIMEOUT_MS = 1_000;

/** What the browser reports for a tab; `url` is absent when it is withheld. */
export interface TabFacts {
  url?: string;
  incognito: boolean;
  /** The tab's title as the browser reports it; withheld like the URL. */
  title?: string;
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
   * place. Rejects with `GrantDenied` when the grant is not held (it never
   * prompts); any other rejection passes through to the caller.
   */
  ensure(tabId: number): Promise<void>;
}

/**
 * How an extract is aimed: `selector` names the element to read instead of
 * starting the picker (capture mode's Pick element already picked it);
 * `frameId` limits the request to one frame (0: the top frame).
 */
export interface ExtractOptions {
  selector?: string;
  /** Element without `selector`: the side panel's staged list, drawn while the user picks. */
  staged?: string[];
  frameId?: number;
  /**
   * With `selector`: the element must be a block the readable page drops,
   * and its own markdown is answered (include anyway).
   */
  dropped?: boolean;
}

/** The content script protocol, as the worker calls it per tab. */
export interface ContentClient {
  extract(tabId: number, kind: ExtractKind, opts?: ExtractOptions): Promise<ExtractResult>;
  /** The tab's selection, bounded and checked; null when the tab did not answer (`ContentTabs.selection`). */
  selection(tabId: number): Promise<SelectionPeek | null>;
  /** Ends the side panel's pick in progress in the tab; resolves either way. */
  stopPick(tabId: number): Promise<void>;
}

/**
 * The settings a capture is staged with, read once per request. The
 * profile and pipeline are null when their setting could not be read: a
 * capture that needs one is refused when it is stamped (`stampedProfile`,
 * `stampedPipeline`), not when the settings are read.
 */
export interface CaptureSettings {
  /** The saved server; the capture is bound to its origin. */
  serverUrl: string;
  /**
   * The profile stamped on what is staged now: the session's pick made on
   * this server's origin, else the options default (empty: none);
   * null when there is no such pick and the default cannot be read.
   */
  profile: string | null;
  /** The options default pipeline (empty: none); null when it cannot be read. */
  pipeline: string | null;
  rules: OutboundRules;
}

export interface CaptureSettingsStores {
  serverUrl: GuardedStore<string>;
  defaultProfile: GuardedStore<string>;
  /** The session's active profile (src/models/session.ts); used only when picked on the saved server's origin. */
  activeProfile: Store<PickedProfile | null>;
  defaultPipeline: GuardedStore<string>;
  rules: ApiServiceDeps['rules'];
}

/**
 * The stance a new highlight starts with, as set in options; one that
 * cannot be read is the default.
 */
export async function readHighlightStance(store: GuardedStore<Stance | null>): Promise<Stance | null> {
  const r = await store.read();
  return r.ok ? r.value : SETTINGS_DEFAULTS.defaultHighlightStance;
}

/**
 * The capture settings in `stores`. The server is read first, the profile,
 * pipeline and rules after it, then the server again: a save between the
 * reads cannot pair one server with another server's profile. If the
 * server's origin changed meanwhile the read starts over once; a second
 * change refuses ("try again"). An unreadable server or domain list
 * refuses (`SettingsUnavailable`); there is no build default.
 */
export async function readCaptureSettings(stores: CaptureSettingsStores): Promise<CaptureSettings> {
  return (await readOnce(stores)) ?? (await readOnce(stores)) ?? Promise.reject(new SettingsUnavailable('serverUrl', true));
}

/** One pass of `readCaptureSettings`; null when the server's origin changed during it. */
async function readOnce(stores: CaptureSettingsStores): Promise<CaptureSettings | null> {
  const { defaultProfile, activeProfile, defaultPipeline } = stores;
  const serverUrl = await readServer(stores.serverUrl);
  await activeProfile.ready;
  const picked = profileFor(activeProfile.get(), serverUrl);
  const saved = await defaultProfile.read();
  const pipeline = await defaultPipeline.read();
  const rules = await readRules(stores.rules);
  if (originOf(await readServer(stores.serverUrl)) !== originOf(serverUrl)) return null;
  return {
    serverUrl,
    profile: picked ?? (saved.ok ? saved.value.trim() : null),
    pipeline: pipeline.ok ? pipeline.value : null,
    rules,
  };
}

/** The profile to stamp (empty: none), or `SettingsUnavailable` when it cannot be known. */
export function stampedProfile(s: Pick<CaptureSettings, 'profile'>): string {
  if (s.profile === null) throw new SettingsUnavailable('defaultProfile');
  return s.profile;
}

/** The options default pipeline (empty: none), or `SettingsUnavailable` when it cannot be read. */
function stampedPipeline(s: Pick<CaptureSettings, 'pipeline'>): string {
  if (s.pipeline === null) throw new SettingsUnavailable('defaultPipeline');
  return s.pipeline;
}

/** The configured server and a client for it, read per call. */
export interface ServerAccess {
  serverUrl: string;
  api: Pick<ApiClient, 'recentCaptures'>;
}

export interface CaptureWorkerDeps {
  captures: CaptureStore;
  jobs: Pick<CaptureJobs, 'submit' | 'retry' | 'resend' | 'discard'>;
  server: () => Promise<ServerAccess>;
  tabs: TabAccess;
  tabInfo: TabInfo;
  content: ContentClient;
  settings: () => Promise<CaptureSettings>;
  /** The options default a highlight starts with (`readHighlightStance`). */
  highlightStance: () => Promise<Stance | null>;
  /** The stance style from options (`readStanceStyle`), for the in-page card and the bar it opens. */
  stanceStyle: () => Promise<StanceStyle>;
  /**
   * Whether the stored token is the server owner's: the worker's api
   * service (`ApiService.isOwner`), the source the sidebar's note hint uses.
   */
  isOwner: () => Promise<boolean>;
  /**
   * The sitting (page visit) a capture staged now from `url` in
   * `tabId` joins (`PendingWorker.sittingFor`). Absent: captures are staged
   * outside any sitting.
   */
  sittingFor?: (url: string, tabId: number) => Promise<string>;
  /**
   * Told of each capture written by a stage, with the tab it came from
   * (`PendingWorker.staged`: a page capture holds its ingest preview). Not
   * told of a duplicate answered with an earlier capture.
   */
  staged?: (capture: Capture, tabId: number) => void;
  /**
   * The pending sweep (`PendingWorker.purge`), run before each stage counts
   * the pending cap, so expired captures never count. Absent: no sweep.
   */
  purge?: () => Promise<void>;
  /**
   * The pending page capture holding the ingest preview of `tabId` on the
   * page at `url` (`PendingWorker.heldPage`), the one include anyway adds
   * to. Absent: nothing can be included.
   */
  heldPage?: (tabId: number, url: string) => string | undefined;
  /**
   * The embedder kind the worker knows for a server origin
   * (`EmbeddingKinds.get`), named in the item picker's staging answer for
   * its question before a large batch. Absent or undefined: not known.
   */
  embedding?: (origin: string) => Embedding | undefined;
  /**
   * When the page at `url` (the tab's, as the browser reports it) was first
   * captured, through the lookup gate: null while lookups are off or the
   * page was never captured. Absent: never known.
   */
  capturedBefore?: (url: string) => Promise<string | null>;
  /** `OWNER_CHECK_TIMEOUT_MS` unless set (tests); also bounds `capturedBefore`. */
  ownerTimeoutMs?: number;
  /** `PICK_IDLE_MS` unless set (tests). */
  pickIdleMs?: number;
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
      return elementBody([r.content ?? '']);
  }
}

/**
 * The pipeline named in options, else host routing for a page; a selection,
 * element or item brings its own content, so no fetching pipeline is routed
 * to it and the server picks its default.
 */
function pipelineOf(kind: Capture['kind'], url: string, defaultPipeline: string): string | undefined {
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

/** Longest `attach_to` the server takes, in UTF-8 bytes. */
const MAX_ATTACH_BYTES = 512;

/** The object to attach to, as a field to spread; anything but a 1-512 byte string is refused. */
export function checkedAttachTo(meta: Pick<CaptureMeta, 'attachTo'>): Pick<CaptureMeta, 'attachTo'> {
  const v: unknown = meta.attachTo;
  if (v === undefined) return {};
  if (typeof v !== 'string' || v === '' || new TextEncoder().encode(v).length > MAX_ATTACH_BYTES)
    throw new TypeError('capture: invalid attach_to');
  return { attachTo: v };
}

type Common = Pick<
  NewCapture,
  'hints' | 'mentions' | 'profile' | 'note' | 'stance' | 'suggestionsFeedback' | 'attachTo' | 'sittingId' | 'serverOrigin'
>;

/** The gesture's suggestions feedback, copied; a malformed list is refused before anything is stored. */
function checkedFeedback(meta: Pick<CaptureMeta, 'suggestionsFeedback'>): Pick<CaptureMeta, 'suggestionsFeedback'> {
  const fb = meta.suggestionsFeedback;
  if (fb === undefined) return {};
  if (!isFeedbackList(fb)) throw new TypeError('capture: invalid suggestions feedback');
  return fb.length ? { suggestionsFeedback: fb.map(({ value, kind, accepted }) => ({ value, kind, accepted })) } : {};
}

/**
 * What every capture of a gesture carries besides the page itself. The
 * profile is the worker's (`stampedProfile`), never the caller's: the same
 * rule on every path.
 */
function commonOf(meta: CaptureMeta, s: Pick<CaptureSettings, 'profile'>, serverOrigin: string): Common {
  const profile = stampedProfile(s);
  const note = meta.note?.trim() ?? '';
  return {
    hints: [...(meta.hints ?? [])],
    mentions: checkedMentions(meta),
    ...(profile ? { profile } : {}),
    ...(note ? { note } : {}),
    ...checkedStance(meta),
    ...checkedFeedback(meta),
    ...checkedAttachTo(meta),
    // Set when staged (`sittingFor`).
    sittingId: '',
    serverOrigin,
  };
}

/** A page draft's note and stance, as gesture meta. */
function metaOf(d: { stance: Stance | null; note?: string }): CaptureMeta {
  return { ...(d.note !== undefined ? { note: d.note } : {}), ...(d.stance ? { stance: d.stance } : {}) };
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

/** A date the card may show: bounded text one `Date` reads, from 2000 to 5 minutes past `now`; else null. */
function checkedDate(v: unknown, now: number): string | null {
  return boundedDate(v, now) === null ? null : (v as string);
}

/** A profile name the card may show: the settings' own bounds; else empty (no name). */
function checkedName(v: unknown): string {
  if (typeof v !== 'string' || v.length > SETTINGS_CAPS.name || /[\u0000-\u001f\u007f]/.test(v)) return '';
  return v;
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

/** `p`, or `PickerIdle` once `ms` pass first; `p` settling later is dropped. */
function idleAfter<T>(p: Promise<T>, ms: number): Promise<T> {
  return new Promise<T>((resolve, reject) => {
    const timer = setTimeout(() => reject(new PickerIdle()), ms);
    p.then(
      (v) => {
        clearTimeout(timer);
        resolve(v);
      },
      (e: unknown) => {
        clearTimeout(timer);
        reject(e);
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
  /** The pick on its way to each tab; `stopPick` takes it out, so it never reaches the page. */
  private readonly picks = new Map<number, object>();

  constructor(private readonly deps: CaptureWorkerDeps) {
    this.now = deps.now ?? Date.now;
  }

  async request({ kind, tabId, meta, selectors }: CaptureRequest): Promise<{ captureId: string }> {
    if (meta.stance !== undefined && !isStanceValue(meta.stance)) throw new TypeError('capture: invalid stance');
    if (selectors !== undefined && (kind !== 'element' || !isSelectorList(selectors))) throw new TypeError('capture: invalid selectors');
    const s = await this.deps.settings();
    // Stamped here from the settings, never from the caller.
    const serverOrigin = originOf(s.serverUrl);
    const common = commonOf(meta, s, serverOrigin);
    // Refused before the tab is touched, like the profile.
    stampedPipeline(s);

    let url: string;
    try {
      url = await this.readyTab(tabId, s, serverOrigin);
    } catch (e) {
      if (!(e instanceof Denied)) throw e;
      // Kept until discarded, so only the site, not the page; a site never
      // readable leaves no record.
      const refused = await this.deps.captures.refuse(
        { ...common, kind, url: originOfPage(e.site), title: '', sourceKey: '', fingerprint: '' },
        GRANT_DENIED,
      );
      return { captureId: refused.id };
    }

    if (selectors === undefined) {
      const r = await this.deps.content.extract(tabId, kind);
      return this.stageRead({ ...r, kind }, url, common, s, tabId);
    }
    // Picked elements are read again where they were picked, the top
    // frame, in order; an answer for any other element refuses them all.
    const reads: ExtractResult[] = [];
    for (const selector of selectors) {
      const r = await this.deps.content.extract(tabId, 'element', { selector, frameId: 0 });
      if (r.kind !== 'element' || r.selector !== selector) throw new CaptureRefused('origin');
      if (!isCapturable(r.url) || originOfPage(r.url) !== originOfPage(url)) throw new CaptureRefused('origin');
      reads.push(r);
    }
    return this.stageElements(reads, url, common, s, tabId);
  }

  /** Stage the elements read from the page at `url`, in order, as one element capture. */
  private async stageElements(reads: ExtractResult[], url: string, common: Common, s: CaptureSettings, tabId: number) {
    const selectors = reads.map((r) => r.selector ?? '');
    const pipeline = pipelineOf('element', url, stampedPipeline(s));
    const input: NewCapture = {
      ...common,
      kind: 'element',
      url,
      title: reads[0].title,
      sourceKey: await sourceKey('element', url, selectors.join('\n')),
      fingerprint: '',
      ...(pipeline ? { pipeline } : {}),
      selectors,
    };
    return this.stageInput(input, elementBody(reads.map((r) => r.content ?? '')), s, tabId);
  }

  async pick(tabId: number, staged: string[] = []): Promise<PickedElement> {
    if (!(Array.isArray(staged) && (staged.length === 0 || isSelectorList(staged)))) throw new TypeError('capture: invalid staged list');
    const me = {};
    this.picks.set(tabId, me);
    try {
      return await this.pickOnce(tabId, staged, me);
    } finally {
      if (this.picks.get(tabId) === me) this.picks.delete(tabId);
    }
  }

  private async pickOnce(tabId: number, staged: string[], me: object): Promise<PickedElement> {
    const s = await this.deps.settings();
    const serverOrigin = originOf(s.serverUrl);
    let url: string;
    try {
      url = await this.readyTab(tabId, s, serverOrigin);
    } catch (e) {
      // Nothing is staged, so nothing is kept: the refusal itself.
      throw e instanceof Denied ? new GrantDenied() : e;
    }
    // Stopped while on its way: the page is not asked.
    if (this.picks.get(tabId) !== me) throw new PickStopped();
    // The top frame, where the elements are read again on capture.
    const r = await idleAfter(
      this.deps.content.extract(tabId, 'element', { staged: [...staged], frameId: 0 }),
      this.deps.pickIdleMs ?? PICK_IDLE_MS,
    );
    // A selector not of the picker's shape is no answer of ours: it is never shown or kept.
    if (r.kind !== 'element' || !isSelector(r.selector)) throw new CaptureRefused('origin');
    if (!isCapturable(r.url) || originOfPage(r.url) !== originOfPage(url)) throw new CaptureRefused('origin');
    // Format characters (bidi overrides, zero-width) dropped: shown as the page wrote it, never reordered.
    const shown = typeof r.label === 'string' ? r.label.replace(/\p{Cf}/gu, '') : '';
    const label = shown ? [...shown].slice(0, MAX_ELEMENT_LABEL).join('') : 'element';
    const at = r.stagedIndex;
    const stagedIndex = Number.isInteger(at) && (at as number) >= 0 && (at as number) < staged.length ? { stagedIndex: at } : {};
    return { selector: r.selector, url, title: r.title, preview: previewOf(r.content ?? ''), label, ...stagedIndex };
  }

  async stopPick(tabId: number): Promise<void> {
    this.picks.delete(tabId);
    await this.deps.content.stopPick(tabId);
  }

  /**
   * The Selection tab's preview: what the tab has selected right now, read
   * under the rules a capture of it would meet (not private, an http(s)
   * page that is not the server's, a site the domain lists allow, access
   * held). Null when any of them refuses, or the tab does not answer:
   * nothing is staged, sent or asked for. The rules are met again once the
   * text is read: a tab that moved to another origin meanwhile, or a site
   * the domain lists now refuse, drops it.
   */
  async selection(tabId: number): Promise<SelectionPeek | null> {
    const s = await this.deps.settings();
    let url: string;
    try {
      url = await this.readyTab(tabId, s, originOf(s.serverUrl));
    } catch {
      return null;
    }
    const peek = await this.deps.content.selection(tabId);
    if (peek === null) return null;
    try {
      const now = await this.deps.settings();
      const facts = await this.deps.tabInfo.get(tabId);
      if (facts.incognito) return null;
      const after = capturableUrl(facts, originOf(now.serverUrl));
      checkDomain(after, now.rules);
      return originOfPage(after) === originOfPage(url) ? peek : null;
    } catch {
      return null;
    }
  }

  /**
   * The tab's URL once its content script is ready to be read: the
   * browser's, never the page's. The browser withholds it until host
   * access (or activeTab) is held, so the refusals are split around
   * `ensure`: a private window is always known and refused first; a URL
   * already readable is refused here too, before the grant is checked.
   * Read again once access is held: scheme, server, the domain lists, and
   * the tab still on the origin it was on. Access not held is `Denied`,
   * naming the site when it can be read.
   */
  private async readyTab(tabId: number, s: CaptureSettings, serverOrigin: string): Promise<string> {
    const { tabs, tabInfo } = this.deps;
    const before = await tabInfo.get(tabId);
    if (before.incognito) throw new CaptureRefused('incognito');
    if (before.url !== undefined) checkDomain(capturableUrl(before, serverOrigin), s.rules);

    try {
      await tabs.ensure(tabId);
    } catch (e) {
      if (!isGrantDenied(e)) throw e;
      throw new Denied(before.url ?? capturableUrl(await tabInfo.get(tabId), serverOrigin));
    }

    const url = capturableUrl(await tabInfo.get(tabId), serverOrigin);
    checkDomain(url, s.rules);
    if (before.url !== undefined && originOfPage(before.url) !== originOfPage(url)) throw new CaptureRefused('origin');
    return url;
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
    const d = checkSelectionDraft(draft);
    const { s, serverOrigin, url } = await this.admit(from);
    const r: ExtractResult = {
      kind: 'selection',
      url,
      title: d.title,
      selection: d.selection,
      ...(d.anchor ? { anchor: d.anchor } : {}),
    };
    return this.stage(r, url, commonOf(metaOf(d), s, serverOrigin), s, from.tabId);
  }

  /**
   * Capture mode's Pick element: stage the element `draft.selector` names
   * in the sender's tab. The draft is checked first; then the sender is
   * admitted as for `stageSelection`, and the worker reads the element
   * itself from the tab's top frame through the content extract path, so
   * the element's text never arrives as a field of the request. An answer
   * for another kind, element or origin is `CaptureRefused`.
   */
  async stageElement(from: PageSender, draft: ElementDraft): Promise<{ captureId: string }> {
    const d = checkElementDraft(draft);
    const { s, serverOrigin, url } = await this.admit(from);
    const r = await this.deps.content.extract(from.tabId, 'element', { selector: d.selector, frameId: 0 });
    if (r.kind !== 'element' || r.selector !== d.selector) throw new CaptureRefused('origin');
    return this.stageRead(r, url, commonOf(metaOf(d), s, serverOrigin), s, from.tabId);
  }

  /** Capture mode's Whole page: as `stageElement`, for the readable page. */
  async stagePage(from: PageSender, draft: PageDraft): Promise<{ captureId: string }> {
    const d = checkPageDraft(draft);
    const { s, serverOrigin, url } = await this.admit(from);
    const r = await this.deps.content.extract(from.tabId, 'page', { frameId: 0 });
    if (r.kind !== 'page') throw new CaptureRefused('origin');
    return this.stageRead(r, url, commonOf(metaOf(d), s, serverOrigin), s, from.tabId);
  }

  /**
   * Capture mode's Note: stage the typed text as a pending note of the
   * sender's page (sent to the inbox at "Capture N", the tab URL as its
   * source). The title is the tab's, as the browser reports it; nothing is
   * read from the page.
   */
  async stageNote(from: PageSender, draft: NoteDraft): Promise<{ captureId: string }> {
    const d = checkNoteDraft(draft);
    const { s, serverOrigin, url, title } = await this.admit(from);
    const input: NewCapture = {
      ...commonOf(metaOf(d), s, serverOrigin),
      kind: 'note',
      url,
      title,
      sourceKey: '',
      fingerprint: '',
    };
    return this.stageInput(input, d.text, s, from.tabId);
  }

  /**
   * Include anyway: add the dropped block `draft.selector` names
   * to the pending page capture that holds the sender's tab's preview. The
   * draft is checked first; the sender is admitted as for `stageSelection`;
   * the worker reads the block's markdown itself from the top frame through
   * the content extract path (the content script answers only for a block
   * its readable page drops), then appends it to the stored body and the
   * selector to the capture's `include[]`. Profile, pipeline and key stay
   * as staged; the fingerprint follows the body. A block already included
   * changes nothing. Refused (`CaptureRefused`, `CaptureOff`,
   * `NothingToInclude`, `DraftTooLarge`, `TypeError`) before anything
   * changes; nothing is sent until "Capture N".
   */
  async include(from: PageSender, draft: IncludeDraft): Promise<{ captureId: string }> {
    const { selector } = checkIncludeDraft(draft);
    const { s, url } = await this.admit(from);
    const target = await this.includeTarget(from.tabId, url);
    const key = `${target.serverOrigin}\n${target.profile ?? ''}`;
    return this.serially(key, async () => {
      const c = await this.includeTarget(from.tabId, url);
      if (c.id !== target.id) throw new NothingToInclude();
      const include = c.include ?? [];
      if (include.includes(selector)) return { captureId: c.id };
      if (include.length >= MAX_PREVIEW_INCLUDE) throw new DraftTooLarge('include');
      const r = await this.deps.content.extract(from.tabId, 'element', { selector, frameId: 0, dropped: true });
      if (r.kind !== 'element' || r.selector !== selector) throw new CaptureRefused('origin');
      if (!isCapturable(r.url) || originOfPage(r.url) !== originOfPage(url)) throw new CaptureRefused('origin');
      if (r.truncated) throw new DraftTooLarge('include');
      const block = (r.content ?? '').trim();
      if (!block) throw new NothingToInclude();
      const was = (await this.deps.captures.body(c.id)) ?? '';
      const body = was ? `${was}\n\n${block}` : block;
      if (utf8Bytes(body) > MAX_MARKDOWN_BYTES) throw new DraftTooLarge('include');
      const { id: _i, idempotencyKey: _k, state: _s, jobId: _j, objectId: _o, error: _e, createdAt: _c, updatedAt: _u, ...input } = c;
      const fp = await fingerprintOf(input, body, s.rules);
      await this.deps.captures.include(c.id, { selector, body, fingerprint: fp });
      return { captureId: c.id };
    });
  }

  /** The pending page capture with a body that holds `tabId`'s preview on `url`; else `NothingToInclude`. */
  private async includeTarget(tabId: number, url: string): Promise<Capture> {
    const id = this.deps.heldPage?.(tabId, url);
    const c = id === undefined ? null : await this.deps.captures.get(id);
    if (!c || c.state !== 'pending' || c.kind !== 'page' || c.pipeline === REPO_PIPELINE) throw new NothingToInclude();
    return c;
  }

  /**
   * The item picker: stage each picked item as a pending capture of
   * kind `item` in the sender's tab, in its sitting, all or none. The draft
   * is checked and bounded first; the sender is admitted as for
   * `stageSelection`. The list is the sender's page (normalized URL, the
   * query detected from it, `detectedQuery`), never a field of the draft;
   * each item's source is its link, normalized (`itemSource`). A batch that
   * would pass the pending cap is refused whole with `StagingFull`, more
   * than 50 items without the user's yes with `NeedsConfirmation`;
   * an item staged again within `DEDUPE_WINDOW_MS` answers the earlier
   * capture. An item whose link the domain lists refuse is not staged: its
   * id is null and it is counted under `refused.domain`. The answer names
   * the server's embedder kind as known here. Nothing is counted or sent
   * until "Capture N".
   */
  async stageItems(from: PageSender, draft: ItemsDraft): Promise<StagedItems> {
    const d = checkItemsDraft(draft);
    const { s, serverOrigin, url } = await this.admit(from);
    if (d.tooMany) throw new StagingFull();
    checkConfirmed(d.items.length, d.confirmed);
    // An item brings its content: only a pipeline named in options, as for a selection.
    const pipeline = pipelineOf('item', url, stampedPipeline(s));
    const common = { ...commonOf(metaOf({ stance: d.stance }), s, serverOrigin), ...(pipeline ? { pipeline } : {}) };
    const inputs = itemInputs(d.items, url, common, s.rules);
    const batch = inputs.filter((b) => b !== null);
    for (const b of batch) b.input.fingerprint = await fingerprintOf(b.input, b.body, s.rules);
    const profile = common.profile ?? '';
    const ids = batch.length ? await this.serially(`${serverOrigin}\n${profile}`, () => this.stageBatch(batch, profile, from.tabId)) : [];
    let next = 0;
    return {
      captureIds: inputs.map((b) => (b ? ids[next++] : null)),
      refused: { domain: inputs.length - batch.length },
      embedding: this.deps.embedding?.(serverOrigin) ?? null,
    };
  }

  /**
   * What the in-page card in the sender's tab opens with. A page refused
   * for staging is refused here too, the same way: to decide that, the
   * server URL and the domain lists are read (`admit`); the highlight
   * stance is not read and the owner not asked until the page is
   * admitted, and nothing is stored. A refused page gets the refusal, not
   * the defaults. `owner` is true only when the server says so in time
   * (`OWNER_CHECK_TIMEOUT_MS`); an error or no answer is false, so the card
   * shows the restricted note wording. The profile name is the settings'
   * (empty when it fails their bounds); the captured-before time is asked
   * about the tab's URL, as the browser reports it, within the same time,
   * and passed on only as a date.
   */
  async selectionDefaults(from: PageSender): Promise<SelectionDefaults> {
    const { s, url } = await this.admit(from);
    const wait = this.deps.ownerTimeoutMs ?? OWNER_CHECK_TIMEOUT_MS;
    const [stance, owner, stanceStyle, capturedAt] = await Promise.all([
      this.deps.highlightStance(),
      within(this.deps.isOwner(), wait, false),
      this.deps.stanceStyle(),
      this.deps.capturedBefore ? within(this.deps.capturedBefore(url), wait, null) : null,
    ]);
    const when = checkedDate(capturedAt, this.now());
    return { stance, owner: owner === true, stanceStyle, profile: checkedName(s.profile), ...(when ? { capturedAt: when } : {}) };
  }

  /**
   * The sender's page, if it may be captured: reads the server URL and the
   * domain lists from the settings, the tab's facts from the browser,
   * checks the sending document is on the tab's origin. Throws
   * `CaptureRefused` or `CaptureOff`; reads nothing from the page and
   * stores nothing.
   */
  private async admit(from: PageSender): Promise<{ s: CaptureSettings; serverOrigin: string; url: string; title: string }> {
    const s = await this.deps.settings();
    const serverOrigin = originOf(s.serverUrl);
    const tab = await this.deps.tabInfo.get(from.tabId);
    const url = capturableUrl(tab, serverOrigin);
    if (!isCapturable(from.url) || originOfPage(from.url) !== originOfPage(url)) throw new CaptureRefused('origin');
    checkDomain(url, s.rules);
    return { s, serverOrigin, url, title: tab.title ?? '' };
  }

  /** Stage what the content script of the page at `url` answered; an answer from another origin is refused. */
  private stageRead(r: ExtractResult, url: string, common: Common, s: CaptureSettings, tabId: number) {
    if (!isCapturable(r.url) || originOfPage(r.url) !== originOfPage(url)) throw new CaptureRefused('origin');
    return this.stage(r, url, common, s, tabId);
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
    const pipeline = pipelineOf(kind, url, stampedPipeline(s));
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
      ...(kind === 'element' && r.selector ? { selectors: [r.selector] } : {}),
    };
    return this.stageInput(input, body, s, tabId);
  }

  /** Fingerprint `input`, then the dedupe, the cap and the write, one at a time per profile and server. */
  private async stageInput(input: NewCapture, body: string, s: CaptureSettings, tabId: number): Promise<{ captureId: string }> {
    // Throws CaptureOff, before anything is stored, for a page the lists refuse.
    input.fingerprint = await fingerprintOf(input, body, s.rules);
    const profile = input.profile ?? '';
    const [captureId] = await this.serially(`${input.serverOrigin}\n${profile}`, () => this.stageBatch([{ input, body }], profile, tabId));
    return { captureId };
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
   * The dedupe answer per input, the cap for the batch as a whole, then the
   * writes, for one stage at a time per profile and server; ids in input
   * order. An input staged within `DEDUPE_WINDOW_MS` answers the earlier
   * capture. A batch that would pass `PENDING_CAPTURE_LIMIT` is refused
   * whole (`StagingFull`). The sitting is joined (or opened) only when a
   * capture is actually written.
   */
  private async stageBatch(batch: { input: NewCapture; body: string }[], profile: string, tabId: number): Promise<string[]> {
    // Expired pending captures go first: they never count toward the cap.
    await this.deps.purge?.();
    const all = await this.deps.captures.list();
    const since = this.now() - DEDUPE_WINDOW_MS;
    const serverOrigin = batch[0].input.serverOrigin;
    const known = new Map<string, string>();
    for (const c of all) {
      if (c.serverOrigin === serverOrigin && c.createdAt > since && !known.has(c.fingerprint)) known.set(c.fingerprint, c.id);
    }
    const fresh = new Set(batch.map((b) => b.input.fingerprint).filter((f) => !known.has(f)));
    const waiting = all.filter(
      (c) => c.state === 'pending' && c.serverOrigin === serverOrigin && (c.profile ?? '') === profile,
    ).length;
    if (waiting + fresh.size > PENDING_CAPTURE_LIMIT) throw new StagingFull();
    const sittingId = fresh.size && this.deps.sittingFor ? await this.deps.sittingFor(batch[0].input.url, tabId) : '';
    const ids: string[] = [];
    for (const { input, body } of batch) {
      let id = known.get(input.fingerprint);
      if (!id) {
        const c = await this.deps.captures.stage({ ...input, sittingId }, body);
        this.deps.staged?.(c, tabId);
        known.set(input.fingerprint, c.id);
        id = c.id;
      }
      ids.push(id);
    }
    return ids;
  }

  async submit(captureIds: string[]): Promise<void> {
    const r = await this.deps.jobs.submit(captureIds);
    if (!r.ok) throw new LimitReached(r);
  }

  async retry(captureId: string): Promise<void> {
    const r = await this.deps.jobs.retry(captureId);
    if (!r.ok) throw new LimitReached(r);
  }

  /**
   * A held capture, to the server now saved. On the origin it was staged
   * for, its profile and pipeline stay. On another origin both are stamped
   * again for that server, never copied, and the fingerprint recomputed; a
   * page whose stored body was made for the other kind of pipeline
   * (repository or text) is `ResendNeedsRecapture`. Every refusal comes
   * before anything is counted or changed: the capture stays held.
   */
  async resend(captureId: string): Promise<void> {
    const s = await this.deps.settings();
    const c = await this.deps.captures.get(captureId);
    if (!c) throw new Error(`capture: ${captureId} not found`);
    const r = await this.deps.jobs.resend(captureId, await this.restamp(c, s));
    if (!r.ok) throw new LimitReached(r);
  }

  /** What `resend` binds `c` with on the server in `s`. */
  private async restamp(c: Capture, s: CaptureSettings): Promise<ResendStamp> {
    const { serverUrl } = s;
    if (c.serverOrigin === originOf(serverUrl)) {
      return {
        serverUrl,
        fingerprint: c.fingerprint,
        ...(c.profile ? { profile: c.profile } : {}),
        ...(c.pipeline ? { pipeline: c.pipeline } : {}),
      };
    }
    const profile = stampedProfile(s);
    const pipeline = c.kind === 'note' ? undefined : pipelineOf(c.kind, c.url, stampedPipeline(s));
    if (c.kind === 'page' && (pipeline === REPO_PIPELINE) !== (c.pipeline === REPO_PIPELINE)) {
      throw new ResendNeedsRecapture();
    }
    const { id: _i, idempotencyKey: _k, state: _s, jobId: _j, objectId: _o, error: _e, createdAt: _c, updatedAt: _u, profile: _p, pipeline: _l, ...kept } = c;
    const input: NewCapture = {
      ...kept,
      serverOrigin: originOf(serverUrl),
      ...(profile ? { profile } : {}),
      ...(pipeline ? { pipeline } : {}),
    };
    const body = (await this.deps.captures.body(c.id)) ?? '';
    return {
      serverUrl,
      fingerprint: await fingerprintOf(input, body, s.rules),
      ...(profile ? { profile } : {}),
      ...(pipeline ? { pipeline } : {}),
    };
  }

  discard(captureId: string): Promise<void> {
    return this.deps.jobs.discard(captureId);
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
