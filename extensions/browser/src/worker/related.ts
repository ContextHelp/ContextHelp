import type { ApiClient } from '../api/client';
import type { RelatedDraftRequest } from '../api/types';
import type { Embedding, RelatedAnswer, RelatedRequest, RelatedService, Withheld } from '../assist/related';
import { MAX_RELATED } from '../assist/related';
import { isValidMention } from '../hint';
import { originOf } from '../models/captures';
import { checkDomain, redactor, type OutboundRules } from '../models/outbound';
import { isLocalhost } from '../models/settings';
import { hasCredentialQueryKey } from '../url/normalize';
import { capturableUrl, type TabFacts } from './capture';

/**
 * The embedder each server would use on draft content, per server origin,
 * as its answers report it (related here; suggest answers report it too,
 * ADR-092 rule 18). In memory: a worker restart forgets it, which only
 * withholds the draft until the server says again.
 */
export class EmbeddingKinds {
  private readonly kinds = new Map<string, Embedding>();

  get(origin: string): Embedding | undefined {
    return this.kinds.get(origin);
  }

  note(origin: string, kind: Embedding): void {
    this.kinds.set(origin, kind);
  }
}

export interface RelatedWorkerDeps {
  /** The server in effect, a client for it and the outbound rules (`serverConnection`). */
  connect(): Promise<{ serverUrl: string; api: Pick<ApiClient, 'related'>; rules: OutboundRules }>;
  /** The saved lookups choice (options). */
  lookupsEnabled(): Promise<boolean>;
  /** The tab's facts from the browser, title included. */
  tabInfo: { get(tabId: number): Promise<TabFacts & { title?: string }> };
  embeddings: EmbeddingKinds;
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
  if (r.profile !== undefined && r.profile !== null && typeof r.profile !== 'string') bad('profile');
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
 */
export class RelatedWorker implements RelatedService {
  constructor(private readonly deps: RelatedWorkerDeps) {}

  async forDraft(request: RelatedRequest): Promise<RelatedAnswer> {
    checkRequest(request);
    const { connect, lookupsEnabled, tabInfo, embeddings } = this.deps;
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
      ...(request.profile ? { profile: request.profile } : {}),
      limit: MAX_RELATED,
    };
    const res = await api.related(body);
    // A server that says hosted is never sent the draft again (until it says otherwise in a suggest answer).
    if (res.embedding !== 'none') embeddings.note(origin, res.embedding);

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
