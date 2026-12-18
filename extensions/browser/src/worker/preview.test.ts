/** @jest-environment node */
/**
 * The ingest preview, as the worker drives it: shown on a tab while the
 * form or a pending capture holds it, taken off when the last holder lets
 * go (submit, discard). A server-fetched page gets the dry run
 * first and a label without outline. The content script gets labels and
 * selectors only, never page content.
 */
import type { CapturePreviewRequest, CapturePreviewResponse } from '../api/types';
import { serverLabel, serverLabelUnchecked } from '../content/preview/label-text';
import type { PreviewRequest } from '../content/protocol';
import { CaptureOff } from '../models/outbound';
import type { CaptureSettings, TabFacts } from './capture';
import { createPreviewHolds } from '../data/preview-holds';
import { PREVIEW_PORT } from '../services/preview';
import { FORM_HOLDER, IngestPreviews, formHolds } from './preview';
import { portPair, type FakePortEnd } from './testing/port-pair';

const SERVER = 'https://ctxt.example.test';
/** A server on this computer: the only kind the dry run goes to. */
const LOCAL = 'http://127.0.0.1:8484';
const ARTICLE = 'https://news.example.com/post';
const REPO = 'https://github.com/octo-labs/splitbrain';
const PANEL = { id: 'ext', url: 'chrome-extension://ext/sidepanel.html' };

const DRY_RUN: CapturePreviewResponse = {
  pipeline: 'url.repo',
  strategy: 'github_repo_fetcher',
  fetched: { source: REPO, title: 'octo-labs/splitbrain', steps: ['github_repo_fetcher'], metadata: { readme: 'planted' } },
  word_estimate: 312,
};

function world({
  tab = { url: ARTICLE, incognito: false } as TabFacts,
  settings = {} as Partial<CaptureSettings>,
  dryRun = async (_: CapturePreviewRequest): Promise<CapturePreviewResponse> => DRY_RUN,
  shown = true,
  includeOf = undefined as ((tabId: number, url: string) => Promise<string[] | null>) | undefined,
} = {}) {
  const sent: Array<{ tabId: number; request: PreviewRequest }> = [];
  const dryRuns: CapturePreviewRequest[] = [];
  const tabs = new Map<number, TabFacts>([[4, tab]]);
  const previews = new IngestPreviews({
    tabInfo: { get: async (id) => tabs.get(id) ?? { incognito: false } },
    settings: async () => ({
      serverUrl: SERVER,
      profile: '',
      pipeline: '',
      rules: { domainAllow: [], domainDeny: [], redactPreset: 'default' as const, redactCustom: [] },
      ...settings,
    }),
    content: {
      preview: async (tabId, request) => {
        sent.push({ tabId, request });
        return request.show === 'none' ? false : shown;
      },
    },
    dryRun: async (req) => {
      dryRuns.push(req);
      return dryRun(req);
    },
    ...(includeOf ? { includeOf } : {}),
  });
  return { previews, sent, dryRuns, tabs };
}

/** Every key a preview request may carry: labels and selectors, no page content. */
const ALLOWED = new Set(['show', 'pipeline', 'include', 'includable', 'label']);

