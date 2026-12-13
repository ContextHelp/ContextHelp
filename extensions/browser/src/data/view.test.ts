import { invalidationFor } from './provider';
import { keys, knowledgeKey } from './keys';
import { toObjectSummary } from './view';
import { object } from './testing/fake-source';

describe('toObjectSummary', () => {
  it('titles a row by first summary line, then source, then id', () => {
    expect(toObjectSummary(object('a', { summaries: ['  ', 'Line one\nline two'] })).title).toBe('Line one');
    expect(toObjectSummary(object('a', { summaries: [], source: 'https://x.test' })).title).toBe('https://x.test');
    expect(toObjectSummary(object('a', { summaries: undefined })).title).toBe('a');
  });

  it('carries type, date, tags and reason', () => {
    const row = toObjectSummary(
      object('a', { subtype: 'paper', tags: [{ label: 'ml' }], updated_at: '2026-11-05T00:00:00Z' }),
      'same source',
    );
    expect(row).toMatchObject({ type: 'paper', date: '2026-11-05T00:00:00Z', tags: ['ml'], reason: 'same source' });
  });
});

describe('invalidationFor', () => {
  it.each([
    ['object.ingested', [knowledgeKey, keys.pages()]],
    ['object.updated', [knowledgeKey, keys.pages()]],
    ['job.completed', [keys.jobs(), keys.captures()]],
    ['job.failed', [keys.jobs(), keys.captures()]],
    ['resync', [knowledgeKey, keys.pages(), keys.jobs(), keys.captures()]],
  ] as const)('%s', (kind, expected) => {
    expect(invalidationFor({ kind })).toEqual(expected);
  });

  it('a job event refreshes the server recent list too (same prefix)', () => {
    expect(keys.recentCaptures().slice(0, 2)).toEqual([...keys.captures()]);
  });

  it('a knowledge event covers every profile scope', () => {
    expect(keys.search('work', 'q', {}).slice(0, 2)).toEqual([...knowledgeKey]);
  });
});
