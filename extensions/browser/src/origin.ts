import { hostPattern } from './env/definitions.ts';

/** Match pattern for the server origin, or null for an invalid / non-http(s) URL. */
export function serverPattern(url: string): string | null {
  try {
    return hostPattern(url);
  } catch {
    return null;
  }
}
