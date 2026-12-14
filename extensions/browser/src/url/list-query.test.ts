/** @jest-environment node */
import { detectedQuery, MAX_QUERY_CHARS, SEARCH_QUERY_KEYS } from './list-query';

describe('detectedQuery', () => {
  it.each([
    ['https://papers.example.com/search?q=sea+otters&page=2', 'sea otters'],
    ['https://shop.example/list?Query=%20boots%20', 'boots'],
    ['https://video.example/results?search_query=otters', 'otters'],
    ['https://jobs.example/find?keywords=otters', 'otters'],
    // The first known key in key order, wherever it sits in the URL.
    ['https://x.example/?term=second&q=first', 'first'],
    // An empty known key is skipped for the next one.
    ['https://x.example/?q=&keywords=otters', 'otters'],
  ])('%s -> %s', (url, q) => {
    expect(detectedQuery(url)).toBe(q);
  });

  it.each([
    'https://papers.example.com/latest',
    'https://papers.example.com/latest?page=3&sort=new',
    'https://x.example/?q=%20%20',
    'https://x.example/#q=fragment-only',
    // Too broad to be search text: a session id, a key or token, a share body.
    'https://blog.example/?s=0f3a9c',
    'https://api.example/list?k=secret-key',
    'https://share.example/intent?text=hello',
  ])('none for %s', (url) => {
    expect(detectedQuery(url)).toBeUndefined();
  });

  it('a value past the limit is no query', () => {
    expect(detectedQuery(`https://x.example/?q=${'a'.repeat(MAX_QUERY_CHARS)}`)).toBe('a'.repeat(MAX_QUERY_CHARS));
    expect(detectedQuery(`https://x.example/?q=${'a'.repeat(MAX_QUERY_CHARS + 1)}`)).toBeUndefined();
  });

  it('the known keys', () => {
    expect(SEARCH_QUERY_KEYS).toEqual(['q', 'query', 'search', 'search_query', 'keywords', 'keyword', 'term']);
  });
});
