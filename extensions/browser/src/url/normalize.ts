/** Query keys dropped before a URL is keyed or leaves the browser. */
const TRACKING_KEY = /^(utm_.*|fbclid|gclid)$/i;

export type SourceKind = 'page' | 'selection' | 'element';

const KEY_SUFFIX: Record<Exclude<SourceKind, 'page'>, string> = {
  selection: '#sel:',
  element: '#el:',
};

/**
 * Only http(s) pages can be captured. Loopback is not special-cased here:
 * the server decides what it will fetch.
 */
export function isCapturable(raw: string | undefined): raw is string {
  if (!raw) return false;
  try {
    const { protocol } = new URL(raw);
    return protocol === 'http:' || protocol === 'https:';
  } catch {
    return false;
  }
}

/**
 * Canonical page URL: WHATWG parsing lowercases scheme and host, encodes
 * IDN hosts as punycode and drops default ports; on top of that the
 * fragment and tracking params go. Surviving query pairs keep their order
 * and exact spelling; the path, trailing slash included, is untouched.
 * Throws TypeError on an unparsable URL.
 */
export function normalizeUrl(raw: string): string {
  const url = new URL(raw);
  url.hash = '';
  const kept = url.search
    .slice(1)
    .split('&')
    .filter((pair) => pair !== '' && !TRACKING_KEY.test(queryKey(pair)));
  url.search = kept.length ? `?${kept.join('&')}` : '';
  return url.href;
}

function queryKey(pair: string): string {
  const key = pair.split('=', 1)[0].replace(/\+/g, ' ');
  try {
    return decodeURIComponent(key);
  } catch {
    return key;
  }
}

/** SHA-256 hex of the payload's UTF-8 bytes. */
export async function fingerprint(payload: string): Promise<string> {
  const digest = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(payload));
  return Array.from(new Uint8Array(digest), (b) => b.toString(16).padStart(2, '0')).join('');
}

/**
 * Stable identity of a capture source. page: the normalized URL;
 * selection/element: that URL plus a 16-hex SHA-256 prefix of the
 * selected text or the element selector.
 */
export async function sourceKey(
  kind: SourceKind,
  url: string,
  discriminator?: string,
): Promise<string> {
  const base = normalizeUrl(url);
  if (kind === 'page') return base;
  if (discriminator === undefined) {
    throw new Error(`sourceKey: ${kind} needs a discriminator`);
  }
  const hash = await fingerprint(discriminator);
  return base + KEY_SUFFIX[kind] + hash.slice(0, 16);
}