describe('shown while held', () => {
  it('a page the extension extracts: the content script draws it from the page itself', async () => {
    const w = world();
    await expect(w.previews.hold(4, FORM_HOLDER)).resolves.toBe(true);
    expect(w.sent).toStrictEqual([{ tabId: 4, request: { show: 'page' } }]);
    expect(w.dryRuns).toEqual([]);
  });

  it('the pipeline named in options is the one on the label', async () => {
    const w = world({ settings: { pipeline: 'text.long' } });
    await w.previews.hold(4, FORM_HOLDER);
    expect(w.sent).toStrictEqual([{ tabId: 4, request: { show: 'page', pipeline: 'text.long' } }]);
  });

  it('a server-fetched URL: the dry run first, URL and pipeline only; then the dry-run label and no outline', async () => {
    const w = world({ tab: { url: REPO, incognito: false }, settings: { serverUrl: LOCAL } });
    await expect(w.previews.hold(4, FORM_HOLDER)).resolves.toBe(true);
    expect(w.dryRuns).toStrictEqual([{ url: REPO, pipeline: 'url.repo' }]);
    expect(w.sent).toStrictEqual([{ tabId: 4, request: { show: 'server', label: serverLabel(DRY_RUN) } }]);
    expect(w.sent[0].request).not.toHaveProperty('pipeline');
  });

  it('a default pipeline that cannot be read shows nothing and asks no dry run', async () => {
    const w = world({ tab: { url: REPO, incognito: false }, settings: { serverUrl: LOCAL, pipeline: null } });
    await expect(w.previews.hold(4, FORM_HOLDER)).resolves.toBe(false);
    expect(w.dryRuns).toEqual([]);
    expect(w.sent).toEqual([]);
  });

  it('a failed dry run shows nothing', async () => {
    const w = world({
      tab: { url: REPO, incognito: false },
      settings: { serverUrl: LOCAL },
      dryRun: async () => {
        throw new Error('fetch refused');
      },
    });
    await expect(w.previews.hold(4, FORM_HOLDER)).resolves.toBe(false);
    expect(w.sent).toStrictEqual([{ tabId: 4, request: { show: 'none' } }]);
  });

  it.each<[string, TabFacts, Partial<CaptureSettings>]>([
    ['incognito', { url: ARTICLE, incognito: true }, {}],
    ['not http(s)', { url: 'chrome://settings', incognito: false }, {}],
    ['URL withheld', { incognito: false }, {}],
    ['the configured server', { url: `${SERVER}/objects`, incognito: false }, {}],
    ['refused by the domain lists', { url: ARTICLE, incognito: false }, {
      rules: { domainAllow: [], domainDeny: ['news.example.com'], redactPreset: 'default' as const, redactCustom: [] },
    }],
  ])('a page never captured (%s): no preview, no dry run, the tab is not asked', async (_, tab, settings) => {
    const w = world({ tab, settings });
    await expect(w.previews.hold(4, FORM_HOLDER)).resolves.toBe(false);
    expect(w.sent).toEqual([]);
    expect(w.dryRuns).toEqual([]);
  });

  it('a server-fetched URL on a refused domain is not dry-run', async () => {
    const w = world({
      tab: { url: REPO, incognito: false },
      settings: { rules: { domainAllow: [], domainDeny: ['github.com'], redactPreset: 'default' as const, redactCustom: [] } },
    });
    await expect(w.previews.hold(4, FORM_HOLDER)).resolves.toBe(false);
    expect(w.dryRuns).toEqual([]);
  });

  it('no content script in the tab: not shown', async () => {
    const w = world({ shown: false });
    await expect(w.previews.hold(4, FORM_HOLDER)).resolves.toBe(false);
  });

  it('every request carries labels and selectors only', async () => {
    const w = world({ settings: { serverUrl: LOCAL } });
    await w.previews.hold(4, FORM_HOLDER);
    w.tabs.set(4, { url: REPO, incognito: false });
    await w.previews.hold(4, 'capture:c1');
    await w.previews.release(4, FORM_HOLDER);
    await w.previews.release(4, 'capture:c1');
    for (const { request } of w.sent) {
      for (const k of Object.keys(request)) expect(ALLOWED.has(k)).toBe(true);
    }
    const server = w.sent.find((s) => s.request.show === 'server')!.request as { label: string };
    expect(server.label).not.toContain('planted');
  });
});

