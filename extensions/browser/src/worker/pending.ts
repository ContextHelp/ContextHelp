import { isValidMention } from '../hint';
import type { CaptureJobs } from '../jobs/registry';
import { originOf, type Capture, type CaptureStore } from '../models/captures';
import type { Sitting, SittingStore } from '../models/sittings';
import { LimitReached } from '../services/contracts';
import type { CarryInput, Confirmed, PendingCapture, PendingScope, PendingService, PendingView } from '../services/pending';
import type { Embedding } from '../assist/related';
import type { UnstageItemsDraft } from '../models/item-draft';
import { checkConfirmed, checkUnstageDraft } from './items';
import type { PageSender } from './page-staging';
import { isCapturable, normalizeUrl } from '../url/normalize';
import { REPO_PIPELINE } from '../services/pipeline';
import { stampedProfile, type CaptureSettings, type TabInfo } from './capture';
import type { ContentTabs } from './content';
import { CAPTURE_HOLDER, type IngestPreviews } from './preview';

export interface PendingWorkerDeps {
  captures: CaptureStore;
  sittings: SittingStore;
  jobs: Pick<CaptureJobs, 'submit'>;
  tabInfo: TabInfo;
  /**
   * The capture settings: the profile pending captures go into is the
   * worker's rule over them (`stampedProfile`: the session's pick on the server
   * in effect, else the options default; FR-22), never the caller's. It is
   * stamped only on captures bound to that server (`serverUrl`).
   */
  settings: () => Promise<Pick<CaptureSettings, 'profile' | 'serverUrl'>>;
  /**
   * Clears marks in a tab (× and Discard all) and reaches its item picker
   * (the Scope block). Absent: none are cleared, no picker is asked.
   */
  content?: Pick<ContentTabs, 'unmark'> & Partial<Pick<ContentTabs, 'items'>>;
  /**
   * The ingest preview (FR-23): a pending page capture holds its tab's
   * preview while it waits. Absent: no preview is held.
   */
  previews?: Pick<IngestPreviews, 'hold' | 'release'>;
  /**
   * The embedder kind the worker knows for a server origin
   * (`EmbeddingKinds.get`), shown with the question before more than 50
   * items. Absent or undefined: not known.
   */
  embedding?: (origin: string) => Embedding | undefined;
}

/** The sidebar's yes to more than 50 items at once, checked: absent or a boolean. */
function checkedYes(opts: unknown): boolean {
  if (opts === undefined) return false;
  if (typeof opts !== 'object' || opts === null) throw new TypeError('pending: invalid confirmation');
  const v = (opts as { confirmed?: unknown }).confirmed;
  if (v !== undefined && typeof v !== 'boolean') throw new TypeError('pending: invalid confirmation');
  return v === true;
}

/** Why "all on this page" did nothing: the page's picker is gone or did not answer. */
export const ITEMS_NO_ANSWER = 'The page did not answer. Pick an item on the page again, then try again.';

/** Where a pending page capture holds the preview: its tab, on its page. */
interface Hold {
  tabId: number;
  page: string;
}

const union = (a: readonly string[], b: readonly string[]): string[] => [...new Set([...a, ...b])];

function checkedCarry(v: unknown): CarryInput {
  const c = v as Partial<CarryInput> | null;
  const list = (x: unknown): x is string[] => Array.isArray(x) && x.every((s) => typeof s === 'string');
  if (typeof c !== 'object' || c === null || !list(c.hints) || !list(c.mentions)) throw new TypeError('capture: invalid carry');
  for (const m of c.mentions) if (!isValidMention(m)) throw new Error('capture: invalid mention');
  return { hints: [...c.hints], mentions: [...c.mentions] };
}

const itemOf = (c: Capture): PendingCapture => ({
  id: c.id,
  kind: c.kind,
  title: c.title,
  ...(c.anchor?.exact ? { quote: c.anchor.exact } : {}),
  ...(c.stance ? { stance: c.stance } : {}),
  ...(c.note ? { note: c.note } : {}),
});

