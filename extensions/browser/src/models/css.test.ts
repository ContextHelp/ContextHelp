import { cssEscape, mapIdentifiers } from './css';

describe('cssEscape', () => {
  it.each([
    ['plain', 'plain'],
    ['a.b@c', 'a\\.b\\@c'],
    ['1st', '\\31 st'],
    ['-1', '-\\31 '],
    ['-', '\\-'],
    ['<IP>', '\\<IP\\>'],
    ['é', 'é'],
  ])('%j as %j', (value, escaped) => {
    expect(cssEscape(value)).toBe(escaped);
  });
});

describe('mapIdentifiers', () => {
  const upper = (s: string) => s.toUpperCase();

  it('hands each identifier over unescaped, escapes are undone', () => {
    const seen: string[] = [];
    mapIdentifiers('section#a\\.b\\@c > a.x\\31 y:nth-of-type(2)', (s) => (seen.push(s), s));
    expect(seen).toEqual(['section', 'a.b@c', 'a', 'x1y', 'nth-of-type', '2']);
  });

  it('keeps an unchanged identifier exactly as written', () => {
    const sel = 'div#\\31 23.a\\:b > p:nth-of-type(3)';
    expect(mapIdentifiers(sel, (s) => s)).toBe(sel);
  });

  it('escapes a changed identifier; the punctuation between stays', () => {
    expect(mapIdentifiers('div#a\\.b > p.c', upper)).toBe('DIV#A\\.B > P.C');
    expect(mapIdentifiers('a.b', () => '<X>')).toBe('\\<X\\>.\\<X\\>');
  });

  it('keeps a lone trailing backslash as written', () => {
    expect(mapIdentifiers('a\\', (s) => s)).toBe('a\\');
  });
});