describe('the dry run: URL only, to a local server, once per repository', () => {
  const repoTab = (url: string): TabFacts => ({ url, incognito: false });

  it('a server not on this computer: no dry run; the label is shown without one', async () => {
    const w = world({ tab: repoTab(REPO) });
    await expect(w.previews.hold(4, FORM_HOLDER)).resolves.toBe(true);
    expect(w.dryRuns).toEqual([]);
    expect(w.sent).toStrictEqual([{ tabId: 4, request: { show: 'server', label: serverLabelUnchecked('url.repo') } }]);
  });

  it.each(['http://localhost:8484', 'http://127.0.0.1:8484', 'http://[::1]:8484'])('a server on this computer (%s) gets the dry run', async (serverUrl) => {
    const w = world({ tab: repoTab(REPO), settings: { serverUrl } });
    await w.previews.hold(4, FORM_HOLDER);
    expect(w.dryRuns).toStrictEqual([{ url: REPO, pipeline: 'url.repo' }]);
  });

  it("url.repo as the options' default on a host that is not a code host: no dry run, no preview", async () => {
    const w = world({ tab: repoTab('https://intranet.example.com/wiki/page'), settings: { serverUrl: LOCAL, pipeline: 'url.repo' } });
    await expect(w.previews.hold(4, FORM_HOLDER)).resolves.toBe(false);
    expect(w.dryRuns).toEqual([]);
    expect(w.sent).toEqual([]);
  });

  it.each([
    ['a GitLab URL with ?private_token=', 'https://gitlab.com/acme/widgets/-/tree/main?private_token=glpat-SECRET#readme', 'https://gitlab.com/acme/widgets'],
    ['a deep GitHub blob URL', 'https://github.com/octo-labs/splitbrain/blob/main/src/a.go?plain=1#L10', 'https://github.com/octo-labs/splitbrain'],
    ['a GitHub pull request URL', 'https://github.com/octo-labs/splitbrain/pull/42/files', 'https://github.com/octo-labs/splitbrain'],
    ['an http URL with a port and a trailing slash', 'http://GitHub.com:80/octo-labs/splitbrain/', 'https://github.com/octo-labs/splitbrain'],
  ])('%s goes out as the repository root only', async (_, url, root) => {
    const w = world({ tab: repoTab(url), settings: { serverUrl: LOCAL } });
    await w.previews.hold(4, FORM_HOLDER);
    expect(w.dryRuns).toStrictEqual([{ url: root, pipeline: 'url.repo' }]);
  });

  it.each([
    ['a credential in the query', 'https://github.com/octo-labs/splitbrain?token=ghp_SECRET'],
    ['a signed-URL key', 'https://gitlab.com/acme/widgets/-/raw/main/a?X-Amz-Signature=abc'],
    ['a user name and password', 'https://me:hunter2@github.com/octo-labs/splitbrain'],
    ['a user name only', 'https://ghp_SECRET@github.com/octo-labs/splitbrain'],
  ])('a credential-shaped URL (%s) is never sent; the label is shown without a dry run', async (_, url) => {
    const w = world({ tab: repoTab(url), settings: { serverUrl: LOCAL } });
    await w.previews.hold(4, FORM_HOLDER);
    expect(w.dryRuns).toEqual([]);
    expect(w.sent).toStrictEqual([{ tabId: 4, request: { show: 'server', label: serverLabelUnchecked('url.repo') } }]);
  });

  it('a code host page outside any repository: no dry run, the label without one', async () => {
    const w = world({ tab: repoTab('https://github.com/settings'), settings: { serverUrl: LOCAL } });
    await w.previews.hold(4, FORM_HOLDER);
    expect(w.dryRuns).toEqual([]);
    expect(w.sent.map((s) => s.request)).toStrictEqual([{ show: 'server', label: serverLabelUnchecked('url.repo') }]);
  });

  it('several navigations within one repository, on two tabs and holders: one dry run, the same label each time', async () => {
    const w = world({ tab: repoTab(REPO), settings: { serverUrl: LOCAL } });
    w.tabs.set(6, repoTab(`${REPO}/issues/7`));
    await w.previews.hold(4, FORM_HOLDER);
    for (const path of ['/blob/main/README.md', '/pull/42', '/tree/dev?x=1#top', '']) {
      w.tabs.set(4, repoTab(`${REPO}${path}`));
      await w.previews.hold(4, FORM_HOLDER);
    }
    await Promise.all([w.previews.hold(6, FORM_HOLDER), w.previews.hold(6, 'capture:c1')]);
    expect(w.dryRuns).toHaveLength(1);
    const labels = new Set(w.sent.map((s) => (s.request as { label: string }).label));
    expect(labels).toStrictEqual(new Set([serverLabel(DRY_RUN)]));
  });

  it('a failed dry run is not repeated for that repository: later holds show nothing without a request', async () => {
    const w = world({
      tab: repoTab(REPO),
      settings: { serverUrl: LOCAL },
      dryRun: async () => {
        throw new Error('fetch refused');
      },
    });
    await w.previews.hold(4, FORM_HOLDER);
    w.tabs.set(4, repoTab(`${REPO}/pull/1`));
    await expect(w.previews.hold(4, FORM_HOLDER)).resolves.toBe(false);
    expect(w.dryRuns).toHaveLength(1);
    expect(w.sent.map((s) => s.request)).toStrictEqual([{ show: 'none' }, { show: 'none' }]);
  });

  it('another repository gets its own dry run', async () => {
    const w = world({ tab: repoTab(REPO), settings: { serverUrl: LOCAL } });
    await w.previews.hold(4, FORM_HOLDER);
    w.tabs.set(4, repoTab('https://github.com/octo-labs/other'));
    await w.previews.hold(4, FORM_HOLDER);
    expect(w.dryRuns.map((r) => r.url)).toEqual([REPO, 'https://github.com/octo-labs/other']);
  });
});

