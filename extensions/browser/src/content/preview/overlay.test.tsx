/**
 * The ingest preview, as the content script draws it: the kept root
 * outlined with the label, dropped blocks dimmed, include anyway through
 * its seam; a server-fetched pipeline gets the dry-run label and no
 * outline. Nothing leaves the page.
 */
import { act, fireEvent, within } from '@testing-library/react';
import { capMarkdown, htmlToMarkdown } from '../../models/markdown';
import { countWords, readablePage } from '../../models/readable-page';
import { installDomShims } from '../../ui/testing/dom';
import type { Box } from '../card/place';
import { extract } from '../extract';
import { buildSelector, SelectorNotUnique } from '@ideacrafters/page-tools';
import { hidePreview, showPreview, type IncludeAnyway, type PreviewController } from './overlay';

jest.mock('@ideacrafters/page-tools', () => {
  const actual = jest.requireActual<typeof import('@ideacrafters/page-tools')>('@ideacrafters/page-tools');
  return { ...actual, buildSelector: jest.fn(actual.buildSelector) };
});

installDomShims();

declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync, readdirSync } = require('node:fs') as {
  readFileSync(p: string, enc: 'utf8'): string;
  readdirSync(p: string): string[];
};
const { join } = require('node:path') as { join(...parts: string[]): string };

function load(name: string) {
  const html = readFileSync(join(__dirname, '../../../tests/fixtures', name), 'utf8');
  const parsed = new DOMParser().parseFromString(html, 'text/html');
  document.documentElement.innerHTML = parsed.documentElement.innerHTML;
}

/** A distinct box per element, so a box names the element it was drawn on. */
const boxes = new WeakMap<Element, Box>();
let next = 0;
function boxOf(el: Element): Box {
  let b = boxes.get(el);
  if (!b) {
    next += 1;
    b = { top: next * 10, left: next, width: 100 + next, height: 20 + next };
    boxes.set(el, b);
  }
  return b;
}

const placed = (el: HTMLElement): Box => ({
  top: parseFloat(el.style.top),
  left: parseFloat(el.style.left),
  width: parseFloat(el.style.width),
  height: parseFloat(el.style.height),
});

let shadow: ShadowRoot | null = null;
let current: PreviewController | null = null;
const attach = Element.prototype.attachShadow;

beforeEach(() => {
  shadow = null;
  jest.spyOn(Element.prototype, 'attachShadow').mockImplementation(function (this: Element, init) {
    shadow = attach.call(this, init);
    return shadow;
  });
});

afterEach(() => {
  act(() => current?.remove());
  current = null;
  jest.restoreAllMocks();
});

const root = () => shadow as unknown as HTMLElement;
const outline = () => root().querySelector<HTMLElement>('[data-outline]');
const dimmed = () => Array.from(root().querySelectorAll<HTMLElement>('[data-dropped]'));
const label = () => root().querySelector<HTMLElement>('[data-label]')!.textContent;

function show(...args: Parameters<typeof showPreview>): PreviewController {
  act(() => {
    current = showPreview(...args);
  });
  return current!;
}

const PAGE = { kind: 'page' } as const;
/** A page a pending page capture holds: its dropped blocks offer include anyway. */
const HELD = { kind: 'page', includable: true } as const;
const DEPS = { css: '', boxOf };

describe('outline = the region whose markdown is posted', () => {
  it.each(['article.html', 'article-chrome.html', 'docs-page.html', 'github-repo.html'])('%s', async (name) => {
    load(name);
    const posted = (await extract('page', { href: 'https://e.test/post' })).content!;
    const preview = show(PAGE, DEPS);
    expect(shadow?.mode).toBe('closed');
    expect(preview.kept).not.toBeNull();
    expect(capMarkdown(htmlToMarkdown(preview.kept!.outerHTML).trim()).markdown).toBe(posted);
    expect(placed(outline()!)).toEqual(boxOf(preview.kept!));
    expect(outline()!.className).toContain('border-dashed');
    expect(outline()!.className).toContain('border-ingest');
    expect(label()).toBe(`Will be ingested · default pipeline · page section · ~${countWords(posted)} words`);
  });

  it('names the pipeline the capture carries', () => {
    load('article.html');
    show({ kind: 'page', pipeline: 'text.long' }, DEPS);
    expect(label()).toMatch(/^Will be ingested · text\.long · page section · ~\d+ words$/);
  });

  it('readability rebuilt the region: the label alone, nothing outlined or dimmed', () => {
    load('table.html');
    const preview = show(PAGE, DEPS);
    expect(preview.kept).toBeNull();
    expect(outline()).toBeNull();
    expect(dimmed()).toEqual([]);
    expect(label()).toMatch(/^Will be ingested · default pipeline · readable text · ~\d+ words$/);
  });
});

