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
