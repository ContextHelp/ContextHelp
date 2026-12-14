/**
 * Include anyway (FR-23), page to server: the worker appends blocks in the
 * order the user includes them; the preview's model lists them in page
 * order. The words the label shows must still be the words posted. Real
 * content extract on a fixture page, real worker, fake server.
 */
import { extract } from '../content/extract';
import { countWords, readableReport } from '../models/readable-page';
import { world } from './testing/capture-world';

declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, enc: 'utf8'): string };
const { join } = require('node:path') as { join(...parts: string[]): string };
const { webcrypto } = require('node:crypto') as { webcrypto: Crypto };
const { TextEncoder } = require('node:util') as { TextEncoder: typeof globalThis.TextEncoder };
const v8 = require('node:v8') as { serialize(v: unknown): Uint8Array; deserialize(b: Uint8Array): unknown };

// What jsdom lacks and the worker needs: crypto.subtle and TextEncoder to
// fingerprint the body, structuredClone to persist the submit job.
const NODE_GLOBALS = {
  crypto: webcrypto,
  TextEncoder,
  structuredClone: (v: unknown) => v8.deserialize(v8.serialize(v)),
} as const;
const had = Object.keys(NODE_GLOBALS).map((k) => [k, Object.getOwnPropertyDescriptor(globalThis, k)] as const);
beforeAll(() => {
  for (const [k, value] of Object.entries(NODE_GLOBALS)) Object.defineProperty(globalThis, k, { value, configurable: true });
});
afterAll(() => {
  for (const [k, d] of had) {
    if (d) Object.defineProperty(globalThis, k, d);
    else delete (globalThis as Record<string, unknown>)[k];
  }
});

const TAB_URL = 'https://coastal.example/lighthouses';
const FROM = { tabId: 3, url: TAB_URL };
/** Three dropped blocks of the fixture, included last-on-the-page first. */
const CLICKS = ['form.newsletter-signup', 'div.ad-slot', 'aside.pull-quote'];

beforeEach(() => {
  const html = readFileSync(join(__dirname, '../../tests/fixtures/article-chrome.html'), 'utf8');
  document.body.innerHTML = new DOMParser().parseFromString(html, 'text/html').body.innerHTML;
});

afterEach(() => {
  document.body.innerHTML = '';
});

it('blocks included out of page order: posted words equal the preview label words', async () => {
  // The fixture drops these three, in page order: pull quote, ad, signup.
  const dropped = readableReport(document).dropped.map((d) => d.element);
  const blocks = CLICKS.map((s) => document.querySelector(s)!);
  for (const el of blocks) expect(dropped).toContain(el);
  expect([...blocks].sort((a, b) => dropped.indexOf(a) - dropped.indexOf(b))).toEqual([...blocks].reverse());

  const w = world();
  w.tabFacts.set(FROM.tabId, { url: TAB_URL, incognito: false, title: 'Lighthouses' });
  // The tab's content script: the real extract, on this document.
  w.setAnswer(((_t: number, kind: 'page' | 'element', opts?: { selector?: string; dropped?: boolean }) =>
    extract(kind, { href: TAB_URL }, opts)) as unknown as Parameters<typeof w.setAnswer>[0]);
  const { captureId } = await w.worker.stagePage(FROM, { stance: null });
  w.setHeldPage(() => captureId);
  for (const selector of CLICKS) await w.worker.include(FROM, { selector });
  expect((await w.captures.get(captureId))!.include).toEqual(CLICKS);

  await w.send(captureId);
  const posted = String(w.calls[0].body.content);
  const preview = readableReport(document, { include: CLICKS });
  // Not the same text: posted in click order, previewed in page order...
  expect(posted).not.toBe(preview.markdown);
  expect(posted.split('\n\n').sort()).toEqual(preview.markdown.split('\n\n').sort());
  // ...but the same words, so the label's count is the posted count.
  expect(countWords(posted)).toBe(preview.words);
  expect(preview.words).toBeGreaterThan(readableReport(document).words);
});
