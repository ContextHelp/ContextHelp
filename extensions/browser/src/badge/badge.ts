import type { Lookup } from '../services/contracts';
import { normalizeUrl } from '../url/normalize';
import { badgeView, NO_STATUS, queuedTotal, type BadgeStatus } from './state';

/** Quiet time per tab before its page is looked up. */
export const BADGE_DEBOUNCE_MS = 500;

/** The browser's toolbar action, the badge part. */
export interface BadgeAction {
  setBadgeText(details: { tabId?: number; text: string }): Promise<unknown> | unknown;
  setBadgeBackgroundColor(details: { tabId?: number; color: string }): Promise<unknown> | unknown;
  /** Chrome 110+, Firefox: absent elsewhere. */
  setBadgeTextColor?(details: { tabId?: number; color: string }): Promise<unknown> | unknown;
  /** The tooltip. */
  setTitle(details: { tabId?: number; title: string }): Promise<unknown> | unknown;
}

export interface BadgeTab {
  id?: number;
  url?: string;
  incognito?: boolean;
  active?: boolean;
}

export interface BadgeDeps {
  /** The worker's lookups: they apply every lookup rule and answer null when a page is not looked up. */
  lookups: { forUrl(url: string): Promise<Lookup | null>; active(): Promise<boolean> };
  /** Whether the runtime `tabs` grant is held (asked for when the user turns lookups on). */
  tabsGranted(): Promise<boolean>;
  /** Queued and failed captures, read from the capture store. */
  status(): Promise<BadgeStatus>;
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
 * The toolbar badge, one state at a time (see badgeView): an error or
 * captures queued show on every tab; otherwise a tab shows the number of
 * objects whose source is its page, or the grey dash while lookups are off.
 *
 * Every tab is painted in full (text, colours, tooltip), and the global
 * badge too, for tabs never painted. The page count runs when a tab
 * finishes loading or is activated, only while the `tabs` grant is held.
 * Updates of one tab within 500 ms make one lookup, and a tab has at most
 * one lookup in flight: updates arriving meanwhile run after it, latest
 * page only, and the older answer is dropped.
 */
export class BadgeController {
  private readonly tabs = new Map<number, TabState>();
  /** The latest page count per tab; absent: none. */
  private readonly counts = new Map<number, number>();
  private status: BadgeStatus = NO_STATUS;
  private lookupsOff = false;
  // Bumped by refresh(): answers in flight before it never land.
  private generation = 0;
  // Status repaints run one at a time, in order.
  private painting: Promise<unknown> = Promise.resolve();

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
    this.counts.delete(tabId);
  }

  /**
   * Lookups, server or profile changed: every count is cleared, answers in
   * flight are dropped, and while lookups are in effect the active tabs
   * are looked up again.
   */
  async refresh(): Promise<void> {
    this.generation++;
    this.counts.clear();
    const active = (await this.deps.lookups.active()) && (await this.deps.tabsGranted());
    this.lookupsOff = !active;
    await this.statusChanged();
    if (!active) return;
    for (const t of await this.deps.tabs.query({ active: true })) {
      if (t.id !== undefined && !t.incognito) this.schedule(t.id);
    }
  }

  /**
   * Worker start: the status and the dash painted, global badge first. A
   * tab keeps the count the browser still shows for it unless an error,
   * queued captures or the dash cover it; nothing is looked up.
   */
  async start(): Promise<void> {
    this.lookupsOff = !((await this.deps.lookups.active()) && (await this.deps.tabsGranted()));
    await this.statusChanged({ keepCounts: true });
  }

  /** A capture was queued, sent, settled, retried or discarded: every badge is painted again. */
  statusChanged({ keepCounts = false }: { keepCounts?: boolean } = {}): Promise<void> {
    const run = this.painting.then(async () => {
      try {
        this.status = await this.deps.status();
      } catch {
        // The capture store could not be read: keep the last status.
      }
      await this.paintAll(keepCounts);
    });
    this.painting = run.catch(() => undefined);
    return run;
  }

  /** A capture of `url` settled: the tabs showing that page are looked up again. */
  async pageChanged(url: string): Promise<void> {
    const page = normalized(url);
    if (!page) return;
    try {
      if (!(await this.deps.lookups.active())) return;
      for (const t of await this.deps.tabs.query({})) {
        if (t.id !== undefined && !t.incognito && t.url && normalized(t.url) === page) this.schedule(t.id, t.url);
      }
    } catch {
      // No tabs to read: the next visit counts again.
    }
  }

  /**
   * The global badge, then every tab. A tab whose count is not known (the
   * worker restarted) shows the status or the dash when there is one;
   * otherwise it is cleared, and the active one is looked up again (the
   * others are on activation). With `keepCounts`, such a tab is left as
   * the browser shows it.
   */
  private async paintAll(keepCounts: boolean): Promise<void> {
    await this.paint(undefined);
    const covered = this.status.error || queuedTotal(this.status) > 0 || this.lookupsOff;
    try {
      for (const t of await this.deps.tabs.query({})) {
        if (t.id === undefined) continue;
        if (covered || this.counts.has(t.id)) {
          await this.paint(t.id);
        } else if (!keepCounts) {
          await this.paint(t.id);
          if (t.active && !t.incognito) this.schedule(t.id);
        }
      }
    } catch {
      // No tabs to read: the global badge stands.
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
      this.counts.set(tabId, found?.total ?? 0);
      await this.paint(tabId);
    } catch {
      // A tab closed meanwhile, or a lookup that failed: no count to show.
    }
  }

  /** Paint `tabId` (undefined: the global badge) with the state it shows now. */
  private async paint(tabId: number | undefined): Promise<void> {
    const { action } = this.deps;
    const count = tabId === undefined ? 0 : (this.counts.get(tabId) ?? 0);
    const view = badgeView({ status: this.status, count, lookupsOff: this.lookupsOff });
    try {
      if (view.background !== undefined) {
        await action.setBadgeBackgroundColor({ tabId, color: view.background });
        if (view.color !== undefined) await action.setBadgeTextColor?.({ tabId, color: view.color });
      }
      await action.setBadgeText({ tabId, text: view.text });
      await action.setTitle({ tabId, title: view.title });
    } catch {
      // The tab is gone.
    }
  }
}

function normalized(url: string): string | null {
  try {
    return normalizeUrl(url);
  } catch {
    return null;
  }
}
