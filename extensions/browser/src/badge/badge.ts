import type { Lookup } from '../services/contracts';
import { BADGE_BACKGROUND, BADGE_TEXT } from '../ui/badge-colors';

/** Quiet time per tab before its page is looked up (FR-10). */
export const BADGE_DEBOUNCE_MS = 500;

/** The browser's toolbar action, the badge part. */
export interface BadgeAction {
  setBadgeText(details: { tabId?: number; text: string }): Promise<unknown> | unknown;
  setBadgeBackgroundColor(details: { tabId?: number; color: string }): Promise<unknown> | unknown;
  /** Chrome 110+, Firefox: absent elsewhere. */
  setBadgeTextColor?(details: { tabId?: number; color: string }): Promise<unknown> | unknown;
}

export interface BadgeTab {
  id?: number;
  url?: string;
  incognito?: boolean;
}

export interface BadgeDeps {
  /** The worker's lookups: they apply every lookup rule and answer null when a page is not looked up. */
  lookups: { forUrl(url: string): Promise<Lookup | null>; active(): Promise<boolean> };
  /** Whether the runtime `tabs` grant is held (asked for when the user turns lookups on). */
  tabsGranted(): Promise<boolean>;
  action: BadgeAction;
  tabs: {
    get(tabId: number): Promise<BadgeTab>;
    query(q: { active?: boolean }): Promise<BadgeTab[]>;
  };
}

interface TabState {
  timer?: ReturnType<typeof setTimeout>;
  /** URL from the latest tab update; undefined: read the tab when it runs. */
  url?: string;
  /** Bumped by every update: an answer for an older one is dropped. */
  latest: number;
  running: boolean;
  again: boolean;
}

/**
 * The known-page badge (FR-10): the number of objects whose source is the
 * tab's page, on the toolbar button of that tab; empty for none.
 *
 * Runs when a tab finishes loading or is activated, only while the `tabs`
 * grant is held. Updates of one tab within 500 ms make one lookup, and a
 * tab has at most one lookup in flight: updates arriving meanwhile run
 * after it, latest page only, and the older answer is dropped.
 */
export class BadgeController {
  private readonly tabs = new Map<number, TabState>();
  // Bumped by refresh(): answers in flight before it never land.
  private generation = 0;

  constructor(private readonly deps: BadgeDeps) {}

  onUpdated(tabId: number, change: { status?: string }, tab: BadgeTab): void {
    if (change.status !== 'complete' || tab.incognito) return;
    this.schedule(tabId, tab.url ?? undefined);
  }

  onActivated({ tabId }: { tabId: number }): void {
    this.schedule(tabId);
  }

  onRemoved(tabId: number): void {
    const s = this.tabs.get(tabId);
    if (s?.timer) clearTimeout(s.timer);
    this.tabs.delete(tabId);
  }

  /**
   * Lookups, server or profile changed: every badge is cleared, answers in
   * flight are dropped, and while lookups are in effect the active tabs
   * are looked up again.
   */
  async refresh(): Promise<void> {
    this.generation++;
    await this.clearAll();
    if (!(await this.deps.lookups.active())) return;
    for (const t of await this.deps.tabs.query({ active: true })) {
      if (t.id !== undefined && !t.incognito) this.schedule(t.id);
    }
  }

  private async clearAll(): Promise<void> {
    for (const t of await this.deps.tabs.query({})) {
      if (t.id !== undefined) await this.paint(t.id, '');
    }
  }

  private schedule(tabId: number, url?: string): void {
    let s = this.tabs.get(tabId);
    if (!s) {
      s = { latest: 0, running: false, again: false };
      this.tabs.set(tabId, s);
    }
    s.url = url;
    s.latest++;
    if (s.timer) clearTimeout(s.timer);
    s.timer = setTimeout(() => void this.fire(tabId), BADGE_DEBOUNCE_MS);
  }

  private async fire(tabId: number): Promise<void> {
    const s = this.tabs.get(tabId);
    if (!s) return;
    s.timer = undefined;
    if (s.running) {
      s.again = true;
      return;
    }
    s.running = true;
    try {
      do {
        s.again = false;
        await this.run(tabId, s);
      } while (s.again && this.tabs.get(tabId) === s);
    } finally {
      s.running = false;
    }
  }

  private async run(tabId: number, s: TabState): Promise<void> {
    const request = s.latest;
    const generation = this.generation;
    const current = () => s.latest === request && this.generation === generation && this.tabs.get(tabId) === s;
    try {
      if (!(await this.deps.tabsGranted())) return;
      let url = s.url;
      if (url === undefined) {
        const tab = await this.deps.tabs.get(tabId);
        if (tab.incognito) return;
        url = tab.url;
      }
      const found = url ? await this.deps.lookups.forUrl(url) : null;
      if (!current()) return;
      await this.paint(tabId, found && found.total > 0 ? String(found.total) : '');
    } catch {
      // A tab closed meanwhile, or a lookup that failed: no badge to show.
    }
  }

  private async paint(tabId: number, text: string): Promise<void> {
    const { action } = this.deps;
    try {
      if (text !== '') {
        await action.setBadgeBackgroundColor({ tabId, color: BADGE_BACKGROUND });
        await action.setBadgeTextColor?.({ tabId, color: BADGE_TEXT });
      }
      await action.setBadgeText({ tabId, text });
    } catch {
      // The tab is gone.
    }
  }
}
