import { eventKind, type ServerEvent } from '../api/sse';
import type { PaintRequest, PaintResult } from '../content/repaint/request';
import { pageHighlights, type PageCapturesCache, type PageHighlights } from '../models/page-captures';
import { normalizeUrl } from '../url/normalize';
import type { PageBlock } from '../services/page';
import type { ContentTabs } from './content';
import { lookupUrl, type LookupWorker } from './lookup';

export interface RevisitTab {
  id?: number;
  url?: string;
  incognito?: boolean;
}

export interface RevisitDeps {
  /**
   * The URL lookup rules (FR-10): the page-captures lookup goes through the
   * same gate; a server found recording history by any lookup clears what
   * was painted from it.
   */
  lookups: Pick<LookupWorker, 'target' | 'send' | 'onHistoryRecorded'>;
  cache: PageCapturesCache;
  content: Pick<ContentTabs, 'paint' | 'unpaint'>;
  tabs: {
    get(tabId: number): Promise<RevisitTab>;
    query(q: { active?: boolean }): Promise<RevisitTab[]>;
  };
  /**
   * Whether the tab runs the content script that paints: no lookup is sent
   * for a tab that could not show the answer.
   */
  painterIn(tabId: number): Promise<boolean>;
}

/**
 * The highlights of a tab's page that are not painted, by object id: an
 * anchor that did not resolve ("not on page anymore"), or one past the
 * paint limit ("not shown (limit)"), and whether the server holds more
 * than it answered.
 */
export type NotShown = { missing: string[]; overLimit: string[]; truncated: boolean };

/**
 * A page's paint request, with what the limit kept out of it and the ids
 * of highlights that are someone else's (no owner fields).
 */
export type PagePaint = { request: PaintRequest; overLimit: string[]; truncated: boolean; notOwn: string[] };

const NONE: NotShown = { missing: [], overLimit: [], truncated: false };

function field(e: ServerEvent, name: string): string | null {
  const v = typeof e.data === 'object' && e.data !== null ? (e.data as Record<string, unknown>)[name] : undefined;
  return typeof v === 'string' && v !== '' ? v : null;
}

function canonical(raw: string): string | null {
  try {
    return normalizeUrl(raw);
  } catch {
    return null;
  }
}

function pagePaint(url: string, { highlights, overLimit, truncated, notOwn }: PageHighlights): PagePaint {
  return { request: { url, highlights }, overLimit, truncated, notOwn };
}

/** The ids of `answer` that were sent: the answer comes from a process the page shares. */
function sentIds(answer: unknown, key: keyof PaintResult, sent: Set<string>): string[] {
  const list = typeof answer === 'object' && answer !== null ? (answer as Record<string, unknown>)[key] : undefined;
  return Array.isArray(list) ? list.filter((id): id is string => typeof id === 'string' && sent.has(id)) : [];
}

/**
 * Revisit (FR-21), the worker's half. When a tab's page finishes loading,
 * its highlight captures are fetched with the page-captures lookup (S-14)
 * through the URL lookup gate (lookups in effect, a local server, domain
 * allowed, `tabs` grant, the history probe confirmed, `history=false`, the
 * canonical URL and nothing else) and kept in memory for 10 minutes. The
 * tab's top frame gets them to paint, and answers which anchors did not
 * resolve, as ids; those are kept per tab for the side panel ("not on page
 * anymore"), with the ids past the paint limit ("not shown (limit)"). A
 * tab that moved on meanwhile gets nothing.
 *
 * Every closed gate sends nothing and paints nothing. Lookups turned off,
 * the domain lists, the grant, the server or the token changed (`forget`):
 * the cache is wiped, answers still in flight are dropped, and the tabs
 * painted are cleared.
 */
export class RevisitWorker {
  private readonly painted = new Set<number>();
  private readonly notShownIn = new Map<number, NotShown & { url: string }>();
  private readonly latest = new Map<number, number>();
  private epoch = 0;

  constructor(private readonly deps: RevisitDeps) {
    // At once, not on the next load: the tabs painted from that server are
    // cleared and its pages dropped from the cache.
    deps.lookups.onHistoryRecorded(() => void this.forget());
  }

