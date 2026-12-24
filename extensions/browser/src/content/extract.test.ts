import { createBus, createMemoryHub, createMemoryTransport } from '@exo/messaging';
import { userClick } from '@ideacrafters/page-tools/testing';
import { NoSelection } from './selection';
import { readablePage } from '../models/readable-page';
import { ElementNotFound, extract } from './extract';
import { MAX_CAPTURE_ELEMENTS } from '../models/captures';
import { PickerCancelled } from '@ideacrafters/page-tools';
import { CONTENT_EXTRACT, CONTENT_PICK_STOP, MAX_SELECTOR_BYTES, UntrustedSender, serveContent, servePickStop } from './protocol';
import type { ContentProtocol } from './protocol';

declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, enc: 'utf8'): string };
const { join } = require('node:path') as { join(...parts: string[]): string };

function load(name: string): void {
  const html = readFileSync(join(__dirname, '../../tests/fixtures', name), 'utf8');
  const doc = new DOMParser().parseFromString(html, 'text/html');
  document.title = doc.title;
  document.body.innerHTML = doc.body.innerHTML;
}

const PAGE_URL = 'https://Example.com/posts/tide-pools/?utm_source=x&id=7#comments';

beforeEach(() => {
  window.history.replaceState(null, '', '/');
});

afterEach(() => {
  document.getSelection()?.removeAllRanges();
  document.body.innerHTML = '';
});

