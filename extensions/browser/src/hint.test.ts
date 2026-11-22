import { activeToken, applySuggestion, isValidMention, parseHint, slugToMention } from './hint';

describe('isValidMention', () => {
  it.each(['@a.b', '@project.foo', '@a-b.c_d.e1'])('accepts %s', (m) => {
    expect(isValidMention(m)).toBe(true);
  });
  it.each(['@a', '@.a', '@a.', '@A.b', '@1a.b', 'a.b', '@a..b', '@a.b c', '@a.1b'])(
    'rejects %s',
    (m) => {
      expect(isValidMention(m)).toBe(false);
    },
  );
});

describe('parseHint', () => {
  it('splits on commas and whitespace', () => {
    expect(parseHint('foo, bar  baz,qux').hints).toEqual(['foo', 'bar', 'baz', 'qux']);
  });
  it('#x becomes hint x', () => {
    expect(parseHint('#x #y').hints).toEqual(['x', 'y']);
  });
  it('valid @a.b is a mention', () => {
    expect(parseHint('@a.b hello')).toEqual({ hints: ['hello'], mentions: ['@a.b'], invalid: [] });
  });
  it('invalid mention falls back to a plain hint and is reported', () => {
    expect(parseHint('@nodot')).toEqual({ hints: ['@nodot'], mentions: [], invalid: ['@nodot'] });
  });
  it('ignores empty input and a bare #', () => {
    expect(parseHint('  , # ')).toEqual({ hints: [], mentions: [], invalid: [] });
  });
});

describe('literal @ (escape and non-mention forms)', () => {
  it('\\@foo is the literal hint @foo: no mention, no warning', () => {
    expect(parseHint('\\@foo')).toEqual({ hints: ['@foo'], mentions: [], invalid: [] });
  });
  it('\\@a.b is a literal hint, never a mention', () => {
    expect(parseHint('\\@acme.corp')).toEqual({ hints: ['@acme.corp'], mentions: [], invalid: [] });
  });
  it('disambiguates mention, literal and invalid in one input', () => {
    expect(parseHint('@a.b \\@a.b @nodot x')).toEqual({
      hints: ['@a.b', '@nodot', 'x'],
      mentions: ['@a.b'],
      invalid: ['@nodot'],
    });
  });
  it('an email is a plain hint without a warning', () => {
    expect(parseHint('jo@acme.com')).toEqual({ hints: ['jo@acme.com'], mentions: [], invalid: [] });
  });
  it('#@foo is the literal hint @foo (tag suggestion form)', () => {
    expect(parseHint('#@foo')).toEqual({ hints: ['@foo'], mentions: [], invalid: [] });
  });
  it('only a leading backslash escapes', () => {
    expect(parseHint('a\\@b.c')).toEqual({ hints: ['a\\@b.c'], mentions: [], invalid: [] });
  });
  it('autocomplete does not trigger after \\@', () => {
    expect(activeToken('\\@fo', 4)).toBeNull();
    expect(activeToken('x \\@', 4)).toBeNull();
  });
});

describe('activeToken', () => {
  it('finds @ and # tokens at the caret', () => {
    expect(activeToken('see @pro', 8)).toEqual({ sigil: '@', query: 'pro', start: 4, end: 8 });
    expect(activeToken('a, #ta', 6)).toEqual({ sigil: '#', query: 'ta', start: 3, end: 6 });
  });
  it('matches a bare sigil', () => {
    expect(activeToken('@', 1)).toEqual({ sigil: '@', query: '', start: 0, end: 1 });
  });
  it('only considers text before the caret', () => {
    expect(activeToken('@abc def', 4)).toEqual({ sigil: '@', query: 'abc', start: 0, end: 4 });
    expect(activeToken('@abc def', 8)).toBeNull();
  });
  it('ignores sigils inside words', () => {
    expect(activeToken('mail@host', 9)).toBeNull();
  });
  it('is null for plain text', () => {
    expect(activeToken('hello', 5)).toBeNull();
  });
});

describe('applySuggestion', () => {
  it('replaces the token and appends a space', () => {
    const t = activeToken('x @pro', 6)!;
    expect(applySuggestion('x @pro', t, '@project.foo')).toEqual({
      text: 'x @project.foo ',
      caret: 15,
    });
  });
  it('keeps the tail and does not double the space', () => {
    const t = activeToken('@pr rest', 3)!;
    expect(applySuggestion('@pr rest', t, '@project.foo')).toEqual({
      text: '@project.foo rest',
      caret: 13,
    });
  });
});

describe('slugToMention', () => {
  it.each([
    ['project/foo', '@project.foo'],
    ['project.foo', '@project.foo'],
    ['@project.foo', '@project.foo'],
  ])('%s -> %s', (slug, want) => {
    expect(slugToMention(slug)).toBe(want);
  });
});
