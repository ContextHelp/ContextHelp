/**
 * Item pattern detection (FR-24): from the clicked element up to the
 * nearest ancestor whose siblings share its structure (tag + class
 * signature, >= 3 siblings, similar subtree shape); grids the same way.
 */
import { GRID, IRREGULAR, NESTED, NO_LIST, SEARCH_LIST } from '../../../tests/fixtures/item-lists';
import { detectPattern, MIN_ITEMS } from './pattern';

const $ = (sel: string) => document.querySelector(sel)!;
const $$ = (sel: string) => Array.from(document.querySelectorAll(sel));

describe('detectPattern', () => {
  it('search results: a click on a title finds every result', () => {
    document.body.innerHTML = SEARCH_LIST;
    const p = detectPattern($('li.result:nth-child(2) h3 a'))!;
    expect(p.items).toEqual($$('li.result'));
    expect(p.container).toBe($('ol.results'));
  });

  it('search results: a click on a snippet finds the same items', () => {
    document.body.innerHTML = SEARCH_LIST;
    expect(detectPattern($('li.result:nth-child(3) p.snippet'))!.items).toEqual($$('li.result'));
  });

  it('a grid is found the same way, whatever its layout', () => {
    document.body.innerHTML = GRID;
    const p = detectPattern($('div.card:nth-child(4) p.desc'))!;
    expect(p.items).toEqual($$('div.card'));
  });

  it('nested: a title click finds the posts, not their tag lists', () => {
    document.body.innerHTML = NESTED;
    expect(detectPattern($('article.post:nth-child(2) h2 a'))!.items).toEqual($$('article.post'));
  });

  it('nested: a click on a tag finds that post’s tags (the nearest repeat)', () => {
    document.body.innerHTML = NESTED;
    const tags = $$('article.post:nth-child(2) li.tag');
    expect(detectPattern(tags[1])!.items).toEqual(tags);
  });

  it('irregular: a featured item and one missing a field are kept; the ad is not', () => {
    document.body.innerHTML = IRREGULAR;
    const p = detectPattern($('div.item:nth-child(4) h3 a'))!;
    expect(p.items).toEqual($$('div.item'));
    expect(p.items).not.toContain($('div.ad'));
  });

  it('no repeat of at least three: none', () => {
    document.body.innerHTML = NO_LIST;
    expect(MIN_ITEMS).toBe(3);
    expect(detectPattern($('#only'))).toBeNull();
  });

  it('two alike siblings are not a list', () => {
    document.body.innerHTML = '<ul><li class="a"><a href="/1">1</a></li><li class="a"><a href="/2">2</a></li></ul>';
    expect(detectPattern($('li a'))).toBeNull();
  });

  it('never climbs into excluded elements or past the body', () => {
    document.body.innerHTML = SEARCH_LIST;
    const ol = $('ol.results');
    expect(detectPattern($('li.result a'), { exclude: [ol] })).toBeNull();
    expect(detectPattern(document.body)).toBeNull();
  });
});
