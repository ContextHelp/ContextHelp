import { originMatchPattern } from '@exo/permissions';

/**
 * Match pattern for the server origin, or null for an invalid / non-http(s)
 * URL. Firefox match patterns do not support ports, so the port is dropped
 * there (the grant then covers every port on the host).
 */
export function serverPattern(url: string, ua: string = navigator.userAgent): string | null {
  try {
    return originMatchPattern(url, /Firefox\//.test(ua) ? { port: 'drop' } : undefined);
  } catch {
    return null;
  }
}
