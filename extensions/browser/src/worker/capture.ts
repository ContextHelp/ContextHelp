import type { ApiClient } from '../api/client';
import type { ExtractKind, ExtractResult } from '../content/protocol';
import type { ServerCapture } from '../data/source';
import { outcomeOf } from '../jobs/job-poll';
import { outboundCapture } from '../jobs/capture-submit';
import type { CaptureJobs } from '../jobs/registry';
import { GRANT_DENIED, originOf, type Capture, type CaptureStore, type NewCapture } from '../models/captures';
import { effectiveServer } from '../env/server-url';
import { CaptureRefused, checkDomain, type OutboundRules } from '../models/outbound';
import { LimitReached, type CaptureMeta, type CaptureRequest, type CaptureService } from '../services/contracts';
import { isValidMention } from '../hint';
import { isStanceValue } from '../models/captures';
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
 * Capture staging and submit, served by the worker to extension pages. A
 * gesture names a tab and a kind; the worker reads the tab's facts from the
 * browser and refuses an incognito tab, a page that is not http(s) or one
 * on the configured server, and a page the domain lists refuse, before the
 * tab is touched or anything is stored. It then makes the tab ready, asks its
 * content script for the content, stages a pending capture bound to the
 * configured server and returns its id. Nothing is sent until "Capture N"
 * (`submit`), which counts against the daily limit (ADR-092 rules 4, 27).
 * The domain lists and redaction apply when staging (the fingerprint) and
 * again on every send.
 */
export class CaptureWorker implements CaptureService {
  private readonly now: () => number;

  constructor(private readonly deps: CaptureWorkerDeps) {
    this.now = deps.now ?? Date.now;
  }

  async request({ kind, tabId, meta }: CaptureRequest): Promise<{ captureId: string }> {
    const { captures, tabs, tabInfo, content } = this.deps;
    const s = await this.deps.settings();
    // Stamped here from the settings, never from the caller.
    const serverOrigin = originOf(s.serverUrl);
    const profile = (meta.profile ?? s.defaultProfile).trim();
    const note = meta.note?.trim() ?? '';
    const common = {
      hints: [...(meta.hints ?? [])],
      mentions: checkedMentions(meta),
      ...(profile ? { profile } : {}),
      ...(note ? { note } : {}),
      ...checkedStance(meta),
      // Sittings (capture mode) are not built yet.
      sittingId: '',
      serverOrigin,
    };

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
    const pipeline = pipelineOf(kind, url, s.defaultPipeline);
    const body = bodyOf({ ...r, kind }, pipeline);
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

    const recent = await this.recentDuplicate(input.fingerprint, serverOrigin);
    if (recent) return { captureId: recent.id };
    return { captureId: (await captures.stage(input, body)).id };
  }

  private async recentDuplicate(fp: string, serverOrigin: string): Promise<Capture | undefined> {
    const since = this.now() - DEDUPE_WINDOW_MS;
    return (await this.deps.captures.list()).find(
      (c) => c.fingerprint === fp && c.serverOrigin === serverOrigin && c.createdAt > since,
    );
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