describe('dropped blocks', () => {
  it('each is dimmed in place with its reason', () => {
    load('article-chrome.html');
    show(PAGE, DEPS);
    const blocks = dimmed();
    expect(blocks.map((b) => b.dataset.reason)).toEqual(['nav', 'aside', 'related', 'ad', 'signup', 'nav']);
    const ad = document.querySelector('div.ad-slot')!;
    expect(placed(blocks[3])).toEqual(boxOf(ad));
    for (const b of blocks) {
      expect(b.className).toMatch(/\bbg-background\/\d+\b/);
      expect(b.className).toContain('pointer-events-none');
    }
    expect(within(blocks[2]).getByText('Skipped: related')).toBeTruthy();
    expect(within(blocks[0]).getByText('Skipped: navigation')).toBeTruthy();
  });

  it('without the include seam there is no include anyway action', () => {
    load('article-chrome.html');
    show(PAGE, DEPS);
    expect(within(root()).queryAllByRole('button')).toEqual([]);
  });
});

describe('include anyway', () => {
  function world(answer: 'ok' | 'fail' = 'ok') {
    const calls: Array<Parameters<IncludeAnyway>[0]> = [];
    const includeAnyway: IncludeAnyway = async (block) => {
      calls.push(block);
      if (answer === 'fail') throw new Error('StagingFull');
    };
    return { calls, deps: { ...DEPS, includeAnyway, isTrusted: () => true } };
  }

  const adButton = () => within(dimmed()[3]).getByRole('button', { name: 'include anyway' });

  it('hands over the block selector only, then stops dimming the block and counts it in', async () => {
    load('article-chrome.html');
    const before = readablePage(document).markdown;
    const { calls, deps } = world();
    show(HELD, deps);
    const words = label();
    await act(async () => {
      fireEvent.click(adButton());
    });
    expect(calls).toHaveLength(1);
    expect(Object.keys(calls[0])).toEqual(['selector']);
    const [{ selector }] = calls;
    expect(document.querySelectorAll(selector)).toHaveLength(1);
    expect(document.querySelector(selector)?.className).toBe('ad-slot');
    // What the worker's extraction with this include[] will post.
    const body = readablePage(document, { include: [selector] }).markdown;
    expect(body).not.toBe(before);
    expect(body).toContain('Sponsored: waterproof jackets at half price this week.');
    expect(dimmed().map((b) => b.dataset.reason)).toEqual(['nav', 'aside', 'related', 'signup', 'nav']);
    expect(label()).not.toBe(words);
    expect(label()).toBe(`Will be ingested · default pipeline · page section · ~${countWords(body)} words`);
  });

  it('each include anyway is described by the reason beside it', () => {
    load('article-chrome.html');
    show(HELD, world().deps);
    const button = adButton();
    expect(button.className).not.toMatch(/\bp-0\b|\bh-auto\b/);
    const reason = root().querySelector(`[id="${button.getAttribute('aria-describedby')}"]`);
    expect(reason?.textContent).toBe('Skipped: ad');
  });

  it('starts from the blocks the pending capture already includes', () => {
    load('article-chrome.html');
    show({ ...HELD, include: ['div.ad-slot'] }, world().deps);
    expect(dimmed().map((b) => b.dataset.reason)).toEqual(['nav', 'aside', 'related', 'signup', 'nav']);
  });

  it('no pending page capture holds the page (the form alone): no include anyway action', () => {
    load('article-chrome.html');
    show(PAGE, world().deps);
    expect(dimmed()).toHaveLength(6);
    expect(within(root()).queryAllByRole('button', { name: 'include anyway' })).toEqual([]);
  });

  it('a refused include leaves the block dimmed and the label as it was', async () => {
    load('article-chrome.html');
    const { calls, deps } = world('fail');
    show(HELD, deps);
    const words = label();
    await act(async () => {
      fireEvent.click(adButton());
    });
    expect(calls).toHaveLength(1);
    expect(dimmed()).toHaveLength(6);
    expect(label()).toBe(words);
  });

  it('an unnamed failure says the generic line on that block, which stays dimmed; the others say nothing', async () => {
    load('article-chrome.html');
    show(HELD, world('fail').deps);
    await act(async () => {
      fireEvent.click(adButton());
    });
    const ad = dimmed()[3];
    expect(ad.dataset.reason).toBe('ad');
    expect(within(ad).getByRole('alert').textContent).toBe('Could not include this block. Try again.');
    expect(dimmed().filter((b) => b !== ad).flatMap((b) => within(b).queryAllByRole('alert'))).toEqual([]);
  });

  it.each([
    ['DraftTooLarge', 'This block does not fit in the capture.'],
    ['NothingToInclude', 'There is no pending page capture to add this block to. Clip the page, then include it.'],
  ])('a named worker refusal (%s) says its reason on that block', async (name, message) => {
    load('article-chrome.html');
    // As it crosses RPC: name and fixed message, no class.
    const refusal = Object.assign(new Error(message), { name });
    const includeAnyway: IncludeAnyway = async () => {
      throw refusal;
    };
    show(HELD, { ...DEPS, includeAnyway, isTrusted: () => true });
    await act(async () => {
      fireEvent.click(adButton());
    });
    expect(within(dimmed()[3]).getByRole('alert').textContent).toBe(message);
  });

  it('a block no selector names alone says so too, and nothing is sent', async () => {
    load('article-chrome.html');
    jest.mocked(buildSelector).mockImplementationOnce(() => {
      throw new SelectorNotUnique();
    });
    const { calls, deps } = world();
    show(HELD, deps);
    await act(async () => {
      fireEvent.click(adButton());
    });
    expect(calls).toEqual([]);
    expect(dimmed()).toHaveLength(6);
    expect(within(dimmed()[3]).getByRole('alert').textContent).toBe('Could not include this block. Try again.');
  });

  it('trying again clears the message; an include that then goes through stops dimming the block', async () => {
    load('article-chrome.html');
    let answer: 'ok' | 'fail' = 'fail';
    const calls: string[] = [];
    const includeAnyway: IncludeAnyway = async ({ selector }) => {
      calls.push(selector);
      if (answer === 'fail') throw new Error('Timeout');
    };
    show(HELD, { ...DEPS, includeAnyway, isTrusted: () => true });
    await act(async () => {
      fireEvent.click(adButton());
    });
    expect(within(dimmed()[3]).queryByRole('alert')).not.toBeNull();
    answer = 'ok';
    await act(async () => {
      fireEvent.click(adButton());
    });
    expect(calls).toHaveLength(2);
    expect(dimmed().map((b) => b.dataset.reason)).toEqual(['nav', 'aside', 'related', 'signup', 'nav']);
    expect(within(root()).queryAllByRole('alert')).toEqual([]);
  });

  it('while an include is in flight its control is disabled and a second click sends nothing', async () => {
    load('article-chrome.html');
    const calls: string[] = [];
    let settle: () => void = () => undefined;
    const includeAnyway: IncludeAnyway = ({ selector }) => {
      calls.push(selector);
      return new Promise<void>((resolve) => {
        settle = resolve;
      });
    };
    show(HELD, { ...DEPS, includeAnyway, isTrusted: () => true });
    const button = adButton();
    act(() => {
      fireEvent.click(button);
      fireEvent.click(button);
    });
    expect(calls).toHaveLength(1);
    expect(adButton()).toHaveProperty('disabled', true);
    act(() => {
      fireEvent.click(adButton());
    });
    expect(calls).toHaveLength(1);
    // The other blocks stay offered.
    expect(within(dimmed()[0]).getByRole('button', { name: 'include anyway' })).toHaveProperty('disabled', false);
    await act(async () => {
      settle();
    });
    expect(dimmed().map((b) => b.dataset.reason)).toEqual(['nav', 'aside', 'related', 'signup', 'nav']);
  });

  it('a refused include gives the control back', async () => {
    load('article-chrome.html');
    show(HELD, world('fail').deps);
    await act(async () => {
      fireEvent.click(adButton());
    });
    expect(adButton()).toHaveProperty('disabled', false);
  });

  it("Enter and Space on include anyway never reach the page's key handlers", () => {
    load('article-chrome.html');
    show(HELD, world().deps);
    const seen: string[] = [];
    const listen = (e: Event) => seen.push(`${e.type}:${(e as KeyboardEvent).key}`);
    const types = ['keydown', 'keyup', 'keypress'];
    for (const t of types) document.addEventListener(t, listen);
    try {
      const button = adButton();
      for (const key of ['Enter', ' ']) {
        fireEvent.keyDown(button, { key });
        fireEvent.keyPress(button, { key, charCode: key === 'Enter' ? 13 : 32 });
        fireEvent.keyUp(button, { key });
      }
    } finally {
      for (const t of types) document.removeEventListener(t, listen);
    }
    expect(seen).toEqual([]);
  });

  it('a click the browser did not see from the user includes nothing', async () => {
    load('article-chrome.html');
    const { calls, deps } = world();
    show(HELD, { ...deps, isTrusted: undefined });
    await act(async () => {
      fireEvent.click(adButton());
    });
    expect(calls).toEqual([]);
    expect(dimmed()).toHaveLength(6);
  });
});

