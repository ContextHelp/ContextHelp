import { defineService } from '@exo/messaging';
import type { KnowledgeObject } from '../api/types';
import type { Opening } from './navigate';

/**
 * Bus event the worker broadcasts when a window's active tab changes or
 * finishes loading. Pages take it as a cue to read the page again through
 * the worker; they never send its URL anywhere.
 */
export const ACTIVE_TAB_CHANGED = 'activeTab.changed';

export type ActiveTab = {
  tabId: number;
  windowId: number;
  url: string;
  title: string;
};

/** The worker bus's broadcast events (`MessageBus<PageEvents>`). */
export interface PageEvents {
  [ACTIVE_TAB_CHANGED]: (tab: ActiveTab) => void;
}

/**
 * Why the page in the active tab was not looked up (FR-10 rules), so the
 * sidebar can say so; nothing about the page was sent.
 * - `no-tab`: the window shows no tab the browser names.
 * - `lookups-off`: the user has page lookups off.
 * - `remote-server`: the server is not on this computer.
 * - `no-grant`: the browser does not let the extension read tab addresses.
 * - `not-lookable`: not a web page, or its address carries a credential-shaped key.
 * - `domain`: the domain lists leave the site out.
 * - `history-recorded`: the server did not confirm it skips search history.
 */
export type PageBlock =
  | 'no-tab'
  | 'lookups-off'
  | 'remote-server'
  | 'no-grant'
  | 'not-lookable'
  | 'domain'
  | 'history-recorded';

export const PAGE_BLOCKS: readonly PageBlock[] = [
  'no-tab',
  'lookups-off',
  'remote-server',
  'no-grant',
  'not-lookable',
  'domain',
  'history-recorded',
];

/**
 * The active tab's page as the worker read it: why it was not looked up,
 * or the object first captured from it (absent when none was) and how many
 * objects carry the page.
 */
export type PageView =
  | { blocked: PageBlock }
  | { blocked?: undefined; title: string; total: number; object?: KnowledgeObject };

/** Objects related to the page's object by its mentions, one bounded list. */
export interface RelatedView {
  items: KnowledgeObject[];
}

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
   * Objects sharing the object's top mentions. Server data only: nothing
   * about the page itself is sent. A page not captured yet has none: its
   * title never goes to the server before a capture (ADR-092 rule 8).
   */
  related(params: { objectId: string }): Promise<RelatedView>;
  /** `<server>/ui/` when the server serves its UI there (200), else null. */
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
