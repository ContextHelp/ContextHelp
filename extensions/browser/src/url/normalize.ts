/**
 * Tracking query keys dropped before a URL is keyed or leaves the
 * browser: the strip_tracking list of ADR-081 (capture URL hygiene),
 * matched case-insensitively. A trailing `*` is a prefix match.
 */
export const TRACKING_QUERY_KEYS = [
  'utm_*',
  'fbclid',
  'gclid',
  'dclid',
  'msclkid',
  'mc_cid',
  'mc_eid',
  'igshid',
  '_hsenc',
  '_hsmi',
  'ref_src',
] as const;

const TRACKING_KEY = keyPattern(TRACKING_QUERY_KEYS);

/**
 * Credential-shaped query keys: ADR-081 credential_query_key (token, key,
 * code, session) plus sig, signature, password, auth and signed-URL
 * X-Amz-* (S3) and X-Goog-* (Cloud Storage) params.
 * Exact key match, case-insensitive. Lookups skip such URLs entirely
 * (ADR-092 rule 8); captures keep the query as posted.
 */
const CREDENTIAL_KEY = keyPattern([
  'token',
  'key',
  'code',
  'session',
  'sig',
  'password',
  'auth',
  'signature',
  'x-amz-*',
  'x-goog-*',
]);

/** Keys are plain [a-z_-] names; a trailing `*` is a prefix glob. */
function keyPattern(keys: readonly string[]): RegExp {
  const alts = keys.map((k) => (k.endsWith('*') ? `${k.slice(0, -1)}.*` : k));
  return new RegExp(`^(?:${alts.join('|')})$`, 'i');
}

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
 * userinfo (user:pass@), the host's trailing dot, the fragment and
 * tracking params go. Surviving query pairs keep their order and exact
 * spelling. Path: ADR-081 trailing_slash, so /a and /a/ are one URL; a
 * single trailing slash is stripped on non-root paths, the root stays
 * "/". Throws TypeError on an unparsable URL.
 */
export function normalizeUrl(raw: string): string {
  const url = new URL(raw);
  url.username = '';
  url.password = '';
  if (url.hostname.endsWith('.')) url.hostname = url.hostname.slice(0, -1);
  if (url.pathname.length > 1 && url.pathname.endsWith('/')) {
    url.pathname = url.pathname.slice(0, -1);
  }
  url.hash = '';
  const kept = queryPairs(url).filter((pair) => !TRACKING_KEY.test(queryKey(pair)));
  url.search = kept.length ? `?${kept.join('&')}` : '';
  return url.href;
}

/** True when the query key names a credential (see CREDENTIAL_KEY). */
export function isCredentialQueryKey(key: string): boolean {
  return CREDENTIAL_KEY.test(key);
}

/**
 * True when any query key of the URL is credential-shaped. The fragment
 * is not inspected: it never leaves the browser. Throws TypeError on an
 * unparsable URL.
 */
export function hasCredentialQueryKey(raw: string): boolean {
  return queryPairs(new URL(raw)).some((pair) => isCredentialQueryKey(queryKey(pair)));
}

function queryPairs(url: URL): string[] {
  return url.search
    .slice(1)
    .split('&')
    .filter((pair) => pair !== '');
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
