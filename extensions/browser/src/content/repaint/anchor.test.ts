/**
 * Anchor resolution on revisit (FR-21, ADR-092 rule 19): a text-quote
 * anchor taken when the selection was captured is found again on the page
 * as it is now, or reported as missing; never painted elsewhere.
 */
import { quoteAnchor, type QuoteAnchor } from '../selection';
import { indexText, resolveAnchor } from './anchor';

function page(html: string) {
  document.body.innerHTML = html;
}

/** The anchor the capture took for `text` inside element `id` (its first match). */
function anchorOf(id: string, text: string): QuoteAnchor {
  const el = document.getElementById(id)!;
  const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
  for (let n = walker.nextNode(); n; n = walker.nextNode()) {
    const i = (n as Text).data.indexOf(text);
    if (i >= 0) {
      const r = document.createRange();
      r.setStart(n, i);
      r.setEnd(n, i + text.length);
      return quoteAnchor(r);
    }
  }
  throw new Error(`fixture: ${text} not in #${id}`);
}

const resolve = (a: QuoteAnchor) => resolveAnchor(indexText(document.body), a);

/** The element holding a resolved range's start. */
const holder = (r: Range) => (r.startContainer.parentElement as HTMLElement).id;

describe('resolveAnchor', () => {
  it('finds the quote where it was captured', () => {
    page('<p id="a">The retry budget resets whenever a request fails.</p>');
    const a = anchorOf('a', 'retry budget resets');
    const r = resolve(a)!;
    expect(r.toString()).toBe('retry budget resets');
    expect(holder(r)).toBe('a');
  });

  it('finds a quote that spans inline elements and collapsed whitespace', () => {
    page('<p id="a">The <em>retry</em>\n   budget <b>resets</b> later.</p>');
    const r = resolve({ exact: 'retry budget resets', prefix: 'The ', suffix: ' later.' })!;
    expect(r.toString()).toBe('retry\n   budget resets');
  });

  it('moved text: the paragraph now sits elsewhere, with other context, and still resolves', () => {
    page('<p id="a">Intro text.</p><p id="b">The retry budget resets whenever a request fails.</p>');
    const a = anchorOf('b', 'retry budget resets');
    page('<p id="c">Moved up.</p><p id="b2">Note: retry budget resets on every deploy.</p><p id="a">Intro text.</p>');
    const r = resolve(a)!;
    expect(r.toString()).toBe('retry budget resets');
    expect(holder(r)).toBe('b2');
  });

  it('edited text: the quote itself changed, so it is missing', () => {
    page('<p id="a">The retry budget resets whenever a request fails.</p>');
    const a = anchorOf('a', 'retry budget resets');
    page('<p id="a">The retry budget is reset whenever a request fails.</p>');
    expect(resolve(a)).toBeNull();
  });

  it('edited context around an unchanged quote still resolves', () => {
    page('<p id="a">Shared by all requests. The retry budget resets whenever a request fails.</p>');
    const a = anchorOf('a', 'retry budget resets');
    page('<p id="a">Rewritten intro, new words. The retry budget resets, then waits.</p>');
    expect(resolve(a)!.toString()).toBe('retry budget resets');
  });

  it('missing text: the quote is gone from the page', () => {
    page('<p id="a">The retry budget resets whenever a request fails.</p>');
    const a = anchorOf('a', 'retry budget resets');
    page('<p id="a">Nothing about budgets here.</p>');
    expect(resolve(a)).toBeNull();
  });

  it('picks the occurrence whose prefix and suffix match when the quote repeats', () => {
    page('<p id="a">First, budget resets daily.</p><p id="b">Second, budget resets weekly.</p>');
    const a = anchorOf('b', 'budget resets');
    const r = resolve(a)!;
    expect(holder(r)).toBe('b');
  });

  it('a repeated quote with no context to tell the copies apart is missing, not painted on a guess', () => {
    page('<p id="a">Second, budget resets weekly.</p>');
    const a = anchorOf('a', 'budget resets');
    page('<p id="x">budget resets</p><p id="y">budget resets</p>');
    expect(resolve({ ...a, prefix: 'zzz', suffix: 'qqq' })).toBeNull();
  });

  it('never matches text in scripts, styles or form fields', () => {
    page('<script>var s = "retry budget resets";</script><style>/* retry budget resets */</style><textarea>retry budget resets</textarea><p>other</p>');
    expect(resolve({ exact: 'retry budget resets', prefix: '', suffix: '' })).toBeNull();
  });

  it('an empty quote resolves to nothing', () => {
    page('<p>anything</p>');
    expect(resolve({ exact: '', prefix: '', suffix: '' })).toBeNull();
    expect(resolve({ exact: '   ', prefix: '', suffix: '' })).toBeNull();
  });

  it('one index serves many anchors and survives a quote at the very start or end', () => {
    page('<p id="a">alpha beta gamma</p>');
    const index = indexText(document.body);
    expect(resolveAnchor(index, { exact: 'alpha', prefix: '', suffix: ' beta' })!.toString()).toBe('alpha');
    expect(resolveAnchor(index, { exact: 'gamma', prefix: 'beta ', suffix: '' })!.toString()).toBe('gamma');
  });

  it('leaves out a subtree the caller names (the extension host)', () => {
    page('<p id="a">quote here</p><div id="host">quote here</div>');
    const host = document.getElementById('host')!;
    const r = resolveAnchor(indexText(document.body, (n) => n === host), { exact: 'quote here', prefix: '', suffix: '' })!;
    expect(holder(r)).toBe('a');
  });
});
