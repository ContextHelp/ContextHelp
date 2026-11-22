import { isCapturable, sanitizeUrl } from './url';

describe('isCapturable', () => {
  it.each(['http://a.test/', 'https://a.test/x?y=1'])('accepts %s', (u) => {
    expect(isCapturable(u)).toBe(true);
  });
  it.each([
    undefined,
    '',
    'chrome://extensions',
    'about:blank',
    'file:///etc/hosts',
    'ftp://a.test/',
    'not a url',
    'chrome-extension://abc/popup.html',
  ])('rejects %s', (u) => {
    expect(isCapturable(u)).toBe(false);
  });
});

describe('sanitizeUrl', () => {
  it('strips the fragment', () => {
    expect(sanitizeUrl('https://a.test/p#section')).toBe('https://a.test/p');
  });
  it('strips utm_* params, any case, keeps the others', () => {
    expect(sanitizeUrl('https://a.test/p?id=3&utm_source=x&UTM_Medium=y&q=a%20b')).toBe(
      'https://a.test/p?id=3&q=a+b',
    );
  });
  it('drops the "?" when only tracking params existed', () => {
    expect(sanitizeUrl('https://a.test/p?utm_campaign=z#h')).toBe('https://a.test/p');
  });
  it('leaves a clean URL alone', () => {
    expect(sanitizeUrl('https://a.test/p?x=1')).toBe('https://a.test/p?x=1');
  });
  it('does not strip params that merely contain utm', () => {
    expect(sanitizeUrl('https://a.test/?autm_x=1&myutm_y=2')).toBe(
      'https://a.test/?autm_x=1&myutm_y=2',
    );
  });
});
