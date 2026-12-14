import { eventKind, type ServerEvent } from '../api/sse';
import type { PaintRequest, PaintResult } from '../content/repaint/request';
import { toPaintRequest, type PageCapturesCache } from '../models/page-captures';
import { normalizeUrl } from '../url/normalize';
import type { ContentTabs } from './content';
import { lookupUrl, type LookupWorker } from './lookup';

export interface RevisitTab {
  id?: number;
  url?: string;
  incognito?: boolean;
}

export interface RevisitDeps {
  /** The URL lookup rules (FR-10): the page-captures lookup goes through the same gate. */
  lookups: Pick<LookupWorker, 'target' | 'send'>;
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
 * anymore"). A tab that moved on meanwhile gets nothing.
 *
 * Every closed gate sends nothing and paints nothing. Lookups turned off,
 * the domain lists, the grant, the server or the token changed (`forget`):
 * the cache is wiped, answers still in flight are dropped, and the tabs
 * painted are cleared.
 */
export class RevisitWorker {
  private readonly painted = new Set<number>();
  private readonly missingIds = new Map<number, string[]>();
  private readonly latest = new Map<number, number>();
  private epoch = 0;

  constructor(private readonly deps: RevisitDeps) {}

  async onUpdated(tabId: number, change: { status?: string }, tab: RevisitTab): Promise<void> {
    if (change.status !== 'complete' || tab.incognito || !tab.url) return;
    const request = (this.latest.get(tabId) ?? 0) + 1;
    this.latest.set(tabId, request);
    const epoch = this.epoch;
    const current = () => this.latest.get(tabId) === request && this.epoch === epoch;
    try {
      if (!lookupUrl(tab.url) || !(await this.deps.painterIn(tabId))) return;
      const paint = await this.forUrl(tab.url);
      if (!paint || paint.highlights.length === 0 || !current()) return;
      // The tab may have moved on while the lookup ran.
      const now = await this.deps.tabs.get(tabId);
      if (now.incognito || !now.url || lookupUrl(now.url) !== paint.url || !current()) return;
      this.painted.add(tabId);
      const answer = await this.deps.content.paint(tabId, paint);
      if (!current()) return;
      this.missingIds.set(tabId, sentIds(answer, 'missing', new Set(paint.highlights.map((h) => h.id))));
    } catch {
      // No content script answering, a tab closed, a lookup that failed:
      // nothing painted.
    }
  }

  onRemoved(tabId: number): void {
    this.painted.delete(tabId);
    this.missingIds.delete(tabId);
    this.latest.delete(tabId);
  }

  /** The highlights of the tab's page whose anchor did not resolve, by object id. */
  missing(tabId: number): string[] {
    return this.missingIds.get(tabId) ?? [];
  }

  /**
   * The page's paint request, from the cache while fresh, else from the
   * page-captures lookup; null when the page may not be looked up now or
   * the lookup failed.
   */
  async forUrl(raw: string): Promise<PaintRequest | null> {
    const epoch = this.epoch;
    const target = await this.deps.lookups.target(raw);
    if (target.blocked) return null;
    const hit = this.deps.cache.fresh(target.scope.serverOrigin, target.url);
    if (hit) return { url: target.url, highlights: hit };
    const sent = await this.deps.lookups.send(raw, (url, ctx) => ctx.api.pageCaptures(url));
    if (sent.blocked || epoch !== this.epoch) return null;
    const paint = toPaintRequest(sent.url, sent.res.data);
    this.deps.cache.put(sent.scope.serverOrigin, sent.url, paint.highlights);
    return paint;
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
    this.missingIds.clear();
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