describe('server-fetched pipeline', () => {
  const LABEL = 'Will be ingested · url.repo · GitHub repository · ~312 words · fetched by the server: octo-labs/splitbrain';

  it('shows the dry-run label as the worker built it and draws no outline and no dimming', () => {
    load('github-repo.html');
    const preview = show({ kind: 'server', label: LABEL }, DEPS);
    expect(preview.kept).toBeNull();
    expect(outline()).toBeNull();
    expect(dimmed()).toEqual([]);
    expect(label()).toBe(LABEL);
  });
});

describe('label placement', () => {
  it('above the outline, or inside it when the region starts at the page top', () => {
    load('article.html');
    show(PAGE, { css: '', boxOf: () => ({ top: 200, left: 0, width: 10, height: 10 }) });
    expect(root().querySelector('[data-label]')!.className).toContain('bottom-full');
    show(PAGE, { css: '', boxOf: () => ({ top: 0, left: 0, width: 10, height: 10 }) });
    expect(root().querySelector('[data-label]')!.className).toContain('top-1');
  });
});

describe('lifecycle', () => {
  it('one preview per page: a new one replaces the old; remove takes it off the page', () => {
    load('article.html');
    show(PAGE, DEPS);
    const first = shadow!.host;
    const preview = show(PAGE, DEPS);
    expect(first.isConnected).toBe(false);
    const host = shadow!.host;
    expect(host.isConnected).toBe(true);
    act(() => preview.remove());
    expect(host.isConnected).toBe(false);
  });

  it('hidePreview takes off whichever preview is shown', () => {
    load('article.html');
    show(PAGE, DEPS);
    const host = shadow!.host;
    act(() => hidePreview());
    expect(host.isConnected).toBe(false);
    expect(() => hidePreview()).not.toThrow();
  });
});

