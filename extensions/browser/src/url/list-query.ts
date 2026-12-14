/**
 * The detected query of a list page (FR-24, S-18 `list.query`): the value
 * of the first known search parameter in the list URL's query string, in
 * the order of `SEARCH_QUERY_KEYS`, trimmed; none when the URL has none of
 * them, or only empty ones, or the value is past `MAX_QUERY_CHARS`. Read
 * from the URL alone: nothing on the page (a search box, a heading) is
 * consulted, so the page cannot supply it.
 */
import { codePoints } from '../models/selection-draft';

/**
 * Query keys that hold the search text on common search and listing pages,
 * matched case-insensitively. Page-number and sort keys (`p`, `page`,
 * `sort`) are not among them, nor keys too broad to be search text: `s`
 * (often a session id), `k` (often a key or token), `text` (share bodies).
 */
export const SEARCH_QUERY_KEYS = ['q', 'query', 'search', 'search_query', 'keywords', 'keyword', 'term'] as const;

/** Longest query kept, in code points; a longer value is not a search a person typed. */
export const MAX_QUERY_CHARS = 512;

/** The detected query of the list at `url`, or undefined. Throws TypeError on an unparsable URL. */
export function detectedQuery(url: string): string | undefined {
  const params = [...new URL(url).searchParams];
  for (const key of SEARCH_QUERY_KEYS) {
    const hit = params.find(([k, v]) => k.toLowerCase() === key && v.trim() !== '');
    if (!hit) continue;
    const q = hit[1].trim();
    return codePoints(q) <= MAX_QUERY_CHARS ? q : undefined;
  }
  return undefined;
}

const isSearchKey = (key: string) => (SEARCH_QUERY_KEYS as readonly string[]).includes(key.toLowerCase());

/**
 * `url` with the value of every known search parameter (`SEARCH_QUERY_KEYS`,
 * the detected query's among them) passed through `r`, the outbound text
 * redaction: the list URL and its pages carry the search text redacted as
 * `list.query` is. A value `r` changes is written back percent-encoded;
 * every other pair keeps its exact spelling and order, and a URL with
 * nothing to redact comes back byte for byte. Deterministic: the same URL
 * under the same rules gives the same result, so the list the server keys
 * on it stays the same list. Throws TypeError on an unparsable URL.
 */
export function redactQueryValues(url: string, r: (text: string) => string): string {
  const u = new URL(url);
  let changed = false;
  const pairs = u.search
    .slice(1)
    .split('&')
    .map((pair) => {
      const [entry] = [...new URLSearchParams(pair)];
      if (!entry || !isSearchKey(entry[0])) return pair;
      const out = r(entry[1]);
      if (out === entry[1]) return pair;
      changed = true;
      return `${pair.split('=', 1)[0]}=${encodeURIComponent(out)}`;
    });
  if (!changed) return url;
  u.search = `?${pairs.join('&')}`;
  return u.href;
}