/**
 * Sittings and their pending captures (FR-20), in the worker. A sitting is
 * one visit of a page: the first capture staged there opens it, every later
 * one joins it. When its tab leaves the page (or closes) the sitting ends;
 * its pending captures are kept 24 h and a capture staged on return joins
 * it again. They are deleted 24 h after the visit ends, never sent, whether
 * or not the page is visited again: `purge` checks when the worker starts
 * and every 15 minutes (`SWEEP_MINUTES`, jobs/pending-sweep.ts), and also
 * before every stage and when the sidebar reads a page. "Capture N" applies the
 * sitting's carry to every pending capture once the batch is counted, and the
 * target profile to those bound to the server in effect, then queues them,
 * each its own submit job. A capture bound to another server keeps the
 * profile stamped for that server when it was staged; the submit holds it.
 */
export class PendingWorker implements PendingService {
  /** The preview holds of pending page captures, by capture id; as long-lived as the previews themselves. */
  private readonly holds = new Map<string, Hold>();
  /** The sweep in progress, if any: one at a time. */
  private sweeping: Promise<void> = Promise.resolve();

  constructor(private readonly deps: PendingWorkerDeps) {}

  /**
   * A stage wrote `capture` from `tabId`: a pending page capture in a
   * sitting holds the tab's ingest preview as `capture:<id>` until it is
   * removed, discarded or captured, or the tab leaves its page.
   */
  staged(capture: Capture, tabId: number): void {
    const { previews } = this.deps;
    if (!previews || capture.kind !== 'page' || capture.state !== 'pending' || !capture.sittingId) return;
    if (!isCapturable(capture.url)) return;
    this.holds.set(capture.id, { tabId, page: normalizeUrl(capture.url) });
    void previews.hold(tabId, `${CAPTURE_HOLDER}:${capture.id}`).catch(() => undefined);
  }

  /**
   * The pending page capture holding `tabId`'s ingest preview on the page
   * at `url`: the latest staged there, the one include anyway adds to
   * (FR-23). Undefined when none holds it (none staged, or it was removed,
   * discarded, captured, or the tab left the page).
   */
  heldPage(tabId: number, url: string): string | undefined {
    if (!isCapturable(url)) return undefined;
    const page = normalizeUrl(url);
    let held: string | undefined;
    for (const [id, h] of this.holds) if (h.tabId === tabId && h.page === page) held = id;
    return held;
  }

  /**
   * What the preview on `tabId` at `url` can include anyway: the `include[]`
   * of the pending page capture holding it (`heldPage`), or null when no
   * capture with a body holds it (the page's blocks offer no include).
   */
  async includeOf(tabId: number, url: string): Promise<string[] | null> {
    const id = this.heldPage(tabId, url);
    const c = id === undefined ? null : await this.deps.captures.get(id);
    if (!c || c.state !== 'pending' || c.kind !== 'page' || c.pipeline === REPO_PIPELINE) return null;
    return [...(c.include ?? [])];
  }

  /** The sitting a capture staged now from `url` in `tabId` joins; opened when there is none. */
  async sittingFor(url: string, tabId: number): Promise<string> {
    const { sittings } = this.deps;
    const page = normalizeUrl(url);
    const s = await sittings.latest(page);
    if (s && s.endedAt === undefined) {
      return (s.tabId === tabId ? s : await sittings.resume(s.id, tabId)).id;
    }
    if (s && (await this.pendingOf(s.id)).length > 0) return (await sittings.resume(s.id, tabId)).id;
    return (await sittings.create(page, tabId, await this.targetProfile())).id;
  }

  async forTab(tabId: number): Promise<PendingView | null> {
    const facts = await this.deps.tabInfo.get(tabId);
    if (facts.incognito || !isCapturable(facts.url)) return null;
    await this.purge();
    const s = await this.deps.sittings.latest(normalizeUrl(facts.url));
    if (!s) return null;
    const captures = await this.pendingOf(s.id);
    if (captures.length === 0) return null;
    const scope = await this.scopeOf(s, tabId, captures);
    const settings = await this.deps.settings();
    return {
      sittingId: s.id,
      profile: stampedProfile(settings),
      embedding: this.deps.embedding?.(originOf(settings.serverUrl)) ?? null,
      carry: { hints: [...s.carry.hints], mentions: [...s.carry.mentions] },
      captures: captures.map(itemOf),
      ...(scope ? { scope } : {}),
    };
  }

