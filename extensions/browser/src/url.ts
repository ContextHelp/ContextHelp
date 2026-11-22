/** Query parameters dropped before a URL leaves the browser. */
const TRACKING_PARAM = /^utm_/i;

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
 * Canonical form sent to the server: no fragment, no utm_* params. Other
 * params (and their order) are left untouched.
 */
export function sanitizeUrl(raw: string): string {
  const url = new URL(raw);
  url.hash = '';
  for (const key of [...url.searchParams.keys()]) {
    if (TRACKING_PARAM.test(key)) url.searchParams.delete(key);
  }
  // URLSearchParams re-serializes the whole query; keep "?" off when empty.
  return url.toString().replace(/\?$/, '');
}
