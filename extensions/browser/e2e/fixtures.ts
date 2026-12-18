/**
 * Fixtures for the scenarios that run the extension against the real
 * server: `server` (dpkms behind the counting proxy, see dpkms.ts) and
 * `site` (a local page to visit and capture), plus the helpers that drive
 * the extension the way a user does.
 */
import http from 'node:http';
import type net from 'node:net';
import { test as base, expect, type ExtensionFixture } from '@exo/e2e';
import type { Page } from '@playwright/test';
import { E2E_PROFILE, E2E_TOKEN, apiGet, startServer, type Server } from './dpkms';
import { pickServerChoice, savePage, settingsPage, settingsRoot } from './settings';

/**
 * Test timeout for a granted scenario: dpkms starts, then the browser
 * launches twice (grant phase, test phase) before the test body runs.
 */
export const GRANTED_TIMEOUT_MS = 90_000;

/** The optional API permissions a scenario may be granted up front. */
export type OptionalPermission = 'tabs' | 'scripting';

/**
 * Host grant for the server: its origin as a Chrome match pattern (the
 * port kept), the same pattern the options page asks for on Save. Narrower
 * than the declared optional `<all_urls>`.
 */
export function serverGrant(server: Server): string {
  return `${new URL(server.url).origin}/*`;
}

/**
 * `exoGrants` for a scenario, for `test.use`: the server's host grant plus
 * the named optional permissions, nothing else. Headless Chromium never
 * settles a chrome.permissions.request for a fresh grant, so the options
 * page could not save; @exo/e2e grants these before launch (from the build's
 * optional set only; anything undeclared fails the launch), and the page's
 * own requests then resolve true with no prompt. Settings are still saved
 * through the options page, as a user does.
 */
export function grants(...permissions: OptionalPermission[]) {
  return async ({ server }: { server: Server }, use: (values: string[]) => Promise<void>) => {
    await use([...permissions, serverGrant(server)]);
  };
}

/**
 * Host grant for the test site: its origin as a match pattern (the port
 * kept). The first clip of a site asks for this and `scripting` together.
 */
export function siteGrant(site: Site): string {
  return `${new URL(site.article).origin}/*`;
}

/**
 * `exoGrants` for a page capture: `grants(...)` plus the test site's host,
 * the grants a user gives on the way (the server's host on Save, `tabs`
 * for lookups, `scripting` and the site on the first clip).
 */
export function captureGrants(...permissions: OptionalPermission[]) {
  return async ({ server, site }: { server: Server; site: Site }, use: (values: string[]) => Promise<void>) => {
    await use([...permissions, serverGrant(server), siteGrant(site)]);
  };
}

export const ARTICLE_TITLE = 'An article about apples';

export interface Site {
  /** http://127.0.0.1:<port>/article */
  readonly article: string;
  /** http://127.0.0.1:<port>/other: a second page, to navigate away to. */
  readonly other: string;
}

const PAGES: Record<string, string> = {
  '/article': `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>${ARTICLE_TITLE}</title></head>
<body><article><h1>${ARTICLE_TITLE}</h1>
<p>Apples grow on trees. This page exists so the extension has something to capture.</p>
<p>A second paragraph, so readability finds an article body worth keeping.</p></article></body></html>`,
  '/other': `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Other page</title></head>
<body><p>Somewhere else.</p></body></html>`,
};

/**
 * Serve `pages` (path to HTML) on 127.0.0.1, on `port` or one the OS
 * picks; `site` names /article and /other on it, under `host` (a name the
 * browser resolves to 127.0.0.1, such as localhost).
 */
