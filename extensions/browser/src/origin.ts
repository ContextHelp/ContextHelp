import { BROWSER } from './env/build';
import { hostPattern } from './env/definitions.ts';

/**
 * Match pattern for the server origin on this build's browser, or null for
 * an invalid / non-http(s) URL. The browser is a build-time constant, so
 * the grant request and the grant check use the same pattern.
 */
export function serverPattern(url: string): string | null {
  try {
    return hostPattern(url, BROWSER);
  } catch {
    return null;
  }
}
