// Which ctxt server URLs the extension may talk to. Pure: loaded by Node
// from exo.config.ts (build-time default) and by the bundle (saved setting).
// Keep this file to erasable TypeScript.

export type ServerUrlCheck = { ok: true; url: string } | { ok: false; reason: string };

/** localhost, *.localhost, 127.0.0.0/8 or [::1] (a URL's `hostname`). */
export function isLoopbackHost(hostname: string): boolean {
  const h = hostname.toLowerCase();
  if (h === 'localhost' || h.endsWith('.localhost') || h === '[::1]') return true;
  const m = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(h);
  return m !== null && m[1] === '127' && m.slice(2).every((o) => Number(o) <= 255);
}

/**
 * Validate a server URL: https anywhere, plain http only on loopback.
 * On success `url` is trimmed, without trailing slashes.
 */
export function checkServerUrl(raw: string): ServerUrlCheck {
  const trimmed = raw.trim();
  let u: URL;
  try {
    u = new URL(trimmed);
  } catch {
    return { ok: false, reason: 'not an absolute URL' };
  }
  if (u.protocol === 'http:') {
    if (!isLoopbackHost(u.hostname)) {
      return { ok: false, reason: 'use https; plain http is allowed only for localhost' };
    }
  } else if (u.protocol !== 'https:') {
    return { ok: false, reason: `use https, not ${u.protocol.replace(':', '')}` };
  }
  return { ok: true, url: trimmed.replace(/\/+$/, '') };
}

/** The saved server if it passes `checkServerUrl`, else `fallback`. */
export function effectiveServer(saved: string | undefined, fallback: string): string {
  const r = checkServerUrl(saved ?? '');
  return r.ok ? r.url : fallback;
}
