import type { ApiClient } from '../api/client';
import type { RelatedDraftRequest, SuggestResponse } from '../api/types';
import type { Embedding, RelatedAnswer, RelatedRequest, RelatedService, Withheld } from '../assist/related';
import { MAX_RELATED } from '../assist/related';
import { isValidMention } from '../hint';
import { originOf } from '../models/captures';
import { refusesHosted } from '../models/hosted';
import { checkDomain, redactor, type OutboundRules } from '../models/outbound';
import { isLocalhost } from '../models/settings';
import { hasCredentialQueryKey } from '../url/normalize';
import { capturableUrl, type TabFacts } from './capture';

const KINDS: ReadonlySet<unknown> = new Set<Embedding>(['none', 'local', 'hosted']);

/** The fixed token of the kind probe: one letter, no page data. */
export const PROBE_QUERY = 'a';

/**
 * The embedder each server would use on draft content, per server origin
 * (ADR-092 rule 18). One instance serves the worker: every suggest answer
 * (`GET ?q` and `POST`, the suggest worker's and the kind probe before any
 * draft is sent) and every related answer set it, each naming the
 * server's embedder whether or not that request embedded anything. In
 * memory, forgotten when the worker stops, so it can be stale: it only
 * decides whether the title and typed text are sent, and every related
 * request also asks the server to run no hosted embedder on them. A value
 * that is not a known kind is ignored, so the server is taken as possibly
 * hosted.
 */
export class EmbeddingKinds {
  private readonly kinds = new Map<string, Embedding>();
  private readonly probes = new Map<string, Promise<void>>();

  get(origin: string): Embedding | undefined {
    return this.kinds.get(origin);
  }

  note(origin: string, kind: unknown): void {
    if (KINDS.has(kind)) this.kinds.set(origin, kind as Embedding);
  }

  /** A suggest answer from `origin`, `GET ?q` or `POST`: its `embedding` replaces what was known. */
  fromSuggest(origin: string, answer: Pick<SuggestResponse, 'embedding'>): void {
    this.note(origin, answer.embedding);
  }

  /**
   * Ask `origin` its kind with `ask` when it is not known, once per origin
   * for the worker's lifetime: a probe in flight is shared, and one that
   * failed (an older server without suggest, a refused key) is not
   * repeated; the kind then stays unknown.
   */
  async probe(origin: string, ask: () => Promise<Pick<SuggestResponse, 'embedding'>>): Promise<void> {
    if (this.kinds.has(origin)) return;
    let running = this.probes.get(origin);
    if (!running) {
      running = ask().then(
        (answer) => this.fromSuggest(origin, answer),
        () => undefined,
      );
      this.probes.set(origin, running);
    }
    await running;
  }
}

export interface RelatedWorkerDeps {
  /** The server in effect, a client for it and the outbound rules (`serverConnection`). */
  connect(): Promise<{ serverUrl: string; api: Pick<ApiClient, 'related' | 'suggestQuery'>; rules: OutboundRules }>;
  /** The saved lookups choice (options). */
  lookupsEnabled(): Promise<boolean>;
  /** The tab's facts from the browser, title included. */
  tabInfo: { get(tabId: number): Promise<TabFacts & { title?: string }> };
  embeddings: EmbeddingKinds;
  /**
   * The profile on `serverUrl` (empty: none): the session's pick made on
   * it, else the options default; rejects when it cannot be known. A
   * profile a page sends is ignored.
   */
  profile(serverUrl: string): Promise<string>;
}

/** Longest typed text sent; the server reads the start of it only. */
const MAX_CONTENT_CHARS = 8_000;

function checkRequest(r: RelatedRequest): void {
  const bad = (field: string) => {
    throw new TypeError(`related: invalid ${field}`);
  };
  if (typeof r !== 'object' || r === null) bad('request');
  if (!Number.isInteger(r.tabId)) bad('tabId');
  if (r.mentions !== undefined && (!Array.isArray(r.mentions) || !r.mentions.every((m) => typeof m === 'string' && isValidMention(m))))
    bad('mentions');
  if (r.content !== undefined && typeof r.content !== 'string') bad('content');
}