describe('include anyway: offered while a pending page capture holds the page', () => {
  it("a held page capture: includable, with its include[]; asked for the tab and the page it shows", async () => {
    const asked: [number, string][] = [];
    const w = world({ includeOf: async (tabId, url) => (asked.push([tabId, url]), ['div.ad-slot']) });
    await w.previews.hold(4, 'capture:c1');
    expect(w.sent).toStrictEqual([{ tabId: 4, request: { show: 'page', includable: true, include: ['div.ad-slot'] } }]);
    expect(asked).toEqual([[4, ARTICLE]]);
  });

  it('nothing included yet: includable, no include list', async () => {
    const w = world({ includeOf: async () => [] });
    await w.previews.hold(4, 'capture:c1');
    expect(w.sent.map((s) => s.request)).toStrictEqual([{ show: 'page', includable: true }]);
  });

  it('no pending page capture holds it, or the lookup fails: not includable', async () => {
    const none = world({ includeOf: async () => null });
    await none.previews.hold(4, FORM_HOLDER);
    expect(none.sent.map((s) => s.request)).toStrictEqual([{ show: 'page' }]);
    const failing = world({ includeOf: async () => Promise.reject(new Error('store')) });
    await failing.previews.hold(4, FORM_HOLDER);
    expect(failing.sent.map((s) => s.request)).toStrictEqual([{ show: 'page' }]);
  });

  it('a server-fetched page is never includable', async () => {
    const w = world({ tab: { url: REPO, incognito: false }, includeOf: async () => [] });
    await w.previews.hold(4, 'capture:c1');
    expect(w.sent.map((s) => s.request.show)).toEqual(['server']);
    expect(w.sent[0].request).not.toHaveProperty('includable');
  });

  it('the capture letting go while the form stays: drawn again, no longer includable', async () => {
    let held: string[] | null = [];
    const w = world({ includeOf: async () => held });
    await w.previews.hold(4, FORM_HOLDER);
    await w.previews.hold(4, 'capture:c1');
    held = null;
    await w.previews.release(4, 'capture:c1');
    expect(w.sent.map((s) => s.request)).toStrictEqual([
      { show: 'page', includable: true },
      { show: 'page', includable: true },
      { show: 'page' },
    ]);
  });
});

describe('removed when released', () => {
  it('the last holder letting go (submit or discard) takes the preview off', async () => {
    const w = world();
    await w.previews.hold(4, FORM_HOLDER);
    await w.previews.release(4, FORM_HOLDER);
    expect(w.sent.map((s) => s.request)).toStrictEqual([{ show: 'page' }, { show: 'none' }]);
  });

  it('while another holder keeps the tab, the preview stays', async () => {
    const w = world();
    await w.previews.hold(4, FORM_HOLDER);
    await w.previews.hold(4, 'capture:c1');
    await w.previews.release(4, FORM_HOLDER);
    expect(w.sent.map((s) => s.request.show)).toEqual(['page', 'page']);
    await w.previews.release(4, 'capture:c1');
    expect(w.sent.map((s) => s.request.show)).toEqual(['page', 'page', 'none']);
  });

  it('a pending capture letting go while the form stays: the preview stays, drawn again', async () => {
    const w = world();
    await w.previews.hold(4, FORM_HOLDER);
    await w.previews.hold(4, 'capture:c1');
    await w.previews.release(4, 'capture:c1');
    expect(w.sent.map((s) => s.request.show)).toEqual(['page', 'page', 'page']);
  });

  it('releasing a tab not held sends nothing', async () => {
    const w = world();
    await w.previews.release(4, FORM_HOLDER);
    expect(w.sent).toEqual([]);
  });

  it('calls for one tab run in order: a release right after a slow hold still lands last', async () => {
    let finish = (): void => undefined;
    const w = world({
      tab: { url: REPO, incognito: false },
      settings: { serverUrl: LOCAL },
      dryRun: () => new Promise((resolve) => (finish = () => resolve(DRY_RUN))),
    });
    const held = w.previews.hold(4, FORM_HOLDER);
    // The dry run is under way when the holder lets go.
    while (w.dryRuns.length === 0) await new Promise((r) => setTimeout(r, 0));
    const released = w.previews.release(4, FORM_HOLDER);
    finish();
    await Promise.all([held, released]);
    expect(w.sent.map((s) => s.request.show)).toEqual(['server', 'none']);
  });

  it('a hold its holder let go of before it ran draws nothing', async () => {
    const w = world();
    const held = w.previews.hold(4, FORM_HOLDER);
    await w.previews.release(4, FORM_HOLDER);
    await expect(held).resolves.toBe(false);
    expect(w.sent.map((s) => s.request)).toStrictEqual([{ show: 'none' }]);
  });
});