  async onUpdated(tabId: number, change: { status?: string }, tab: RevisitTab): Promise<void> {
    if (change.status !== 'complete' || tab.incognito || !tab.url) return;
    const request = (this.latest.get(tabId) ?? 0) + 1;
    this.latest.set(tabId, request);
    const epoch = this.epoch;
    const current = () => this.latest.get(tabId) === request && this.epoch === epoch;
    try {
      if (!lookupUrl(tab.url) || !(await this.deps.painterIn(tabId))) return;
      const page = await this.forUrl({ url: tab.url, incognito: tab.incognito });
      if (!page || page.request.highlights.length === 0 || !current()) return;
      const paint = page.request;
      // The tab may have moved on while the lookup ran.
      const now = await this.deps.tabs.get(tabId);
      if (now.incognito || !now.url || lookupUrl(now.url) !== paint.url || !current()) return;
      this.painted.add(tabId);
      const answer = await this.deps.content.paint(tabId, paint);
      if (!current()) return;
      this.notShownIn.set(tabId, {
        url: paint.url,
        missing: sentIds(answer, 'missing', new Set(paint.highlights.map((h) => h.id))),
        overLimit: page.overLimit,
        truncated: page.truncated,
      });
    } catch {
      // No content script answering, a tab closed, a lookup that failed:
      // nothing painted.
    }
  }

  onRemoved(tabId: number): void {
    this.painted.delete(tabId);
    this.notShownIn.delete(tabId);
    this.latest.delete(tabId);
  }

  /** The highlights of the tab's page that are not painted, and why. */
  notShown(tabId: number): NotShown {
    const kept = this.notShownIn.get(tabId);
    return kept ? { missing: kept.missing, overLimit: kept.overLimit, truncated: kept.truncated } : NONE;
  }

  /**
   * Ids whose anchor did not resolve when the tab last painted `url` (its
   * canonical URL); none when the tab painted another page or nothing.
   */
  missingOn(tabId: number, url: string): string[] {
    const kept = this.notShownIn.get(tabId);
    return kept && kept.url === url ? [...kept.missing] : [];
  }

  /**
   * The page's paint request, from the cache while fresh, else from the
   * page-captures lookup; null when the page may not be looked up now or
   * the lookup failed. A page in a private window, or one not known to be
   * in a normal window, is never looked up, whoever calls.
   */
  async forUrl(tab: { url: string; incognito?: boolean }): Promise<PagePaint | null> {
    const page = await this.pageFor(tab);
    return 'blocked' in page ? null : page;
  }

  /**
   * `forUrl` for the side panel: the same gate and cache, with the reason
   * when the page may not be looked up (`changed` when the gate changed
   * while the lookup was in flight). Paints nothing; a failed lookup throws.
   */
  async pageFor({ url: raw, incognito }: { url: string; incognito?: boolean }): Promise<PagePaint | { blocked: PageBlock }> {
    if (incognito !== false) return { blocked: 'incognito' };
    const epoch = this.epoch;
    const target = await this.deps.lookups.target(raw);
    if (target.blocked) return { blocked: target.blocked };
    const hit = this.deps.cache.fresh(target.scope.serverOrigin, target.url);
    if (hit) return pagePaint(target.url, hit);
    const sent = await this.deps.lookups.send(raw, (url, ctx) => ctx.api.pageCaptures(url));
    if (sent.blocked) return { blocked: sent.blocked };
    if (epoch !== this.epoch) return { blocked: 'changed' };
    const page = pageHighlights(sent.url, sent.res.data, sent.res.next_cursor !== null);
    this.deps.cache.put(sent.scope.serverOrigin, sent.url, page);
    return pagePaint(sent.url, page);
  }

  /**
   * A server event: object.ingested drops the page it came from,
   * object.ingested or object.updated the pages listing the object.
   */
  async onServerEvent(e: ServerEvent): Promise<void> {
    const kind = eventKind(e.type);
    if (kind !== 'object.ingested' && kind !== 'object.updated') return;
    const source = kind === 'object.ingested' ? field(e, 'source') : null;
    const url = source ? canonical(source) : null;
    if (url) this.deps.cache.invalidate(url);
    const objectId = field(e, 'object_id');
    if (objectId) this.deps.cache.invalidateObject(objectId);
  }

  /** Nothing kept, nothing in flight lands, every painted tab cleared. */
  async forget(): Promise<void> {
    this.epoch++;
    this.deps.cache.clear();
    this.notShownIn.clear();
    const tabs = [...this.painted];
    this.painted.clear();
    await Promise.all(tabs.map((tabId) => this.deps.content.unpaint(tabId).catch(() => undefined)));
  }

  /** `forget`, then the active tabs are painted again where lookups allow. */
  async refresh(): Promise<void> {
    await this.forget();
    for (const t of await this.deps.tabs.query({ active: true })) {
      if (t.id !== undefined) void this.onUpdated(t.id, { status: 'complete' }, t);
    }
  }
}
