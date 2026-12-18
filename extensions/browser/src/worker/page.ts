import type { MessageBus } from '@exo/types';
import type { EntityStanceSpread, KnowledgeObject } from '../api/types';
import { MAX_PARAM } from '../routes/targets';
import { STANCES } from '../ui/stance';
import type { NavigateService, Opening } from '../services/navigate';
import {
  ACTIVE_TAB_CHANGED,
  type ActiveTab,
  type PageEvents,
  type PageBlock,
  type PageCapturesView,
  type PageParams,
  type PageService,
  type PageView,
  type RelatedView,
  type SidepanelService,
  type SpreadView,
  type StanceTally,
} from '../services/page';
import type { PageLookup, RelatedLookup, SpreadLookup } from './lookup';
import type { PagePaint } from './revisit';

/** Mentions of the page's object a related search asks about. */
export const RELATED_MENTIONS = 3;
/** Objects a related search asks for. */
const RELATED_LIMIT = 10;

interface TabLike {
  id?: number;
  windowId?: number;
  url?: string;
  title?: string;
  active?: boolean;
  incognito?: boolean;
}

export interface PageWorkerDeps {
  tabs: { query(q: { active: true; windowId?: number; lastFocusedWindow?: boolean }): Promise<TabLike[]> };
  /** The lookup worker: every request about the page goes through its gate. */
  lookups: {
    page(url: string): Promise<PageLookup>;
    related(url: string, objectId: string, build: (o: KnowledgeObject) => string | null, limit: number): Promise<RelatedLookup>;
    /** The stance spread of a mention of one of the page's objects (GET /entities/{slug}/stance). */
    spread(url: string, objectId: string, slug: string): Promise<SpreadLookup>;
    /** Whether lookups are in effect (on, and the server on this computer). */
    active(): Promise<boolean>;
  };
  /** The knowledge worker: the object read once the lookup found it. */
  knowledge: { objects: { get(id: string): Promise<KnowledgeObject> } };
  /** The server's UI link when it serves one (see probeUi). */
  uiProbe(): Promise<string | null>;
  /**
   * The revisit worker: the page's highlights through the page-captures
   * lookup's gate and cache, and the anchors a tab's paint did not resolve.
   */
  revisit: {
    pageFor(tab: { url: string; incognito?: boolean }): Promise<PagePaint | { blocked: PageBlock }>;
    missingOn(tabId: number, url: string): string[];
  };
}

/**
 * The related search for mentions: `related=="<mention>"` for each of the
 * first RELATED_MENTIONS distinct ones, OR-chained (RSQL `,`). A mention
 * with a quote or backslash would break out of the string: skipped.
 */
