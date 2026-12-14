import { CaptureRefused } from '../models/outbound';
import { NotImplemented } from '../services/contracts';
import { isCapturable } from '../url/normalize';
import { GrantDenied, type TabAccess, type TabFacts } from './capture';

type Grant = { permissions?: string[]; origins?: string[] };

export interface TabAccessDeps {
  /** The tab's facts from the browser, never from its page. */
  tabs: { get(tabId: number): Promise<TabFacts> };
  /** The host match pattern of a URL on this build's browser; null for none. */
  pattern(url: string): string | null;
  /**
   * `chrome.permissions`, checked only: the worker never prompts (Firefox
   * drops the user action once a handler has awaited, and the worker's
   * gestures always have).
   */
  permissions: { contains(p: Grant): Promise<boolean> };
  /** The content-script registration (src/permissions/register.ts). */
  registration: { refresh(): Promise<void>; runsOn(url: string): Promise<boolean> };
}

/**
 * Makes a tab's content script answer: host access for the tab's site and
 * `scripting` must be held (FR-14, ADR-092 rule 12; the side panel asks
 * for both in one prompt, in its click handler, before the clip reaches
 * the worker); missing, the clip is refused with `GrantDenied`. Then the
 * registration re-runs, which registers the script for the site and
 * injects it into its open tabs (never on the server's origin). A private
 * window, a page that is not http(s), or one whose URL the browser
 * withholds is refused here before anything is checked. The caller
 * refuses again once the URL is readable.
 */
export class TabAccessWorker implements TabAccess {
  constructor(private readonly deps: TabAccessDeps) {}

  async ensure(tabId: number): Promise<void> {
    const { url, incognito } = await this.deps.tabs.get(tabId);
    if (incognito) throw new CaptureRefused('incognito');
    if (!isCapturable(url)) throw new CaptureRefused('scheme');
    const site = this.deps.pattern(url);
    if (site === null) throw new CaptureRefused('scheme');
    const grant = { permissions: ['scripting'], origins: [site] };
    if (!(await this.deps.permissions.contains(grant))) throw new GrantDenied();
    await this.deps.registration.refresh();
    // Granted, yet the script does not run there (the server's origin, or
    // the browser refused the registration): no capture.
    if (!(await this.deps.registration.runsOn(url))) throw new NotImplemented('capture: content script in tab');
  }
}
