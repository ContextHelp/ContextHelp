import { target } from '@exo/cli/env';
import { hostPattern } from './env/definitions.ts';

/**
 * Match pattern for the server origin, or null for an invalid / non-http(s)
 * URL. The browser is a build-time constant: Firefox match patterns do not
 * support ports, so the Firefox build drops it (the grant then covers every
 * port on the host).
 */
export function serverPattern(url: string): string | null {
  try {
    return hostPattern(url, target.browser === 'firefox' ? 'firefox' : 'chrome');
  } catch {
    return null;
  }
}
