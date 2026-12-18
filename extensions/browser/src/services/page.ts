import { defineService } from '@exo/messaging';
import type { KnowledgeObject } from '../api/types';
import type { Stance } from '../ui/stance';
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
 * Why the page in the active tab was not looked up, so the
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
 * or an object captured from it (absent when none was) and how many
 * objects carry the page. `keyed`: `object` is the page object stored
 * under the page's URL as its source key in the active profile, the one a
 * page capture to that profile updates instead of adding another; it is
 * then the object shown. `url`: the page's canonical URL the lookup was
 * for, so a page that shows another tab can tell the answer is not about
 * its page.
 */
export type PageView =
  | { blocked: PageBlock }
  | { blocked?: undefined; url: string; title: string; total: number; object?: KnowledgeObject; keyed?: true };

/**
 * Objects related to the page's object by its mentions, one bounded list;
 * or why they were not asked for.
 */
export type RelatedView = { blocked: PageBlock } | { blocked?: undefined; items: KnowledgeObject[] };

/**
 * A highlight captured from the page, as the side panel lists it:
 * the quote, stance and note; `own` false for someone else's capture,
 * which carries no stance or note and counts toward no stance value.
 */
export type PageCapture = {
  /** The capture's object id. */
  id: string;
  /** The quoted text (the anchor's `exact`). */
  quote: string;
  stance: Stance | null;
  note: string;
  own: boolean;
  capturedAt: string;
};

/**
 * The page's highlight captures, or why they were not asked for. `missing`:
 * ids whose anchor did not resolve when the tab last painted the page ("not
 * on page anymore"); `overLimit`: how many past the paint limit are neither
 * painted nor listed; `moreOnServer`: the server holds more than its first
 * page (its answer's `next_cursor` was not null).
 */
export type PageCapturesView =
  | { blocked: PageBlock }
  | { blocked?: undefined; items: PageCapture[]; missing: string[]; overLimit: number; moreOnServer: boolean };

/** Every stance value and `none`, each counted. */
export type StanceTally = Record<Stance | 'none', number>;

/**
 * The caller's stance spread for a mention of the page's object, or
 * why not: `ownerOnly` when the server refused a caller that is not the
 * owner (the panel hides the spread).
 */
export type SpreadView =
  | { blocked: PageBlock }
  | { blocked?: undefined; ownerOnly: true }
  | { blocked?: undefined; ownerOnly?: undefined; total: number; byStance: StanceTally };

/** Which window's active tab a page read is about; the worker resolves the tab. */
export interface PageParams {
  windowId?: number;
}

/**
 * The sidebar's page sections, served by the worker to extension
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
  /**
   * The highlight captures of the window's page, through the page-captures
   * lookup's gate and cache (the ones revisit paints from), with what is
   * not shown: anchors that did not resolve, highlights past the limit.
   */
  captures(params: PageParams): Promise<PageCapturesView>;
  /**
   * The stance spread of `slug`, a mention of `objectId`: only for an
   * object the lookup found for the window's page and a mention it carries
   * (`not-this-page` otherwise); the gate runs again first.
   */
  stanceSpread(params: PageParams & { objectId: string; slug: string }): Promise<SpreadView>;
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
