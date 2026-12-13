/**
 * @jest-environment node
 */
// Node environment: Node's global WebCrypto provides crypto.subtle, the
// API the extension runtime uses; jsdom ships none.
import { fingerprint, isCapturable, normalizeUrl, sourceKey } from './normalize';

// Reference SHA-256 hex digests (UTF-8 input), computed outside the code
// under test.
const SHA256: Record<string, string> = {
  'héllo': '3c48591d8d098a4538f5e013dfcf406e948eac4d3277b10bf614e295d6068179',
  'quoted passage': '9b1eafcb270f5b336de68568907ec65c89f8fba3ea69ca8fff3c0edbcae240fe',
  'main > article:nth-of-type(2)':
    '2ee71c5a52722cf57a416066db648055279dd12bb79543051c0c389d689b6856',
};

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

describe('normalizeUrl', () => {
  it.each([
    ['lowercases scheme and host', 'HTTPS://Example.COM/Path', 'https://example.com/Path'],
    ['drops default port 80', 'http://a.test:80/p', 'http://a.test/p'],
    ['drops default port 443', 'https://a.test:443/p', 'https://a.test/p'],
    ['keeps port 8080', 'http://a.test:8080/p', 'http://a.test:8080/p'],
    ['keeps non-default port on https', 'https://a.test:80/p', 'https://a.test:80/p'],
    ['strips the fragment', 'https://a.test/p#section', 'https://a.test/p'],
    ['strips an empty fragment', 'https://a.test/p#', 'https://a.test/p'],
    [
      'strips utm_* in any case, keeps others in order',
      'https://a.test/p?id=3&utm_source=x&UTM_Medium=y&q=a',
      'https://a.test/p?id=3&q=a',
    ],
    [
      'strips fbclid and gclid',
      'https://a.test/p?fbclid=F&a=1&gclid=G&b=2',
      'https://a.test/p?a=1&b=2',
    ],
    ['drops "?" when only tracking params existed', 'https://a.test/p?utm_campaign=z#h', 'https://a.test/p'],
    [
      'keeps remaining query bytes as written',
      'https://a.test/p?q=a%20b&r=c+d&s=%7E&flag',
      'https://a.test/p?q=a%20b&r=c+d&s=%7E&flag',
    ],
    [
      'keeps repeated keys and their order',
      'https://a.test/p?b=2&a=1&b=1',
      'https://a.test/p?b=2&a=1&b=1',
    ],
    [
      'does not strip keys that merely contain utm',
      'https://a.test/?autm_x=1&myutm_y=2&utm=3',
      'https://a.test/?autm_x=1&myutm_y=2&utm=3',
    ],
    ['matches encoded tracking keys', 'https://a.test/p?utm%5Fsource=x&k=v', 'https://a.test/p?k=v'],
    ['keeps a trailing slash', 'https://a.test/dir/', 'https://a.test/dir/'],
    ['does not add a trailing slash', 'https://a.test/dir', 'https://a.test/dir'],
    ['root path is always "/"', 'https://A.test', 'https://a.test/'],
    // WHATWG URL serializes IDN hosts as punycode (A-label); pinned so
    // the key matches whatever the browser reports for the same tab.
    ['IDN host becomes punycode', 'https://BÜCHER.example/ä', 'https://xn--bcher-kva.example/%C3%A4'],
    ['punycode host is stable', 'https://xn--bcher-kva.example/', 'https://xn--bcher-kva.example/'],
    ['leaves a clean URL alone', 'https://a.test/p?x=1', 'https://a.test/p?x=1'],
  ])('%s', (_name, input, want) => {
    expect(normalizeUrl(input)).toBe(want);
  });

  it('is idempotent', () => {
    const once = normalizeUrl('HTTP://BÜCHER.example:80/a/?utm_x=1&q=a%20b#f');
    expect(normalizeUrl(once)).toBe(once);
  });

  it('throws on an unparsable URL', () => {
    expect(() => normalizeUrl('not a url')).toThrow();
  });
});

describe('fingerprint', () => {
  it('is the SHA-256 hex of the payload', async () => {
    await expect(fingerprint('')).resolves.toBe(
      'e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855',
    );
    await expect(fingerprint('héllo')).resolves.toBe(SHA256['héllo']);
  });
});

describe('sourceKey', () => {
  const raw = 'HTTPS://A.test:443/p?utm_source=x&id=1#frag';
  const url = 'https://a.test/p?id=1';

  it('page key is the normalized URL', async () => {
    await expect(sourceKey('page', raw)).resolves.toBe(url);
  });

  it('page key ignores a discriminator', async () => {
    await expect(sourceKey('page', raw, 'ignored')).resolves.toBe(url);
  });

  it('selection key appends the first 16 hex of SHA-256(text)', async () => {
    const text = 'quoted passage';
    await expect(sourceKey('selection', raw, text)).resolves.toBe(
      `${url}#sel:${SHA256[text].slice(0, 16)}`,
    );
  });

  it('element key appends the first 16 hex of SHA-256(selector)', async () => {
    const sel = 'main > article:nth-of-type(2)';
    await expect(sourceKey('element', raw, sel)).resolves.toBe(
      `${url}#el:${SHA256[sel].slice(0, 16)}`,
    );
  });

  it('is stable across URL spellings of the same page', async () => {
    const a = await sourceKey('selection', raw, 't');
    const b = await sourceKey('selection', 'https://a.test/p?id=1&gclid=z', 't');
    expect(a).toBe(b);
  });

  it('pins a known value', async () => {
    // SHA-256("abc") = ba7816bf8f01cfea…
    await expect(sourceKey('element', 'https://a.test/', 'abc')).resolves.toBe(
      'https://a.test/#el:ba7816bf8f01cfea',
    );
  });

  it('differs by kind and by discriminator', async () => {
    const keys = await Promise.all([
      sourceKey('selection', url, 'x'),
      sourceKey('element', url, 'x'),
      sourceKey('selection', url, 'y'),
    ]);
    expect(new Set(keys).size).toBe(3);
  });

  it.each(['selection', 'element'] as const)('%s requires a discriminator', async (kind) => {
    await expect(sourceKey(kind, url)).rejects.toThrow(/discriminator/);
  });
});
