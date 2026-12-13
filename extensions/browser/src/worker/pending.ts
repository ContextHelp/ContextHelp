import { isValidMention } from '../hint';
import type { CaptureJobs } from '../jobs/registry';
import type { Capture, CaptureStore } from '../models/captures';
import type { Sitting, SittingStore } from '../models/sittings';
import { LimitReached } from '../services/contracts';
import type { CarryInput, PendingCapture, PendingService, PendingView } from '../services/pending';
import { isCapturable, normalizeUrl } from '../url/normalize';
import { profileOf, type CaptureSettings, type TabInfo } from './capture';
import type { ContentTabs } from './content';

export interface PendingWorkerDeps {
  captures: CaptureStore;
  sittings: SittingStore;
  jobs: Pick<CaptureJobs, 'submit'>;
  tabInfo: TabInfo;
  /**
   * The capture settings: the profile pending captures go into is the
   * worker's rule over them (`profileOf`: the session's pick on the server
   * in effect, else the options default; FR-22), never the caller's.
   */
  settings: () => Promise<Pick<CaptureSettings, 'profile' | 'defaultProfile'>>;
  /** Clears marks in a tab (× and Discard all). Absent: none are cleared. */
  content?: Pick<ContentTabs, 'unmark'>;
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
 * it again. After 24 h they are dropped, never sent. "Capture N" applies the
 * sitting's carry and the target profile to every pending capture once the
 * batch is counted, then queues them, each its own submit job.
 */
export class PendingWorker implements PendingService {
  constructor(private readonly deps: PendingWorkerDeps) {}

  /** The sitting a capture staged now from `url` in `tabId` joins; opened when there is none. */
  async sittingFor(url: string, tabId: number): Promise<string> {
    const { sittings } = this.deps;
    const page = normalizeUrl(url);
    await this.purge();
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
    return {
      sittingId: s.id,
      profile: await this.targetProfile(),
      carry: { hints: [...s.carry.hints], mentions: [...s.carry.mentions] },
      captures: captures.map(itemOf),
    };
  }

  async carry(sittingId: string, carry: CarryInput): Promise<void> {
    await this.deps.sittings.setCarry(sittingId, checkedCarry(carry));
  }

  async capture(sittingId: string): Promise<{ count: number }> {
    const { sittings, captures, jobs } = this.deps;
    const s = await sittings.get(sittingId);
    if (!s) throw new Error(`sitting: ${sittingId} not found`);
    const ids = (await this.pendingOf(sittingId)).map((c) => c.id);
    if (ids.length === 0) return { count: 0 };
    const profile = await this.targetProfile();
    const r = await jobs.submit(ids, {
      prepare: async (batch) => {
        await sittings.setProfile(sittingId, profile);
        for (const id of batch) {
          const c = await captures.get(id);
          if (!c) continue;
          await captures.retarget(id, {
            hints: union(c.hints, s.carry.hints),
            mentions: union(c.mentions, s.carry.mentions),
            profile,
          });
        }
      },
    });
    if (!r.ok) throw new LimitReached(r);
    // The sitting stays open: later gestures on this visit join it.
    return { count: ids.length };
  }

  async remove(sittingId: string, captureId: string): Promise<void> {
    if (!(await this.pendingOf(sittingId)).some((c) => c.id === captureId)) return;
    await this.deps.captures.discard(captureId);
    await this.unmark(sittingId, [captureId]);
  }

  async discardAll(sittingId: string): Promise<void> {
    const ids = (await this.pendingOf(sittingId)).map((c) => c.id);
    for (const id of ids) await this.deps.captures.discard(id);
    await this.unmark(sittingId, ids);
  }

  /** The target profile: the worker's rule over the capture settings, no caller's. */
  private async targetProfile(): Promise<string> {
    return profileOf(undefined, await this.deps.settings());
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
   * other page (their pending captures are kept 24 h from now).
   */
  async tabChanged(tabId: number): Promise<void> {
    let page: string | null = null;
    try {
      const { url } = await this.deps.tabInfo.get(tabId);
      page = isCapturable(url) ? normalizeUrl(url) : null;
    } catch {
      // The tab is gone.
    }
    await this.deps.sittings.leave(tabId, page);
  }

  private async pendingOf(sittingId: string): Promise<Capture[]> {
    return (await this.deps.captures.list()).filter((c) => c.state === 'pending' && c.sittingId === sittingId);
  }

  /**
   * Drop the pending captures of sittings that ended more than 24 h ago, and
   * those sittings; end an open sitting whose tab is gone.
   */
  private async purge(): Promise<void> {
    const { sittings, captures, tabInfo } = this.deps;
    for (const s of await sittings.expired()) {
      for (const c of await this.pendingOf(s.id)) await captures.discard(c.id);
      await sittings.delete(s.id);
    }
    for (const s of (await sittings.list()).filter((x: Sitting) => x.endedAt === undefined)) {
      await tabInfo.get(s.tabId).catch(() => sittings.end(s.id));
    }
  }
}