export function relatedQuery(mentions: readonly unknown[]): string | null {
  const picked = [
    ...new Set(mentions.filter((m): m is string => typeof m === 'string' && m !== '' && !/["\\]/.test(m))),
  ].slice(0, RELATED_MENTIONS);
  return picked.length ? picked.map((m) => `related=="${m}"`).join(',') : null;
}

/**
 * Whether the server serves its UI at `/ui/`: one GET, no cookies, no
 * token, redirects not followed; only a 200 counts. The health payload
 * carries no such flag.
 */
export async function probeUi(serverUrl: string, fetchImpl: typeof fetch): Promise<string | null> {
  const url = `${serverUrl.replace(/\/+$/, '')}/ui/`;
  try {
    const res = await fetchImpl(url, { method: 'GET', credentials: 'omit', redirect: 'manual', cache: 'no-store' });
    return res.status === 200 ? url : null;
  } catch {
    return null;
  }
}

/** The spread's slug: a short string a `mention=="…"` search can quote. */
function slugOf(v: unknown): string {
  if (typeof v !== 'string' || v === '' || v.length > MAX_PARAM || /["\\]/.test(v)) {
    throw new Error(`page: slug must be a string of 1-${MAX_PARAM} characters, without quotes or backslashes`);
  }
  return v;
}

/** The server's spread as the panel gets it; anything but counts for every stance is refused. */
function tallyOf(spread: EntityStanceSpread): SpreadView {
  const by = (spread as { by_stance?: unknown })?.by_stance;
  const count = (v: unknown): number => {
    if (typeof v !== 'number' || !Number.isSafeInteger(v) || v < 0) throw new Error('page: malformed stance spread');
    return v;
  };
  if (typeof by !== 'object' || by === null) throw new Error('page: malformed stance spread');
  const byStance = Object.fromEntries(
    [...STANCES, 'none' as const].map((s) => [s, count((by as Record<string, unknown>)[s])]),
  ) as StanceTally;
  return { total: count(spread.total), byStance };
}

function windowOf(params: PageParams | undefined): number | undefined {
  const id = params?.windowId;
  if (id === undefined) return undefined;
  if (typeof id !== 'number' || !Number.isSafeInteger(id) || id < 0) throw new Error('page: windowId must be a window id');
  return id;
}

/**
 * The sidebar's page sections, in the worker. It reads the
 * window's active tab itself (pages pass at most a window id) and sends
 * nothing about the page unless the lookup gate allows it: not a private
 * window, lookups on, a local server, the tabs grant, a lookable URL, the
 * domain lists, the server's history opt-out. Blocked, it answers why.
 */
export class PageWorker implements PageService {
  constructor(private readonly deps: PageWorkerDeps) {}

  private async tab(params: PageParams | undefined): Promise<TabLike | null> {
    const windowId = windowOf(params);
    const [tab] = await this.deps.tabs.query(
      windowId === undefined ? { active: true, lastFocusedWindow: true } : { active: true, windowId },
    );
    return tab ?? null;
  }

  async view(params: PageParams): Promise<PageView> {
    const tab = await this.tab(params);
    if (!tab) return { blocked: 'no-tab' };
    if (tab.incognito) return { blocked: 'incognito' };
    const found = await this.deps.lookups.page(tab.url ?? '');
    if (found.blocked) return { blocked: found.blocked };
    const title = tab.title ?? '';
    // The page object a page capture would update, else the first found.
    const first = found.keyedId ?? found.objectIds[0];
    if (!first) return { url: found.url, title, total: found.total };
    const object = await this.deps.knowledge.objects.get(first);
    return { url: found.url, title, total: found.total, object, ...(found.keyedId ? { keyed: true as const } : {}) };
  }

  /** Related by mentions, for the window's active tab: the gate runs again in the lookup worker. */
  async related(params: PageParams & { objectId: string }): Promise<RelatedView> {
    const tab = await this.tab(params);
    if (!tab) return { blocked: 'no-tab' };
    if (tab.incognito) return { blocked: 'incognito' };
    return this.deps.lookups.related(tab.url ?? '', params.objectId, (o) => relatedQuery(o.mentions ?? []), RELATED_LIMIT);
  }

  /**
   * The page's highlight captures for the side panel: the revisit read
   * (same gate, same cache; nothing reaches the tab), what did not resolve
   * when the tab last painted this page, and how many are past the limit.
   */
  async captures(params: PageParams): Promise<PageCapturesView> {
    const tab = await this.tab(params);
    if (!tab) return { blocked: 'no-tab' };
    if (tab.incognito) return { blocked: 'incognito' };
    const page = await this.deps.revisit.pageFor({ url: tab.url ?? '', incognito: tab.incognito });
    if ('blocked' in page) return { blocked: page.blocked };
    const { highlights, url } = page.request;
    const notOwn = new Set(page.notOwn);
    const ids = new Set(highlights.map((h) => h.id));
    const missing = tab.id === undefined ? [] : this.deps.revisit.missingOn(tab.id, url).filter((id) => ids.has(id));
    return {
      items: highlights.map((h) => ({
        id: h.id,
        quote: h.anchor.exact,
        stance: h.stance,
        note: h.note,
        own: !notOwn.has(h.id),
        capturedAt: h.capturedAt,
      })),
      missing,
      overLimit: page.overLimit.length,
      moreOnServer: page.truncated,
    };
  }

  /**
   * The stance spread of a mention of the page's object, through the
   * lookup worker (its gate, history probe and re-check; the object must
   * be one the lookup found for the window's page and carry the mention).
   * A caller that is not the owner is refused by the server (403
   * OWNER_ONLY_FIELD): `ownerOnly`.
   */
  async stanceSpread(params: PageParams & { objectId: string; slug: string }): Promise<SpreadView> {
    const slug = slugOf(params?.slug);
    const tab = await this.tab(params);
    if (!tab) return { blocked: 'no-tab' };
    if (tab.incognito) return { blocked: 'incognito' };
    try {
      const r = await this.deps.lookups.spread(tab.url ?? '', params.objectId, slug);
      return r.blocked ? { blocked: r.blocked } : tallyOf(r.spread);
    } catch (e) {
      const r = e as { kind?: unknown; status?: unknown; code?: unknown } | null;
      if (r?.kind === 'rejected' && r.status === 403 && r.code === 'OWNER_ONLY_FIELD') return { ownerOnly: true };
      throw e;
    }
  }

  /** Probed only while lookups are in effect: else no link, and nothing sent. */
  async uiLink(): Promise<string | null> {
    return (await this.deps.lookups.active()) ? this.deps.uiProbe() : null;
  }
}

export interface BroadcasterDeps {
  bus: Pick<MessageBus<PageEvents>, 'broadcast'>;
  tabs: { get(tabId: number): Promise<TabLike> };
}

/**
 * Tells extension pages when a window's active tab changed or finished
 * loading (bus event `activeTab.changed`, window and tab ids only); the
 * sidebar then reads its page again through the worker. Tabs in private
 * windows are not announced. The bus's hub admits extension pages only.
 */
export class ActiveTabBroadcaster {
  constructor(private readonly deps: BroadcasterDeps) {}

  async onActivated(info: { tabId: number }): Promise<void> {
    try {
      await this.send(await this.deps.tabs.get(info.tabId), info.tabId);
    } catch {
      // A tab closed before it could be read: nothing to tell.
    }
  }

  async onUpdated(tabId: number, change: { status?: string }, tab: TabLike): Promise<void> {
    if (change.status !== 'complete' || !tab.active) return;
    await this.send(tab, tabId);
  }

  private async send(tab: TabLike, tabId: number): Promise<void> {
    if (typeof tab.windowId !== 'number' || tab.incognito) return;
    const payload: ActiveTab = { tabId, windowId: tab.windowId };
    await this.deps.bus.broadcast(ACTIVE_TAB_CHANGED, payload);
  }
}

/** The omnibox's way into the sidebar: search results, through navigate(). */
export class SidepanelWorker implements SidepanelService {
  constructor(private readonly navigator: Pick<NavigateService, 'navigate'>) {}

  async showSearch(q: string, at?: Opening): Promise<void> {
    if (typeof q !== 'string' || q.length > MAX_PARAM) throw new Error(`sidepanel: query must be a string of at most ${MAX_PARAM} characters`);
    await this.navigator.navigate({ kind: 'browse', q: q.trim() }, at);
  }
}
