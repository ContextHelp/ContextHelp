import type { ApiClient } from '../api/client';
import type { SuggestResponse } from '../api/types';
import { domainAllowed, isLocalhost } from '../models/settings';
import type { OutboundRules } from '../models/outbound';
import { DEFAULT_RULES, redact, userRules } from '../redact/redact';
import { hasCredentialQueryKey, normalizeUrl } from '../url/normalize';
import { capturableUrl } from '../worker/capture';
import {
  PREFIX_MAX_CHARS,
  SUGGEST_LIMIT,
  backendOf,
  charCount,
  typeableTag,
  type Backends,
  type DraftRequest,
  type PrefixRequest,
  type SuggestAnswer,
  type SuggestService,
  type Suggestion,
} from './suggest';

/** What the worker reads of a tab: never taken from the request. */
export interface SuggestTab {
  url?: string;
  title?: string;
  incognito: boolean;
}

export interface SuggestWorkerDeps {
  /** The server in effect and a client with the token saved for it, read per call. */
  connect(): Promise<{ serverUrl: string; api: Pick<ApiClient, 'suggestDraft' | 'suggestQuery'> }>;
  /** Domain lists and the user's redaction patterns. */
  rules(): Promise<OutboundRules>;
  /** The stored lookups setting. Not read today: remote servers get nothing until a per-server opt-in exists. */
  lookupsEnabled(): Promise<boolean>;
  /** The tab's URL, title and window kind, from the browser. Rejects for a closed tab. */
  tab(tabId: number): Promise<SuggestTab>;
}

const UNKNOWN: Backends = { model: null, embedding: null };

function checkTabId(v: unknown): number {
  if (typeof v !== 'number' || !Number.isInteger(v) || v < 0) throw new TypeError('suggest: invalid tab');
  return v;
}

function checkProfile(v: unknown): string | undefined {
  if (v === undefined) return undefined;
  if (typeof v !== 'string') throw new TypeError('suggest: invalid profile');
  return v || undefined;
}

/** Server rows as pages show them: tags with `#`; a tag label no `#token` can hold is left out. */
function rowsOf(res: SuggestResponse): Suggestion[] {
  const out: Suggestion[] = [];
  for (const r of res.data) {
    if (typeof r?.value !== 'string' || (r.kind !== 'tag' && r.kind !== 'mention')) continue;
    if (r.kind === 'tag' && !typeableTag(r.value)) continue;
    out.push({
      value: r.kind === 'tag' ? `#${r.value}` : r.value,
      kind: r.kind,
      existing: r.existing === true,
      count: typeof r.count === 'number' ? r.count : 0,
    });
  }
  return out;
}

/** The mention token as `?q`: dotted (`person/ad`) in mention form, matched against slugs; else as typed. */
function mentionQuery(query: string): string {
  const q = query.replace(/\//g, '.');
  return q.includes('.') ? `@${q}` : q;
}

/**
 * Suggest requests for extension pages (served to them only). Every
 * request is about the tab the form shows, read here from the browser: a
 * tab never captured (incognito, not http(s), the server's own pages), a
 * page the domain lists refuse, or a server not on this computer sends
 * nothing (NFR-1, ADR-092 rule 8). Suggest is
 * match-only (URL and title, no draft content) for every server, whatever
 * suggest model it reports. The backends each answer reports are kept per
 * server so a page can say why.
 */
export class SuggestWorker implements SuggestService {
  private readonly backends = new Map<string, Backends>();

  constructor(private readonly deps: SuggestWorkerDeps) {}

  async draft(request: DraftRequest): Promise<SuggestAnswer | null> {
    const tabId = checkTabId(request?.tabId);
    const profile = checkProfile(request.profile);
    const ctx = await this.allowed(tabId);
    if (!ctx) return null;
    const { tab, rules, serverUrl, api } = ctx;
    // Pre-submit text is always redacted, whatever the capture setting (rule 14).
    const all = [...DEFAULT_RULES, ...userRules(rules.redactCustom)];
    const title = redact(tab.title ?? '', all).text.trim();
    const url = hasCredentialQueryKey(tab.url) ? undefined : normalizeUrl(tab.url);
    if (!title && !url) return null;
    const body = { ...(url ? { url } : {}), ...(title ? { title } : {}), ...(profile ? { profile } : {}), limit: SUGGEST_LIMIT };
    const settled = await Promise.allSettled([api.suggestDraft('tags', body), api.suggestDraft('mentions', body)]);
    const answers = settled.flatMap((s) => (s.status === 'fulfilled' ? [s.value] : []));
    if (answers.length === 0) throw (settled[0] as PromiseRejectedResult).reason;
    // A POST's `model` is the model it used (none: no content); keep what a GET said a draft would reach.
    const known = this.remember(serverUrl, { embedding: backendOf(answers[0].embedding) });
    return { rows: answers.flatMap(rowsOf), backends: known };
  }

  async prefix(request: PrefixRequest): Promise<SuggestAnswer | null> {
    const tabId = checkTabId(request?.tabId);
    const profile = checkProfile(request.profile);
    const { sigil, query } = request;
    if (sigil !== '#' && sigil !== '@') throw new TypeError('suggest: invalid sigil');
    if (typeof query !== 'string') throw new TypeError('suggest: invalid query');
    const q = sigil === '@' ? mentionQuery(query.trim()) : query.trim();
    if (!q || charCount(q) > PREFIX_MAX_CHARS) return null;
    const ctx = await this.allowed(tabId);
    if (!ctx) return null;
    const res = await ctx.api.suggestQuery(sigil === '#' ? 'tags' : 'mentions', q, { profile, limit: SUGGEST_LIMIT });
    const known = this.remember(ctx.serverUrl, { model: backendOf(res.model), embedding: backendOf(res.embedding) });
    return { rows: rowsOf(res), backends: known };
  }

  /** The tab, rules and server when a request about the tab may go out; else null. */
  private async allowed(tabId: number) {
    const [{ serverUrl, api }, rules] = await Promise.all([this.deps.connect(), this.deps.rules()]);
    // A server not on this computer gets nothing, whatever the lookups setting says: the per-server
    // remote opt-in does not exist yet, and a stored "on" may be left over from a local server.
    if (!isLocalhost(serverUrl)) return null;
    let tab: SuggestTab & { url: string };
    try {
      const t = await this.deps.tab(tabId);
      tab = { ...t, url: capturableUrl(t, new URL(serverUrl).origin) };
    } catch {
      return null;
    }
    if (!domainAllowed(new URL(tab.url).hostname, rules.domainAllow, rules.domainDeny)) return null;
    return { tab, rules, serverUrl, api };
  }

  /** Backends reported now for the server, over what it reported before; what it was silent on stays. */
  private remember(serverUrl: string, reported: Partial<Backends>): Backends {
    const key = new URL(serverUrl).origin;
    const before = this.backends.get(key) ?? UNKNOWN;
    const next: Backends = {
      model: reported.model ?? before.model,
      embedding: reported.embedding ?? before.embedding,
    };
    this.backends.set(key, next);
    return next;
  }
}
