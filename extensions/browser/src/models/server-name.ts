/**
 * The saved server's host, with the port when set.
 * An address that is no URL ("example.com:8080") is named by what is left
 * once a scheme, credentials, path, query and fragment are cut, so neither
 * credentials nor a token in the query ever reach a page; null when no host
 * is left.
 */
function hostName(url: string): string | null {
  const raw = url.trim();
  try {
    const host = new URL(raw).host;
    if (host) return host;
  } catch {
    // Not a URL: named from the text below.
  }
  const rest = raw.replace(/^[a-z][a-z0-9+.-]*:\/\//i, '').split(/[/?#]/)[0] ?? '';
  return rest.slice(rest.lastIndexOf('@') + 1).trim() || null;
}

/**
 * What the extension names a saved server by, wherever it shows (the
 * header pill, Saving to, the Servers summary): the instance name set on
 * the Servers page; the host while none is set (empty, `unnamed` (the
 * install default, also what a cleared name field saves) or unreadable:
 * null). Null when no host is left: a name with no server behind it names
 * nothing.
 */
export function serverName(url: string, name: string | null, unnamed: string): string | null {
  const host = hostName(url);
  if (host === null) return null;
  const label = name?.trim() ?? '';
  return label && label !== unnamed ? label : host;
}
