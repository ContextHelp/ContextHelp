import type { PortLike } from '@exo/messaging';
import type { CapturePreviewRequest, CapturePreviewResponse } from '../api/types';
import { serverLabel, serverLabelUnchecked } from '../content/preview/label-text';
import type { PreviewRequest } from '../content/protocol';
import { originOf } from '../models/captures';
import { checkDomain } from '../models/outbound';
import { isLocalhost } from '../models/settings';
import { REPO_PIPELINE, repoRoot, routePipeline } from '../services/pipeline';
import { isHoldMessage } from '../services/preview';
import { capturableUrl, type CaptureSettings, type TabInfo } from './capture';
import type { ContentTabs } from './content';

/** The holder prefix of the side panel's holds; one per preview port. */
export const FORM_HOLDER = 'form';
/** The holder prefix of a pending page capture's hold, `capture:<id>`. */
export const CAPTURE_HOLDER = 'capture';

export interface IngestPreviewDeps {
  tabInfo: TabInfo;
  settings: () => Promise<CaptureSettings>;
  content: Pick<ContentTabs, 'preview'>;
  /** The server's dry run (S-17), `POST /api/v1/capture/preview`. */
  dryRun: (request: CapturePreviewRequest) => Promise<CapturePreviewResponse>;
  /**
   * The `include[]` of the pending page capture holding `tabId` on the page
   * at `url` (`PendingWorker.includeOf`); null when none does. Absent: no
   * preview offers include anyway.
   */
  includeOf?: (tabId: number, url: string) => Promise<string[] | null>;
}

/**
 * The ingest preview per tab (FR-23), driven by the worker. A holder (the
 * sidebar form, a pending capture) holds a tab while it would capture the
 * page; the preview is drawn on each hold, so a tab that moved to another
 * page gets it again, and taken off when the last holder releases (submit,
 * discard). A tab is previewed only where a page capture would be staged:
 * the refusals and domain lists of `CaptureWorker` apply first. The
 * pipeline is the one a page capture gets; one that fetches the page on
 * the server gets a label and no outline. Its label comes from a dry run
 * (S-17) only on a code host, to a server on this computer, with the URL
 * cut to the repository root, never for a credential-shaped URL, and at
 * most once per server and root while the worker lives (a failure is
 * kept too); otherwise the label is shown without a request. `url.repo`
 * on any other host shows nothing. Requests for one tab run in order, so a
 * release always lands after the hold before it. The content script gets
 * labels and selectors, never page content.
 *
 * The pending list holds a tab as `capture:<id>` when it stages a page
 * capture and releases it on submit or discard: `hold` and `release` are
 * its one call point. While a pending page capture holds the tab, a page
 * preview is `includable` and carries that capture's `include[]`: its
 * dropped blocks offer include anyway (FR-23). A capture letting go while
 * another holder stays draws the preview again, without it.
 */
export class IngestPreviews {
  private readonly holders = new Map<number, Set<string>>();
  private readonly queue = new Map<number, Promise<unknown>>();
  /** Dry-run labels by server origin and repository root; null = the dry run failed. */
  private readonly labels = new Map<string, Promise<string | null>>();

  constructor(private readonly deps: IngestPreviewDeps) {}

  /** `holder` holds `tabId`: draw the preview. True when one is shown. */
  hold(tabId: number, holder: string): Promise<boolean> {
    let set = this.holders.get(tabId);
    if (!set) this.holders.set(tabId, (set = new Set()));
    set.add(holder);
    return this.serially(tabId, async () => {
      // Released while waiting: the release after this takes it off.
      if (!this.holders.get(tabId)?.size) return false;
      const request = await this.requestFor(tabId);
      if (request === null) return false;
      return this.deps.content.preview(tabId, request);
    });
  }

