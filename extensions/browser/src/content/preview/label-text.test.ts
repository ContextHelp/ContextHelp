/**
 * The preview label's words: tier and fetch step names in plain words,
 * from one table; a name not in it is shown as the server or model gave it.
 */
import type { CapturePreviewResponse } from '../../api/types';
import { DEFAULT_PIPELINE, MAX_FETCHED_CHARS, STRATEGY_WORDS, ingestLabel, serverLabel, serverLabelUnchecked, strategyWords } from './label-text';

describe('strategy words', () => {
  it('names every tier the readable-page model reports and every fetch step a dry run can name', () => {
    expect(STRATEGY_WORDS).toEqual({
      selector: 'page section',
      readability: 'readable text',
      density: 'main text',
      body: 'whole page',
      url_fetcher: 'web page',
      github_repo_fetcher: 'GitHub repository',
    });
  });

  it.each(Object.entries(STRATEGY_WORDS))('%s reads as "%s"', (name, words) => {
    expect(strategyWords(name)).toBe(words);
  });

  it.each(['dropbox_fetcher', 'something_new', ''])('an unknown name (%j) is shown as is', (name) => {
    expect(strategyWords(name)).toBe(name);
  });

  it('a name from the object prototype is unknown too', () => {
    expect(strategyWords('toString')).toBe('toString');
    expect(strategyWords('__proto__')).toBe('__proto__');
  });
});

describe('ingestLabel', () => {
  it('pipeline, the tier in plain words, word count', () => {
    expect(ingestLabel({ pipeline: 'text.long', strategy: 'selector', words: 412 })).toBe(
      'Will be ingested · text.long · page section · ~412 words',
    );
  });

  it(`no pipeline named: "${DEFAULT_PIPELINE}"; one word is singular`, () => {
    expect(ingestLabel({ strategy: 'readability', words: 1 })).toBe('Will be ingested · default pipeline · readable text · ~1 word');
  });
});

describe('serverLabel', () => {
  const dryRun = (over: Partial<CapturePreviewResponse['fetched']> = {}): CapturePreviewResponse => ({
    pipeline: 'url.repo',
    strategy: 'github_repo_fetcher',
    fetched: { source: 'https://github.com/octo-labs/splitbrain', title: 'octo-labs/splitbrain', steps: [], ...over },
    word_estimate: 312,
  });

  it('the dry run: pipeline, fetch step in plain words, word estimate, what the server fetches', () => {
    expect(serverLabel(dryRun())).toBe(
      'Will be ingested · url.repo · GitHub repository · ~312 words · fetched by the server: octo-labs/splitbrain',
    );
  });

  it('no title: the source the server settled on', () => {
    expect(serverLabel(dryRun({ title: '' }))).toMatch(/fetched by the server: https:\/\/github\.com\/octo-labs\/splitbrain$/);
  });

  it('a long title is cut with an ellipsis', () => {
    const label = serverLabel(dryRun({ title: 'x'.repeat(1000) }));
    expect(label.endsWith(`: ${'x'.repeat(MAX_FETCHED_CHARS - 1)}…`)).toBe(true);
  });
});

describe('serverLabelUnchecked', () => {
  it('no dry run sent: the pipeline and that the server fetches the page, nothing it would have reported', () => {
    expect(serverLabelUnchecked('url.repo')).toBe('Will be ingested · url.repo · fetched by the server');
  });
});
