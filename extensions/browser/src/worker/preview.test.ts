/** @jest-environment node */
/**
 * The ingest preview, as the worker drives it: shown on a tab while the
 * form or a pending capture holds it, taken off when the last holder lets
 * go (submit, discard). A server-fetched page gets the dry run (S-17)
 * first and a label without outline. The content script gets labels and
 * selectors only, never page content.
 */
import type { CapturePreviewRequest, CapturePreviewResponse } from '../api/types';
import { serverLabel } from '../content/preview/label-text';
import type { PreviewRequest } from '../content/protocol';
import { CaptureOff } from '../models/outbound';
import type { CaptureSettings, TabFacts } from './capture';
import { FORM_HOLDER, IngestPreviews, formPreview } from './preview';

const SERVER = 'https://ctxt.example.test';
const ARTICLE = 'https://news.example.com/post';
const REPO = 'https://github.com/octo-labs/splitbrain';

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
} = {}) {
  const sent: Array<{ tabId: number; request: PreviewRequest }> = [];
  const dryRuns: CapturePreviewRequest[] = [];
  const tabs = new Map<number, TabFacts>([[4, tab]]);
  const previews = new IngestPreviews({
    tabInfo: { get: async (id) => tabs.get(id) ?? { incognito: false } },
    settings: async () => ({
      serverUrl: SERVER,
      profile: '',
      defaultProfile: '',
      defaultPipeline: '',
      rules: { domainAllow: [], domainDeny: [], redactEnabled: true, redactCustom: [] },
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
  });
  return { previews, sent, dryRuns, tabs };
}

/** Every key a preview request may carry: labels and selectors, no page content. */
const ALLOWED = new Set(['show', 'pipeline', 'include', 'label']);

describe('shown while held', () => {
  it('a page the extension extracts: the content script draws it from the page itself', async () => {
    const w = world();
    await expect(w.previews.hold(4, FORM_HOLDER)).resolves.toBe(true);
    expect(w.sent).toStrictEqual([{ tabId: 4, request: { show: 'page' } }]);
    expect(w.dryRuns).toEqual([]);
  });

  it('the pipeline named in options is the one on the label', async () => {
    const w = world({ settings: { defaultPipeline: 'text.long' } });
    await w.previews.hold(4, FORM_HOLDER);
    expect(w.sent).toStrictEqual([{ tabId: 4, request: { show: 'page', pipeline: 'text.long' } }]);
  });

  it('a server-fetched URL: the dry run first, URL and pipeline only; then the S-17 label and no outline', async () => {
    const w = world({ tab: { url: REPO, incognito: false } });
    await expect(w.previews.hold(4, FORM_HOLDER)).resolves.toBe(true);
    expect(w.dryRuns).toStrictEqual([{ url: REPO, pipeline: 'url.repo' }]);
    expect(w.sent).toStrictEqual([{ tabId: 4, request: { show: 'server', label: serverLabel(DRY_RUN) } }]);
    expect(w.sent[0].request).not.toHaveProperty('pipeline');
  });

  it('a failed dry run shows nothing', async () => {
    const w = world({
      tab: { url: REPO, incognito: false },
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
      rules: { domainAllow: [], domainDeny: ['news.example.com'], redactEnabled: true, redactCustom: [] },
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
      settings: { rules: { domainAllow: [], domainDeny: ['github.com'], redactEnabled: true, redactCustom: [] } },
    });
    await expect(w.previews.hold(4, FORM_HOLDER)).resolves.toBe(false);
    expect(w.dryRuns).toEqual([]);
  });

  it('no content script in the tab: not shown', async () => {
    const w = world({ shown: false });
    await expect(w.previews.hold(4, FORM_HOLDER)).resolves.toBe(false);
  });

  it('every request carries labels and selectors only', async () => {
    const w = world();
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

  it('releasing a tab not held sends nothing', async () => {
    const w = world();
    await w.previews.release(4, FORM_HOLDER);
    expect(w.sent).toEqual([]);
  });

  it('calls for one tab run in order: a release right after a slow hold still lands last', async () => {
    let finish = (): void => undefined;
    const w = world({
      tab: { url: REPO, incognito: false },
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

describe('formPreview: the sidebar form as a holder', () => {
  it('holds and releases the tab as the form', async () => {
    const w = world();
    const form = formPreview(w.previews);
    await expect(form.hold(4)).resolves.toStrictEqual({ shown: true });
    await form.release(4);
    expect(w.sent.map((s) => s.request.show)).toEqual(['page', 'none']);
  });

  it.each([['4'], [-1], [1.5], [null]])('a tab id that is not one (%j) is refused', async (tabId) => {
    const form = formPreview(world().previews);
    await expect(form.hold(tabId as never)).rejects.toThrow(TypeError);
    await expect(form.release(tabId as never)).rejects.toThrow(TypeError);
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
