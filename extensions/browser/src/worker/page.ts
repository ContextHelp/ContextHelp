import type { MessageBus } from '@exo/types';
import type { KnowledgeObject } from '../api/types';
import type { SearchPage, SearchParams } from '../data/source';
import { MAX_PARAM } from '../routes/targets';
import type { NavigateService, Opening } from '../services/navigate';
import {
  ACTIVE_TAB_CHANGED,
  type ActiveTab,
  type PageEvents,
  type PageParams,
  type PageService,
  type PageView,
  type RelatedView,
  type SidepanelService,
} from '../services/page';
import type { PageLookup } from './lookup';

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
}

export interface PageWorkerDeps {
  tabs: { query(q: { active: true; windowId?: number; lastFocusedWindow?: boolean }): Promise<TabLike[]> };
  /** The lookup worker: every request about the page goes through its gate. */
  lookups: { page(url: string): Promise<PageLookup> };
  /** The knowledge worker: object reads, and search with the worker's profile. */
  knowledge: {
    objects: { get(id: string): Promise<KnowledgeObject> };
    search(q: string, params: SearchParams): Promise<SearchPage>;
  };
  /** The server's UI link when it serves one (see probeUi). */
  uiProbe(): Promise<string | null>;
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

function windowOf(params: PageParams | undefined): number | undefined {
  const id = params?.windowId;
  if (id === undefined) return undefined;
  if (typeof id !== 'number' || !Number.isSafeInteger(id) || id < 0) throw new Error('page: windowId must be a window id');
  return id;
}

/**
 * The sidebar's page sections (FR-11), in the worker. It reads the
 * window's active tab itself (pages pass at most a window id) and sends
 * nothing about the page unless the lookup gate allows it: lookups on, a
 * local server, the tabs grant, a lookable URL, the domain lists, the
 * server's history opt-out. Blocked, it answers why.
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
    const found = await this.deps.lookups.page(tab.url ?? '');
    if (found.blocked) return { blocked: found.blocked };
    const title = tab.title ?? '';
    const first = found.objectIds[0];
    if (!first) return { title, total: found.total };
    return { title, total: found.total, object: await this.deps.knowledge.objects.get(first) };
  }

  async related({ objectId }: { objectId: string }): Promise<RelatedView> {
    const o = await this.deps.knowledge.objects.get(objectId);
    const q = relatedQuery(o.mentions ?? []);
    if (!q) return { items: [] };
    const res = await this.deps.knowledge.search(q, { profile: null, limit: RELATED_LIMIT });
    return { items: res.items.filter((r) => r.id !== o.id) };
  }

  uiLink(): Promise<string | null> {
    return this.deps.uiProbe();
  }
}

export interface BroadcasterDeps {
  bus: Pick<MessageBus<PageEvents>, 'broadcast'>;
  tabs: { get(tabId: number): Promise<TabLike> };
}

/**
 * Tells extension pages when a window's active tab changed or finished
 * loading (bus event `activeTab.changed`); the sidebar then reads its
 * page again through the worker. The bus's hub admits extension pages only.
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
    if (typeof tab.windowId !== 'number') return;
    const payload: ActiveTab = { tabId, windowId: tab.windowId, url: tab.url ?? '', title: tab.title ?? '' };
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