  /** The Scope block: pending items, and the candidates the picker in the sitting's tab reports. */
  private async scopeOf(s: Sitting, tabId: number, captures: Capture[]): Promise<PendingScope | null> {
    const selected = captures.filter((c) => c.kind === 'item').length;
    if (selected === 0) return null;
    const { content } = this.deps;
    const open = s.endedAt === undefined && s.tabId === tabId;
    const counts = open && content?.items ? await content.items(tabId, 'scope') : null;
    return counts ? { selected, onPage: Math.max(counts.onPage, selected) } : { selected };
  }

  async selectAllItems(sittingId: string, opts?: Confirmed): Promise<void> {
    const confirmed = checkedYes(opts);
    const s = await this.deps.sittings.get(sittingId);
    const items = this.deps.content?.items;
    if (!s || s.endedAt !== undefined || !items || (await this.pageIn(s.tabId)) !== s.urlNormalized) {
      throw new Error(ITEMS_NO_ANSWER);
    }
    if (!(await items(s.tabId, 'all', confirmed ? { confirmed } : undefined))) throw new Error(ITEMS_NO_ANSWER);
  }

  /**
   * The item picker toggled items off: drop the named captures that are
   * pending items of the open sitting of the sender's tab on the sender's
   * page; any other id is skipped. Marks are the page's own: it already
   * dropped its outline. Nothing is sent.
   */
  async unstage(from: PageSender, draft: UnstageItemsDraft): Promise<{ removed: number }> {
    const { captureIds } = checkUnstageDraft(draft);
    const s = await this.deps.sittings.latest(normalizeUrl(from.url));
    if (!s || s.endedAt !== undefined || s.tabId !== from.tabId) return { removed: 0 };
    const mine = new Set((await this.pendingOf(s.id)).filter((c) => c.kind === 'item').map((c) => c.id));
    let removed = 0;
    for (const id of new Set(captureIds)) {
      if (!mine.has(id)) continue;
      await this.deps.captures.discard(id);
      this.letGo([id]);
      removed++;
    }
    return { removed };
  }

  async carry(sittingId: string, carry: CarryInput): Promise<void> {
    await this.deps.sittings.setCarry(sittingId, checkedCarry(carry));
  }

  async capture(sittingId: string, opts?: Confirmed): Promise<{ count: number }> {
    const confirmed = checkedYes(opts);
    const { sittings, captures, jobs } = this.deps;
    const s = await sittings.get(sittingId);
    if (!s) throw new Error(`sitting: ${sittingId} not found`);
    const batch = await this.pendingOf(sittingId);
    const ids = batch.map((c) => c.id);
    if (ids.length === 0) return { count: 0 };
    // Spend bound (NFR-8): each item is its own ingest run; refused before anything is counted.
    checkConfirmed(batch.filter((c) => c.kind === 'item').length, confirmed);
    const settings = await this.deps.settings();
    const profile = stampedProfile(settings);
    const origin = originOf(settings.serverUrl);
    const r = await jobs.submit(ids, {
      prepare: async (batch) => {
        await sittings.setProfile(sittingId, profile);
        for (const id of batch) {
          const c = await captures.get(id);
          if (!c) continue;
          await captures.retarget(id, {
            hints: union(c.hints, s.carry.hints),
            mentions: union(c.mentions, s.carry.mentions),
            // Another server's capture: its own stamp stays, never this server's pick.
            profile: c.serverOrigin === origin ? profile : (c.profile ?? ''),
          });
        }
      },
    });
    if (!r.ok) throw new LimitReached(r);
    this.letGo(ids);
    // The sitting stays open: later gestures on this visit join it.
    return { count: ids.length };
  }

