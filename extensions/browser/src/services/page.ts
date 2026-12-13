import { defineService } from '@exo/messaging';
import type { KnowledgeObject } from '../api/types';
import type { Opening } from './navigate';

/**
 * Bus event the worker broadcasts when a window's active tab changes or
 * finishes loading, for tabs outside private windows. Pages take it as a
 * cue to read the page again through the worker.
 */
export const ACTIVE_TAB_CHANGED = 'activeTab.changed';

/** The cue: which window and tab, never the tab's URL or title. */
export type ActiveTab = {
  tabId: number;
  windowId: number;
};

/** The worker bus's broadcast events (`MessageBus<PageEvents>`). */
export interface PageEvents {
  [ACTIVE_TAB_CHANGED]: (tab: ActiveTab) => void;
}

/**
 * Why the page in the active tab was not looked up (FR-10 rules), so the
 * sidebar can say so; from then on nothing more about the page is sent.
 * - `no-tab`: the window shows no tab the browser names.
 * - `incognito`: the tab is in a private window; private pages are never looked up.
 * - `lookups-off`: the user has page lookups off.
 * - `remote-server`: the server is not on this computer.
 * - `no-grant`: the browser does not let the extension read tab addresses.
 * - `not-lookable`: not a web page, or its address carries a credential-shaped key.
 * - `domain`: the domain lists leave the site out.
 * - `history-recorded`: the server did not confirm it skips search history.
 * - `changed`: the server, profile or a setting changed while the request
 *   was in flight, with every rule still allowing it: asking again may work.
 * - `not-this-page`: the object asked about is not one the lookup found
 *   for the page in the tab.
 */
export type PageBlock =
  | 'no-tab'
  | 'incognito'
  | 'lookups-off'
  | 'remote-server'
  | 'no-grant'
  | 'not-lookable'
  | 'domain'
  | 'history-recorded'
  | 'changed'
  | 'not-this-page';

export const PAGE_BLOCKS: readonly PageBlock[] = [
  'no-tab',
  'incognito',
  'lookups-off',
  'remote-server',
  'no-grant',
  'not-lookable',
  'domain',
  'history-recorded',
  'changed',
  'not-this-page',
];

/**
 * The active tab's page as the worker read it: why it was not looked up,
 * or the object first captured from it (absent when none was) and how many
 * objects carry the page.
 */
export type PageView =
  | { blocked: PageBlock }
  | { blocked?: undefined; title: string; total: number; object?: KnowledgeObject };

/**
 * Objects related to the page's object by its mentions, one bounded list;
 * or why they were not asked for.
 */
export type RelatedView = { blocked: PageBlock } | { blocked?: undefined; items: KnowledgeObject[] };

/** Which window's active tab a page read is about; the worker resolves the tab. */
export interface PageParams {
  windowId?: number;
}

/**
 * The sidebar's page sections (FR-11), served by the worker to extension
 * pages only. Pages never pass a URL or a title: the worker reads the
 * window's active tab itself and applies the lookup rules to every
 * request about it.
 */
export interface PageService {
  /** The active tab's page: the reason it was not looked up, or what the server holds for it. */
  view(params: PageParams): Promise<PageView>;
  /**
   * Objects sharing the top mentions of the object the window's page was
   * captured as. Behind the same gate as `view`, run again: the object must
   * be one the lookup found for the active tab, and the search goes with
   * history=false, its rows dropped unless the server confirms
   * `X-Search-History: off`. A page not captured yet has none: its title
   * never goes to the server before a capture (ADR-092 rule 8).
   */
  related(params: PageParams & { objectId: string }): Promise<RelatedView>;
  /** `<server>/ui/` when lookups are in effect and the server serves its UI there (200), else null. */
  uiLink(): Promise<string | null>;
}

export const pageService = defineService<PageService>('page');

/**
 * Opens the sidebar on search results, for the omnibox: the panel when a
 * gesture allows it, else an open sidebar moves to the results.
 */
export interface SidepanelService {
  showSearch(q: string, at?: Opening): Promise<void>;
}

export const sidepanelService = defineService<SidepanelService>('sidepanel');