export async function startSite({
  pages = PAGES,
  port = 0,
  host = '127.0.0.1',
}: { pages?: Record<string, string>; port?: number; host?: string } = {}): Promise<{ site: Site; close: () => Promise<void> }> {
  const srv = http.createServer((req, res) => {
    const body = pages[new URL(req.url ?? '/', 'http://site').pathname];
    res.writeHead(body ? 200 : 404, { 'Content-Type': 'text/html; charset=utf-8' });
    res.end(body ?? 'not found');
  });
  await new Promise<void>((resolve, reject) => {
    srv.once('error', reject);
    srv.listen(port, '127.0.0.1', resolve);
  });
  const origin = `http://${host}:${(srv.address() as net.AddressInfo).port}`;
  return {
    site: { article: `${origin}/article`, other: `${origin}/other` },
    // The browser keeps its connections alive; close would wait on them.
    close: () =>
      new Promise<void>((resolve) => {
        srv.close(() => resolve());
        srv.closeAllConnections();
      }),
  };
}

/** Set once this worker has logged the set-up time of its first test. */
let firstSetUpLogged = false;

export const test = base.extend<{ server: Server; site: Site; setUpStart: number }>({
  // When this test's fixtures started setting up (auto, so first).
  // eslint-disable-next-line no-empty-pattern
  setUpStart: [async ({}, use) => use(Date.now()), { auto: true }],
  // The time to the launched extension (dpkms, site and browser launches
  // included) is a `set-up` annotation on every test, and is printed for
  // the first test of each worker: the one a cold machine would slow.
  extension: async ({ extension, setUpStart }, use, testInfo) => {
    const ms = Date.now() - setUpStart;
    testInfo.annotations.push({ type: 'set-up', description: `${ms} ms` });
    if (!firstSetUpLogged) {
      firstSetUpLogged = true;
      process.stdout.write(`e2e: worker ${testInfo.parallelIndex} first test set up in ${(ms / 1000).toFixed(1)} s (${testInfo.titlePath.join(' › ')})\n`);
    }
    await use(extension);
  },
  // eslint-disable-next-line no-empty-pattern
  server: async ({}, use) => {
    const server = await startServer();
    try {
      await use(server);
    } finally {
      await server.stop();
    }
  },
  // eslint-disable-next-line no-empty-pattern
  site: async ({}, use) => {
    const { site, close } = await startSite();
    try {
      await use(site);
    } finally {
      await close();
    }
  },
});

export { expect };

/**
 * Save the settings on the options page, as a user does: on Servers the
 * server URL (the proxy) and API token; on Defaults the profile
 * (`profile`, E2E_PROFILE unless given); on Privacy the lookups switch.
 */
export async function configure(
  extension: ExtensionFixture,
  server: Server,
  {
    token = E2E_TOKEN,
    lookups = true,
    profile = E2E_PROFILE,
  }: { token?: string; lookups?: boolean; profile?: string } = {},
): Promise<void> {
  const options = await extension.openOptions();
  await settingsPage(options, 'Servers');
  await options.getByLabel('Server URL').fill(server.url);
  await options.getByLabel('API token').fill(token);
  await savePage(options); // asks for the server's host grant
  await settingsRoot(options);
  await settingsPage(options, 'Defaults');
  await pickServerChoice(options, 'Profile', profile);
  await savePage(options);
  if (lookups) {
    await settingsRoot(options);
    await settingsPage(options, 'Privacy');
    const lookupsSwitch = options.getByRole('switch', { name: 'Look up the page you are on' });
    await lookupsSwitch.click(); // asks for the tabs grant
    await expect(lookupsSwitch).toBeChecked();
    await savePage(options);
  }
  await options.close();
}

/**
 * Open the side panel document next to `page` and make `page` the active
 * tab again, so the panel's "current page" is `page`. The fixture has no
 * side panel opener yet; the panel is an ordinary extension page.
 */
export async function openPanel(extension: ExtensionFixture, page: Page): Promise<Page> {
  const panel = await extension.context.newPage();
  await panel.goto(extension.getURL('sidepanel.html'));
  await page.bringToFront();
  return panel;
}

