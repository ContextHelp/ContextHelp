import { REPO_PIPELINE, routePipeline } from './pipeline';

// The server's browser-history routing cases (internal/ambient/browserhistory
// TestRoutePipeline), url.generic read as "no pipeline": the extension then
// lets the server pick its default.
const SERVER_CASES: [string, string | undefined][] = [
  ['https://github.com/foo', 'url.repo'],
  ['https://www.github.com/foo', 'url.repo'],
  ['https://gitlab.com/foo', 'url.repo'],
  ['https://bitbucket.org/foo', 'url.repo'],
  ['https://example.com', undefined],
  ['https://news.ycombinator.com', undefined],
];

describe('routePipeline', () => {
  it.each(SERVER_CASES)('%s -> %s, as the server routes it', (url, want) => {
    expect(routePipeline(url)).toBe(want);
  });

  it('matches the host by suffix and case-insensitively, like the server', () => {
    expect(routePipeline('https://gist.GitHub.com/x')).toBe(REPO_PIPELINE);
    expect(routePipeline('https://notgithub.com/x')).toBe(REPO_PIPELINE);
  });

  it('looks at the host only, never the path or query', () => {
    expect(routePipeline('https://example.com/github.com')).toBeUndefined();
    expect(routePipeline('https://example.com/?u=gitlab.com')).toBeUndefined();
  });

  it('routes nothing for an unparsable URL', () => {
    expect(routePipeline('not a url')).toBeUndefined();
  });
});
