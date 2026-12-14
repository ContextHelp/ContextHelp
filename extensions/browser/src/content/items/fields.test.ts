/**
 * Field map (FR-24): built from the first pick (title = most prominent
 * heading/link, link href, byline, date, summary) and reused for every
 * other item; the user toggles fields off and on.
 */
import { MAX_ITEM_CONTENT_BYTES, MAX_ITEM_SUMMARY_BYTES } from '../../models/item-draft';
import { utf8Bytes } from '../../models/selection-draft';
import { GRID, IRREGULAR, NESTED, SEARCH_LIST } from '../../../tests/fixtures/item-lists';
import { fieldMapFrom, itemDraft, mappedFields } from './fields';
import { detectPattern } from './pattern';

const $ = (sel: string) => document.querySelector(sel)!;
const ALL = new Set(['title', 'link', 'authors', 'date', 'summary'] as const);

describe('fieldMapFrom + itemDraft', () => {
  it('search results: every field of every item, from the first pick’s map', () => {
    document.body.innerHTML = SEARCH_LIST;
    const { items } = detectPattern($('li.result h3 a'))!;
    const map = fieldMapFrom(items[0]);
    expect(mappedFields(map)).toEqual(['title', 'link', 'authors', 'date', 'summary']);
    const drafts = items.map((el) => itemDraft(el, map, ALL));
    expect(drafts[0].fields).toEqual({
      title: 'Tool use in sea otters',
      link: 'https://papers.example.com/p/1?utm_source=x',
      authors: 'A. Lutra',
      date: '2026-03-01',
      summary: 'Sea otters crack shellfish on rocks.',
    });
    // Relative links resolve against the page.
    expect(drafts[1].fields).toEqual({
      title: 'Otter dens',
      link: `${location.origin}/p/2`,
      authors: 'B. Enhydra',
      date: '2025-11-12',
      summary: 'Where otters rest.',
    });
    expect(drafts[3].content).toBe('Otter diets D. Pteronura 2 Jun 2023 Fish, crabs and more.');
  });

  it('grid: title from the heading, summary from the description, no byline or date', () => {
    document.body.innerHTML = GRID;
    const { items } = detectPattern($('div.card h2 a'))!;
    const map = fieldMapFrom(items[2]);
    expect(mappedFields(map)).toEqual(['title', 'link', 'summary']);
    expect(itemDraft(items[4], map, ALL).fields).toEqual({
      title: 'Epsilon',
      link: `${location.origin}/item/e`,
      summary: 'Fifth.',
    });
  });

  it('nested: the summary paragraph, not the tag list', () => {
    document.body.innerHTML = NESTED;
    const { items } = detectPattern($('article.post h2 a'))!;
    const d = itemDraft(items[1], fieldMapFrom(items[0]), ALL);
    expect(d.fields).toEqual({ title: 'Second post', link: `${location.origin}/posts/2`, summary: 'Two.' });
  });

  it('irregular: a field an item lacks is left out of that item only', () => {
    document.body.innerHTML = IRREGULAR;
    const { items } = detectPattern($('div.item h3 a'))!;
    const map = fieldMapFrom(items[0]);
    expect(itemDraft(items[2], map, ALL).fields).toEqual({
      title: 'Three',
      link: `${location.origin}/r/3`,
      summary: 'No author here.',
    });
    expect(itemDraft(items[1], map, ALL).fields.authors).toBe('Bo');
  });

  it('a field toggled off is not extracted', () => {
    document.body.innerHTML = SEARCH_LIST;
    const { items } = detectPattern($('li.result h3 a'))!;
    const map = fieldMapFrom(items[0]);
    const d = itemDraft(items[0], map, new Set(['title', 'link'] as const));
    expect(d.fields).toEqual({ title: 'Tool use in sea otters', link: 'https://papers.example.com/p/1?utm_source=x' });
    // The item's text is sent whatever the fields.
    expect(d.content).toContain('Sea otters crack shellfish');
  });

  it('a javascript: link is no link', () => {
    document.body.innerHTML =
      '<ul>' + [1, 2, 3].map((i) => `<li class="r"><a href="javascript:void(0)">Item ${i}</a></li>`).join('') + '</ul>';
    const { items } = detectPattern($('li.r a'))!;
    const d = itemDraft(items[0], fieldMapFrom(items[0]), ALL);
    expect(d.fields.link).toBeUndefined();
    expect(d.fields.title).toBe('Item 1');
  });

  it('long text is cut to the limits, so one long item never costs the batch', () => {
    const long = 'é'.repeat(MAX_ITEM_CONTENT_BYTES);
    document.body.innerHTML =
      '<div>' + [1, 2, 3].map((i) => `<div class="c"><h3>T${i}</h3><p class="summary">${long}</p></div>`).join('') + '</div>';
    const { items } = detectPattern($('div.c h3'))!;
    const d = itemDraft(items[0], fieldMapFrom(items[0]), ALL);
    expect(utf8Bytes(d.content)).toBeLessThanOrEqual(MAX_ITEM_CONTENT_BYTES);
    expect(utf8Bytes(d.fields.summary!)).toBeLessThanOrEqual(MAX_ITEM_SUMMARY_BYTES);
  });
});