/**
 * Related objects and seen-before for the draft in a tab, served to
 * extension pages. Lookups rules first (ADR-092 rule 8): on in options and
 * a local server (remote lookups have no opt-in yet), then the tab as the
 * browser reports it, refused as a capture is, with no credential-shaped
 * URL and a domain the lists allow; a refusal sends nothing. The title and
 * typed text go out, redacted, only when the server's embedder is known
 * not to be hosted: no hosted opt-in exists yet, so a hosted or unknown
 * embedder gets URL and mentions only (same source and shared mentions).
 * An unknown kind is asked first, once per server, with a suggest `GET ?q`
 * of one fixed letter (no page data). Every request carries
 * `no_hosted_embedding` while the server is not opted in to hosted
 * (`refusesHosted`): a server that has switched to a hosted embedder
 * since then skips the similar leg instead of embedding the draft.
 */
export class RelatedWorker implements RelatedService {
  constructor(private readonly deps: RelatedWorkerDeps) {}

  async forDraft(request: RelatedRequest): Promise<RelatedAnswer> {
    checkRequest(request);
    const { connect, lookupsEnabled, tabInfo, embeddings, profile: profileOn } = this.deps;
    if (!(await lookupsEnabled())) return { status: 'off', reason: 'lookups' };
    const { serverUrl, api, rules } = await connect();
    if (!isLocalhost(serverUrl)) return { status: 'off', reason: 'remote' };
    const origin = originOf(serverUrl);

    let tab: TabFacts & { title?: string };
    let url: string;
    try {
      tab = await tabInfo.get(request.tabId);
      url = capturableUrl(tab, origin);
      if (hasCredentialQueryKey(url)) return { status: 'off', reason: 'page' };
      checkDomain(url, rules);
    } catch {
      return { status: 'off', reason: 'page' };
    }

    // Unknown (no pick, default unreadable): refused before anything goes out.
    const profile = (await profileOn(serverUrl)).trim();
    await embeddings.probe(origin, () => api.suggestQuery('tags', PROBE_QUERY, { limit: 1 }));
    const kind = embeddings.get(origin);
    const withheld: Withheld | undefined = kind === undefined ? 'unknown' : kind === 'hosted' ? 'hosted' : undefined;
    const r = redactor(rules);
    const content = request.content?.trim().slice(0, MAX_CONTENT_CHARS) ?? '';
    const title = tab.title?.trim() ?? '';
    const body: RelatedDraftRequest = {
      url,
      ...(!withheld && title ? { title: r(title) } : {}),
      ...(!withheld && content ? { content: r(content) } : {}),
      ...(request.mentions?.length ? { mentions: request.mentions.map(r) } : {}),
      ...(profile ? { profile } : {}),
      limit: MAX_RELATED,
      ...(refusesHosted({ serverUrl }) ? { no_hosted_embedding: true } : {}),
    };
    const res = await api.related(body);
    // The answer names the server's embedder whether or not this request embedded (no text sent, or the
    // flag refused a hosted one): it replaces the kind, so hosted stays known while no text goes out.
    embeddings.note(origin, res.embedding);

    return {
      status: 'ok',
      rows: res.data.map((d) => ({
        objectId: d.object_id,
        title: d.title,
        type: d.type,
        createdAt: d.created_at,
        reason: d.reason,
        ...('stance' in d ? { stance: d.stance ?? null } : {}),
      })),
      seenBefore: res.seen_before
        ? { objectId: res.seen_before.object_id, capturedAt: res.seen_before.captured_at, count: res.seen_before.count }
        : null,
      embedding: res.embedding,
      draftSent: !withheld && (title !== '' || content !== ''),
      ...(withheld ? { withheld } : {}),
    };
  }
}
