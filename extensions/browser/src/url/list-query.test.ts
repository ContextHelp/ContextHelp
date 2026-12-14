/** @jest-environment node */
import { detectedQuery, MAX_QUERY_CHARS, redactQueryValues, SEARCH_QUERY_KEYS } from './list-query';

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

describe('redactQueryValues', () => {
  const GH = 'ghp_' + 'e'.repeat(36);
  const r = (t: string) => t.replaceAll(GH, '[GITHUB_PAT_REDACTED]');

  it('redacts the value of every known search key; other pairs keep their exact spelling and order', () => {
    expect(redactQueryValues(`https://x.example/s?page=2&q=${GH}%20otters&sort=new&Keywords=${GH}`, r)).toBe(
      'https://x.example/s?page=2&q=%5BGITHUB_PAT_REDACTED%5D%20otters&sort=new&Keywords=%5BGITHUB_PAT_REDACTED%5D',
    );
  });

  it('decodes + and percent escapes before redacting', () => {
    expect(redactQueryValues(`https://x.example/s?q=a+${GH}`, r)).toBe('https://x.example/s?q=a%20%5BGITHUB_PAT_REDACTED%5D');
    expect(redactQueryValues(`https://x.example/s?q=${encodeURIComponent(GH)}`, r)).toBe('https://x.example/s?q=%5BGITHUB_PAT_REDACTED%5D');
  });

  it('a value past the detected-query limit is redacted too', () => {
    const long = `${'a'.repeat(MAX_QUERY_CHARS)} ${GH}`;
    expect(redactQueryValues(`https://x.example/s?q=${encodeURIComponent(long)}`, r)).not.toContain(GH);
  });

  it.each([
    'https://papers.example.com/search?q=sea+otters&page=2',
    'https://papers.example.com/latest',
    `https://x.example/s?k=${GH}`,
  ])('nothing to redact: %s comes back byte for byte', (url) => {
    expect(redactQueryValues(url, r)).toBe(url);
  });

  it('the identity redactor (redaction off) changes nothing', () => {
    const url = `https://x.example/s?q=${GH}`;
    expect(redactQueryValues(url, (t) => t)).toBe(url);
  });
});