describe('formHolds: each side panel port is a holder', () => {
  /** Let the per-tab request queue drain. */
  const settle = async () => {
    for (let i = 0; i < 20; i++) await Promise.resolve();
  };

  it('holds and releases the tabs the port names', async () => {
    const w = world();
    const { page, worker } = portPair(PREVIEW_PORT, PANEL);
    formHolds(w.previews)(worker);
    page.postMessage({ hold: 4 });
    await settle();
    page.postMessage({ release: 4 });
    await settle();
    expect(w.sent.map((s) => s.request.show)).toEqual(['page', 'none']);
  });

  it.each([[{ hold: '4' }], [{ hold: -1 }], [{ hold: 1.5 }], [{ release: null }], [{ hold: 4, release: 4 }], [{ show: 'none' }], ['hold'], [null]])(
    'ignores a message that is not a hold or release of a tab (%j)',
    async (m) => {
      const w = world();
      const { page, worker } = portPair(PREVIEW_PORT, PANEL);
      formHolds(w.previews)(worker);
      page.postMessage(m);
      await settle();
      expect(w.sent).toEqual([]);
    },
  );

  it('the panel closed without letting go: the preview comes off its tabs', async () => {
    const w = world();
    w.tabs.set(6, { url: ARTICLE, incognito: false });
    const { page, worker } = portPair(PREVIEW_PORT, PANEL);
    formHolds(w.previews)(worker);
    page.postMessage({ hold: 4 });
    page.postMessage({ hold: 6 });
    await settle();
    expect(w.sent).toEqual([
      { tabId: 4, request: { show: 'page' } },
      { tabId: 6, request: { show: 'page' } },
    ]);
    // No release: the panel is gone, only its port's disconnect tells.
    page.disconnect();
    await settle();
    expect(w.sent.slice(2)).toEqual([
      { tabId: 4, request: { show: 'none' } },
      { tabId: 6, request: { show: 'none' } },
    ]);
  });

  it("one panel closing leaves another panel's hold in place", async () => {
    const w = world();
    const holds = formHolds(w.previews);
    const a = portPair(PREVIEW_PORT, PANEL);
    const b = portPair(PREVIEW_PORT, PANEL);
    holds(a.worker);
    holds(b.worker);
    a.page.postMessage({ hold: 4 });
    b.page.postMessage({ hold: 4 });
    await settle();
    a.page.disconnect();
    await settle();
    expect(w.sent.map((s) => s.request.show)).toEqual(['page', 'page']);
    b.page.disconnect();
    await settle();
    expect(w.sent.map((s) => s.request.show)).toEqual(['page', 'page', 'none']);
  });

  it('a tab the port already released is not released again on close', async () => {
    const w = world();
    const { page, worker } = portPair(PREVIEW_PORT, PANEL);
    formHolds(w.previews)(worker);
    page.postMessage({ hold: 4 });
    await settle();
    page.postMessage({ release: 4 });
    await settle();
    page.disconnect();
    await settle();
    expect(w.sent.map((s) => s.request.show)).toEqual(['page', 'none']);
  });

  it("end to end: the panel's holds over its port, then the panel gone", async () => {
    const w = world();
    let panelEnd: FakePortEnd | undefined;
    const holds = createPreviewHolds({
      connect: () => {
        const pair = portPair(PREVIEW_PORT, PANEL);
        panelEnd = pair.page;
        formHolds(w.previews)(pair.worker);
        return pair.page;
      },
    });
    holds.hold(4);
    await settle();
    expect(w.sent.map((s) => s.request.show)).toEqual(['page']);
    // The panel's document goes away: the browser closes its end of the port; no release is sent.
    panelEnd!.disconnect();
    await settle();
    expect(w.sent.map((s) => s.request.show)).toEqual(['page', 'none']);
  });
});

it('a settings read that fails shows nothing', async () => {
  const previews = new IngestPreviews({
    tabInfo: { get: async () => ({ url: ARTICLE, incognito: false }) },
    settings: async () => {
      throw new CaptureOff();
    },
    content: { preview: async () => true },
    dryRun: async () => DRY_RUN,
  });
  await expect(previews.hold(4, FORM_HOLDER)).resolves.toBe(false);
});
