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