describe('extract', () => {
  it("page: normalised url, document title, markdown content", async () => {
    load('article.html');
    const r = await extract('page', { href: PAGE_URL });
    expect(r.kind).toBe('page');
    expect(r.url).toBe('https://example.com/posts/tide-pools?id=7');
    expect(r.title).toBe('What tide pools teach about patience | Field Notes');
    expect(r.content).toContain('Tide pools reward the patient observer');
    expect(r.truncated).toBe(false);
  });

  it('selection: text, nearest heading and quote anchor', async () => {
    load('docs-page.html');
    const p = Array.from(document.querySelectorAll('p')).find((e) => e.textContent!.includes('retry budget resets'))!;
    const text = p.firstChild as Text;
    const start = text.data.indexOf('The retry budget');
    const range = document.createRange();
    range.setStart(text, start);
    range.setEnd(text, start + 'The retry budget resets'.length);
    document.getSelection()!.addRange(range);

    const r = await extract('selection', { href: PAGE_URL });
    expect(r.selection).toBe('The retry budget resets');
    expect(r.heading).toBe('Retry budget');
    expect(r.anchor?.exact).toBe('The retry budget resets');
    expect(r.anchor?.prefix.endsWith('shared by all requests. ')).toBe(true);
    expect(r.anchor?.suffix.startsWith(' whenever a request')).toBe(true);
    expect(r.content).toBeUndefined();
  });

  it('selection with nothing selected rejects NoSelection', async () => {
    load('article.html');
    await expect(extract('selection', { href: PAGE_URL })).rejects.toBeInstanceOf(NoSelection);
  });

  it('element: runs the picker, returns selector and element markdown', async () => {
    load('table.html');
    const pending = extract('element', { href: PAGE_URL });
    const table = document.getElementById('rainfall')!;
    userClick(table);
    const r = await pending;
    expect(document.querySelector(r.selector!)).toBe(table);
    expect(r.content).toContain('| Harrow Fell | 412 | 198 | 240 | 655 |');
  });

  it("element for the side panel's list: the staged ones drawn, the pick answered with its label", async () => {
    load('table.html');
    const pending = extract('element', { href: PAGE_URL }, { staged: ['#rainfall'], css: '' });
    // The layer is up while the round waits: the picker's outline host and the bar's.
    expect(Array.from(document.documentElement.children).filter((e) => e.localName === 'div').length).toBeGreaterThanOrEqual(2);
    const table = document.getElementById('rainfall')!;
    userClick(table);
    const r = await pending;
    expect(document.querySelector(r.selector!)).toBe(table);
    expect(r.label).toBe('table.data');
    expect(r.content).toContain('| Harrow Fell |');
  });

  it("element for the side panel's list: a click on a staged element answers its place in the list; on another, none", async () => {
    load('table.html');
    const table = document.getElementById('rainfall')!;
    const pending = extract('element', { href: PAGE_URL }, { staged: ['h1', '#rainfall'], css: '' });
    userClick(table);
    expect((await pending).stagedIndex).toBe(1);
    const other = extract('element', { href: PAGE_URL }, { staged: ['h1'], css: '' });
    userClick(table);
    expect(await other).not.toHaveProperty('stagedIndex');
  });

  it('element by selector (capture mode): no picker; the one element it names, as markdown', async () => {
    load('table.html');
    const before = document.documentElement.children.length;
    const r = await extract('element', { href: PAGE_URL }, { selector: '#rainfall' });
    expect(document.documentElement.children.length).toBe(before);
    expect(r).toMatchObject({ kind: 'element', selector: '#rainfall', title: document.title, truncated: false });
    expect(r.content).toContain('| Harrow Fell | 412 | 198 | 240 | 655 |');
  });

  it.each([
    ['names no element', '#nowhere'],
    ['names several elements', 'td'],
    ['is not a selector', 'table[[['],
  ])('element by a selector that %s: ElementNotFound, no picker', async (_, selector) => {
    load('table.html');
    const before = document.documentElement.children.length;
    await expect(extract('element', { href: PAGE_URL }, { selector })).rejects.toBeInstanceOf(ElementNotFound);
    expect(document.documentElement.children.length).toBe(before);
  });

  it('a dropped block (include anyway): the markdown it adds; appended, the body the preview shows', async () => {
    load('article-chrome.html');
    const before = readablePage(document).markdown;
    const r = await extract('element', { href: PAGE_URL }, { selector: 'div.ad-slot', dropped: true });
    expect(r).toMatchObject({ kind: 'element', selector: 'div.ad-slot', truncated: false });
    expect(r.content).toBe('Sponsored: waterproof jackets at half price this week.');
    // The worker appends it after a blank line: exactly what readablePage posts with the block included.
    expect(`${before}\n\n${r.content}`).toBe(readablePage(document, { include: ['div.ad-slot'] }).markdown);
  });

  it.each([
    ['kept: a paragraph of the region', 'article > p:first-of-type'],
    ['kept: the region itself', 'article.story'],
    ['not on the page', '#nowhere'],
  ])('a block asked as dropped that is %s: ElementNotFound', async (_, selector) => {
    load('article-chrome.html');
    await expect(extract('element', { href: PAGE_URL }, { selector, dropped: true })).rejects.toBeInstanceOf(ElementNotFound);
  });

  it('rejects an unknown kind', async () => {
    await expect(extract('bogus' as never, { href: PAGE_URL })).rejects.toThrow(/unknown extract kind/);
  });
});

