import { hasCredentialQueryKey } from '../url/normalize';

/** The server pipeline that fetches a repository itself; its captures carry no page content (FR-6). */
export const REPO_PIPELINE = 'url.repo';

const REPO_HOSTS = ['github.com', 'gitlab.com', 'bitbucket.org'] as const;

/**
 * The pipeline the server's browser-history routing picks for `url`:
 * url.repo for a code host (host suffix, as the server matches it),
 * otherwise none, so the server applies its default for the capture kind.
 */
export function routePipeline(url: string): string | undefined {
  let host: string;
  try {
    host = new URL(url).host.toLowerCase();
  } catch {
    return undefined;
  }
  return REPO_HOSTS.some((h) => host.endsWith(h)) ? REPO_PIPELINE : undefined;
}

/**
 * The repository root of a code-host URL, `https://host/owner/repo`: no
 * query, fragment, credentials, port or deeper path. Null when `url` is
 * not on a code host, names no repository, or is credential-shaped (a
 * user name or password, a credential query key): such a URL is not
 * sent at all.
 */
export function repoRoot(url: string): string | null {
  if (routePipeline(url) !== REPO_PIPELINE) return null;
  let u: URL;
  try {
    u = new URL(url);
    if (u.username !== '' || u.password !== '' || hasCredentialQueryKey(url)) return null;
  } catch {
    return null;
  }
  const [owner, repo] = u.pathname.split('/').filter((p) => p !== '');
  if (!owner || !repo) return null;
  return `https://${u.hostname.toLowerCase()}/${owner}/${repo}`;
}