  /**
   * `holder` lets go of `tabId`; the last one takes the preview off. A
   * pending capture letting go while another holder stays draws it again:
   * include anyway may no longer have a capture to add to.
   */
  release(tabId: number, holder: string): Promise<void> {
    const set = this.holders.get(tabId);
    if (!set?.delete(holder)) return Promise.resolve();
    if (set.size > 0) {
      if (!holder.startsWith(`${CAPTURE_HOLDER}:`)) return Promise.resolve();
      return this.serially(tabId, async () => {
        if (!this.holders.get(tabId)?.size) return;
        const request = await this.requestFor(tabId);
        if (request !== null) await this.deps.content.preview(tabId, request);
      });
    }
    this.holders.delete(tabId);
    return this.serially(tabId, async () => {
      await this.deps.content.preview(tabId, { show: 'none' });
    });
  }

  /** What to ask the tab to show; null for a page never captured or a dry run that failed. */
  private async requestFor(tabId: number): Promise<PreviewRequest | null> {
    let url: string;
    let pipeline: string | undefined;
    let serverUrl: string;
    try {
      const s = await this.deps.settings();
      serverUrl = s.serverUrl;
      url = capturableUrl(await this.deps.tabInfo.get(tabId), originOf(serverUrl));
      checkDomain(url, s.rules);
      // An unreadable default pipeline shows nothing: a capture would be refused.
      if (s.pipeline === null) return null;
      pipeline = s.pipeline || routePipeline(url);
    } catch {
      return null;
    }
    if (pipeline !== REPO_PIPELINE) {
      const include = (await this.deps.includeOf?.(tabId, url).catch(() => null)) ?? null;
      return {
        show: 'page',
        ...(pipeline ? { pipeline } : {}),
        ...(include !== null ? { includable: true, ...(include.length ? { include } : {}) } : {}),
      };
    }
    // The server fetches only code hosts; the options' default does not widen that.
    if (routePipeline(url) !== REPO_PIPELINE) return null;
    const root = repoRoot(url);
    if (root === null || !isLocalhost(serverUrl)) return { show: 'server', label: serverLabelUnchecked(pipeline) };
    const label = await this.dryRunLabel(originOf(serverUrl), root, pipeline);
    if (label !== null) return { show: 'server', label };
    // Nothing known to show; a preview from an earlier page comes off.
    await this.deps.content.preview(tabId, { show: 'none' });
    return null;
  }

  /** The dry run's label for `root`, asked once per server and root; null when it failed. */
  private dryRunLabel(origin: string, root: string, pipeline: string): Promise<string | null> {
    const key = `${origin} ${root}`;
    let label = this.labels.get(key);
    if (!label) {
      label = this.deps.dryRun({ url: root, pipeline }).then(serverLabel, () => null);
      this.labels.set(key, label);
    }
    return label;
  }

  /** Run `fn` after every earlier request for `tabId` settled. */
  private serially<T>(tabId: number, fn: () => Promise<T>): Promise<T> {
    const run = (this.queue.get(tabId) ?? Promise.resolve()).then(fn);
    const tail = run.catch(() => undefined);
    this.queue.set(tabId, tail);
    void tail.then(() => {
      if (this.queue.get(tabId) === tail) this.queue.delete(tabId);
    });
    return run;
  }
}

/**
 * The side panel's holds: each preview port (`PREVIEW_PORT`, accepted
 * from extension pages only) is its own holder, `form:<n>`. It holds and
 * releases the tabs it names; when it closes (the panel closed, with or
 * without its cleanup) every tab it still holds is released. Anything
 * else on the port is ignored.
 */
export function formHolds(previews: IngestPreviews): (port: PortLike) => void {
  let next = 0;
  return (port) => {
    const holder = `${FORM_HOLDER}:${++next}`;
    const tabs = new Set<number>();
    port.onMessage.addListener((m) => {
      if (!isHoldMessage(m)) return;
      if ('hold' in m) {
        tabs.add(m.hold);
        void previews.hold(m.hold, holder).catch(() => undefined);
      } else if (tabs.delete(m.release)) {
        void previews.release(m.release, holder).catch(() => undefined);
      }
    });
    port.onDisconnect.addListener(() => {
      for (const tabId of tabs) void previews.release(tabId, holder).catch(() => undefined);
      tabs.clear();
    });
  };
}