describe('serveContent', () => {
  // jsdom has no structuredClone; the bus probes payloads with it. The
  // payloads here are plain JSON.
  const g = globalThis as { structuredClone?: (v: unknown) => unknown };
  const had = g.structuredClone;
  beforeAll(() => {
    g.structuredClone ??= (v) => JSON.parse(JSON.stringify(v));
  });
  afterAll(() => {
    g.structuredClone = had;
  });

  it('answers content.extract over the bus', async () => {
    load('article.html');
    const hub = createMemoryHub();
    const content = createBus<ContentProtocol>({ transport: createMemoryTransport({ hub }), context: 'content-script' });
    const background = createBus<ContentProtocol>({ transport: createMemoryTransport({ hub }), context: 'background' });
    const off = serveContent(content, { href: PAGE_URL });
    const r = await background.send(CONTENT_EXTRACT, { kind: 'page' });
    expect(r.url).toBe('https://example.com/posts/tide-pools?id=7');
    expect(r.content).toContain('Tide pools reward');
    off();
  });

  it('refuses senders that are not the worker', async () => {
    load('article.html');
    const handlers: Array<(m: unknown) => unknown> = [];
    const bus = { onMessage: (_t: string, h: (m: unknown) => unknown) => (handlers.push(h), () => {}) };
    serveContent(bus as never, { href: PAGE_URL });
    const call = (sender: object) => handlers[0]({ data: { kind: 'page' }, sender });
    await expect(call({ context: 'content-script', trusted: true, tabId: 4 })).rejects.toBeInstanceOf(UntrustedSender);
    await expect(call({ context: 'background', trusted: false })).rejects.toBeInstanceOf(UntrustedSender);
    await expect(call({ context: 'background', trusted: true })).resolves.toMatchObject({ kind: 'page' });
  });

  it('passes a selector on for an element; one that is not text or over the cap is refused', async () => {
    load('table.html');
    const handlers: Array<(m: unknown) => Promise<unknown>> = [];
    const bus = { onMessage: (_t: string, h: (m: unknown) => Promise<unknown>) => (handlers.push(h), () => {}) };
    serveContent(bus as never, { href: PAGE_URL });
    const worker = { context: 'background', trusted: true };
    const call = (data: object) => handlers[0]({ data, sender: worker });
    await expect(call({ kind: 'element', selector: '#rainfall' })).resolves.toMatchObject({ selector: '#rainfall' });
    await expect(call({ kind: 'element', selector: '#rainfall', dropped: true })).rejects.toBeInstanceOf(ElementNotFound);
    await expect(call({ kind: 'element', selector: 7 })).rejects.toBeInstanceOf(TypeError);
    await expect(call({ kind: 'element', selector: 'a'.repeat(MAX_SELECTOR_BYTES + 1) })).rejects.toBeInstanceOf(TypeError);
  });

  it.each([
    ['not a list', 'main'],
    ['an item that is not text', ['main', 7]],
    ['an item over the cap', ['a'.repeat(MAX_SELECTOR_BYTES + 1)]],
    ['more than 50', Array.from({ length: MAX_CAPTURE_ELEMENTS + 1 }, (_, i) => `p:nth-of-type(${i + 1})`)],
  ])('a staged list that is %s is refused, the picker not started', async (_name, staged) => {
    load('table.html');
    const handlers: Array<(m: unknown) => Promise<unknown>> = [];
    const bus = { onMessage: (_t: string, h: (m: unknown) => Promise<unknown>) => (handlers.push(h), () => {}) };
    serveContent(bus as never, { href: PAGE_URL }, '');
    const before = document.documentElement.children.length;
    await expect(handlers[0]({ data: { kind: 'element', staged }, sender: { context: 'background', trusted: true } })).rejects.toBeInstanceOf(
      TypeError,
    );
    await expect(
      handlers[0]({ data: { kind: 'element', selector: '#rainfall', staged: [] }, sender: { context: 'background', trusted: true } }),
    ).rejects.toBeInstanceOf(TypeError);
    expect(document.documentElement.children.length).toBe(before);
  });
});

describe('servePickStop', () => {
  it("the worker's stop ends the side panel's picking; any other sender is refused", async () => {
    load('table.html');
    const handlers: Array<(m: unknown) => Promise<unknown>> = [];
    const bus = {
      onMessage: (type: string, h: (m: unknown) => Promise<unknown>) => {
        expect(type).toBe(CONTENT_PICK_STOP);
        handlers.push(h);
        return () => {};
      },
    };
    servePickStop(bus as never);
    const pending = extract('element', { href: PAGE_URL }, { staged: [], css: '' });
    pending.catch(() => undefined);
    await expect(handlers[0]({ data: {}, sender: { context: 'content-script', trusted: true, tabId: 2 } })).rejects.toBeInstanceOf(
      UntrustedSender,
    );
    await expect(handlers[0]({ data: {}, sender: { context: 'background', trusted: true } })).resolves.toEqual({ ok: true });
    await expect(pending).rejects.toBeInstanceOf(PickerCancelled);
  });
});
