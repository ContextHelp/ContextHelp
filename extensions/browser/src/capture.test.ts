import { buildAnalyzeRequest } from './capture';

const base = { captureUrl: 'https://a.test/p', title: 'T', hint: '', note: '', profile: '' };

describe('buildAnalyzeRequest', () => {
  it('builds the minimal body', () => {
    expect(buildAnalyzeRequest(base, 'k')).toEqual({
      content: 'https://a.test/p',
      type: 'url',
      source: 'browser-extension',
      source_title: 'T',
      idempotency_key: 'k',
    });
  });
  it('includes parsed hints, mentions, profile and note', () => {
    const r = buildAnalyzeRequest(
      { ...base, hint: '@a.b #x word', note: ' n ', profile: 'work' },
      'k',
    );
    expect(r).toMatchObject({
      hints: ['x', 'word'],
      mentions: ['@a.b'],
      profile: 'work',
      note: 'n',
    });
  });
  it('sends an escaped @ as a literal hint, never a mention', () => {
    const r = buildAnalyzeRequest({ ...base, hint: '\\@acme.corp jo@acme.com' }, 'k');
    expect(r.hints).toEqual(['@acme.corp', 'jo@acme.com']);
    expect(r.mentions).toBeUndefined();
  });
  it('never sends suggestion feedback', () => {
    const r = buildAnalyzeRequest(
      { ...base, hint: '@a.b #x', note: 'n', profile: 'work' },
      'k',
    );
    expect(r).not.toHaveProperty('suggestions_feedback');
  });
});