describe('no content leaves the page before submit', () => {
  it('drawing, dimming, including and the server label make no request', async () => {
    const fetchSpy = jest.fn();
    const original = globalThis.fetch;
    (globalThis as { fetch?: unknown }).fetch = fetchSpy;
    const open = jest.spyOn(XMLHttpRequest.prototype, 'open');
    const beacon = jest.fn();
    Object.defineProperty(navigator, 'sendBeacon', { value: beacon, configurable: true });
    try {
      load('article-chrome.html');
      show(HELD, { ...DEPS, includeAnyway: async () => undefined, isTrusted: () => true });
      await act(async () => {
        fireEvent.click(within(dimmed()[3]).getByRole('button', { name: 'include anyway' }));
      });
      show({ kind: 'server', label: 'Will be ingested · url.repo' }, DEPS);
      expect(fetchSpy).not.toHaveBeenCalled();
      expect(open).not.toHaveBeenCalled();
      expect(beacon).not.toHaveBeenCalled();
    } finally {
      (globalThis as { fetch?: unknown }).fetch = original;
    }
  });

  it('the preview code reaches no messaging, service or HTTP client', () => {
    for (const f of readdirSync(__dirname).filter((n) => /\.tsx?$/.test(n) && !/\.test\./.test(n))) {
      const src = readFileSync(join(__dirname, f), 'utf8');
      const imports = Array.from(src.matchAll(/^import (?!type )[^;]*?from '([^']+)'/gm), (m) => m[1]);
      expect(imports.filter((i) => /@exo\/messaging|\/services\/|\/api\/|\/worker\//.test(i))).toEqual([]);
      expect(src).not.toMatch(/\bfetch\(|XMLHttpRequest|sendBeacon|runtime\.sendMessage/);
    }
  });
});