  async remove(sittingId: string, captureId: string): Promise<void> {
    if (!(await this.pendingOf(sittingId)).some((c) => c.id === captureId)) return;
    await this.deps.captures.discard(captureId);
    this.letGo([captureId]);
    await this.unmark(sittingId, [captureId]);
  }

  async discardAll(sittingId: string): Promise<void> {
    const ids = (await this.pendingOf(sittingId)).map((c) => c.id);
    for (const id of ids) await this.deps.captures.discard(id);
    this.letGo(ids);
    await this.unmark(sittingId, ids);
  }

  /** Release the preview holds of `ids`; ids that hold nothing are skipped. */
  private letGo(ids: Iterable<string>): void {
    const { previews } = this.deps;
    for (const id of ids) {
      const hold = this.holds.get(id);
      if (!hold || !previews) continue;
      this.holds.delete(id);
      void previews.release(hold.tabId, `${CAPTURE_HOLDER}:${id}`).catch(() => undefined);
    }
  }

  /**
   * The target profile: the worker's rule over the capture settings, no
   * caller's; `SettingsUnavailable` while it cannot be known.
   */
  private async targetProfile(): Promise<string> {
    return stampedProfile(await this.deps.settings());
  }

  /**
   * Clear the marks of `ids` in the sitting's tab while it still shows the
   * sitting's page (an ended sitting's page is gone, and its marks with it).
   * Best effort: a tab with no content script any more clears nothing.
   */
  private async unmark(sittingId: string, ids: string[]): Promise<void> {
    const { content, sittings } = this.deps;
    if (!content || ids.length === 0) return;
    const s = await sittings.get(sittingId);
    if (!s || s.endedAt !== undefined) return;
    await content.unmark(s.tabId, ids).catch(() => 0);
  }

  /**
   * The page in `tabId` changed or the tab closed: end its sittings on any
   * other page (their pending captures are kept 24 h from now) and release
   * the preview holds of captures of any other page there.
   */
  async tabChanged(tabId: number): Promise<void> {
    const page = await this.pageIn(tabId);
    const left = [...this.holds].filter(([, h]) => h.tabId === tabId && h.page !== page).map(([id]) => id);
    this.letGo(left);
    await this.deps.sittings.leave(tabId, page);
  }

  private async pendingOf(sittingId: string): Promise<Capture[]> {
    return (await this.deps.captures.list()).filter((c) => c.state === 'pending' && c.sittingId === sittingId);
  }

  /** The page `tabId` shows now; null when withheld, not capturable or the tab is gone. */
  private async pageIn(tabId: number): Promise<string | null> {
    try {
      const { url } = await this.deps.tabInfo.get(tabId);
      return isCapturable(url) ? normalizeUrl(url) : null;
    } catch {
      return null; // The tab is gone.
    }
  }

  /**
   * The sweep: end every open sitting whose tab is gone or shows another
   * page now (a change the worker missed while it was not running); delete
   * the pending captures (records and payloads) of sittings that ended more
   * than 24 h ago, and those sittings; delete every ended sitting with no
   * pending capture left. One sweep at a time: a call during one runs after it.
   */
  purge(): Promise<void> {
    const run = this.sweeping.then(
      () => this.sweep(),
      () => this.sweep(),
    );
    this.sweeping = run.catch(() => undefined);
    return run;
  }

  private async sweep(): Promise<void> {
    const { sittings, captures } = this.deps;
    for (const s of (await sittings.list()).filter((x: Sitting) => x.endedAt === undefined)) {
      if ((await this.pageIn(s.tabId)) !== s.urlNormalized) await sittings.end(s.id);
    }
    for (const s of await sittings.expired()) {
      const dropped = (await this.pendingOf(s.id)).map((c) => c.id);
      for (const id of dropped) await captures.discard(id);
      this.letGo(dropped);
      await sittings.delete(s.id);
    }
    const waiting = new Set((await captures.list()).filter((c) => c.state === 'pending').map((c) => c.sittingId));
    for (const s of await sittings.list()) {
      if (s.endedAt !== undefined && !waiting.has(s.id)) await sittings.delete(s.id);
    }
  }
}