/** Capture `page` from the panel's Page tab; resolves once the panel says it is captured. */
export async function clipPage(panel: Page): Promise<void> {
  await panel.getByRole('tab', { name: 'Page' }).click();
  await expect(panel.getByRole('region', { name: 'Current page' })).toContainText(ARTICLE_TITLE);
  await panel.getByRole('button', { name: 'Capture page' }).click();
  await expect(panel.getByRole('status').filter({ hasText: 'Captured.' })).toBeVisible();
}

interface SearchResponse {
  data: Array<{ id: string; source?: string; profile_id?: string }> | null;
  total: number;
}

/** Objects whose source is `url`, asked of dpkms directly (not counted by the proxy). */
export function searchBySource(server: Server, url: string): Promise<SearchResponse> {
  return apiGet<SearchResponse>(server, `/api/v1/search?q=${encodeURIComponent(`source=="${url}"`)}`);
}

/**
 * Put a captured page into dpkms over its API (not through the extension)
 * and wait for its job; resolves with the object id.
 */
export async function seedCapture(server: Server, url: string): Promise<string> {
  const res = await fetch(`${server.dpkms.url}/api/v1/capture/page`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${E2E_TOKEN}`, 'Content-Type': 'application/json' },
    body: JSON.stringify({ url, title: ARTICLE_TITLE, content: `# ${ARTICLE_TITLE}\n\nApples grow on trees.`, profile: E2E_PROFILE }),
  });
  expect(res.status).toBe(202);
  const { job_id } = (await res.json()) as { job_id: string };
  let resultId = '';
  await expect
    .poll(async () => {
      const job = await apiGet<{ status: string; result_id: string }>(server, `/api/v1/jobs/${job_id}`);
      resultId = job.result_id;
      return job.status;
    })
    .toBe('completed');
  return resultId;
}

/** The worker APIs the assertions below call; there is no @types/chrome in this project. */
declare const chrome: {
  tabs: { query(q: { url: string }): Promise<Array<{ id?: number }>> };
  action: {
    getBadgeText(d: { tabId: number }): Promise<string>;
    getBadgeBackgroundColor(d: { tabId: number }): Promise<[number, number, number, number]>;
    getTitle(d: { tabId: number }): Promise<string>;
  };
  scripting: { getRegisteredContentScripts(): Promise<Array<{ id: string; matches?: string[]; excludeMatches?: string[] }>> };
};

/** The worker's registered content scripts (an assertion, not seeding). */
export function registeredContentScripts(
  extension: ExtensionFixture,
): Promise<Array<{ id: string; matches?: string[]; excludeMatches?: string[] }>> {
  return extension.evaluate(() => chrome.scripting.getRegisteredContentScripts());
}

/** The action badge text on the tab showing `url`, read in the worker (an assertion, not seeding). */
export function badgeText(extension: ExtensionFixture, url: string): Promise<string> {
  return extension.evaluate(async (u: string) => {
    const [tab] = await chrome.tabs.query({ url: u });
    if (tab?.id === undefined) return '';
    return chrome.action.getBadgeText({ tabId: tab.id });
  }, url);
}

/** The toolbar badge on the tab showing `url`: text, fill as #rrggbb, tooltip; read in the worker. */
export function badgeState(
  extension: ExtensionFixture,
  url: string,
): Promise<{ text: string; background: string; title: string } | null> {
  return extension.evaluate(async (u: string) => {
    const [tab] = await chrome.tabs.query({ url: u });
    if (tab?.id === undefined) return null;
    const tabId = tab.id;
    const [r, g, b] = await chrome.action.getBadgeBackgroundColor({ tabId });
    const hex = (n: number) => n.toString(16).padStart(2, '0');
    return {
      text: await chrome.action.getBadgeText({ tabId }),
      background: `#${hex(r)}${hex(g)}${hex(b)}`,
      title: await chrome.action.getTitle({ tabId }),
    };
  }, url);
}

