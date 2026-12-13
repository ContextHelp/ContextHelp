/**
 * @jest-environment node
 */
// Node environment: Node's global WebCrypto provides crypto.subtle, the
// API the extension runtime uses; jsdom ships none.
import {
  TRACKING_QUERY_KEYS,
  fingerprint,
  hasCredentialQueryKey,
  isCapturable,
  isCredentialQueryKey,
  normalizeUrl,
  sourceKey,
} from './normalize';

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
    // ADR-081 trailing_slash: /a and /a/ are one URL; a single trailing
    // slash goes on non-root paths, the root keeps its "/".
    ['strips a trailing slash', 'https://a.test/dir/', 'https://a.test/dir'],
    ['strips a nested trailing slash', 'https://a.test/a/b/', 'https://a.test/a/b'],
    ['strips only one trailing slash', 'https://a.test/dir//', 'https://a.test/dir/'],
    ['strips the slash before a query', 'https://a.test/dir/?x=1#f', 'https://a.test/dir?x=1'],
    ['strips the slash after a port', 'http://a.test:8080/dir/', 'http://a.test:8080/dir'],
    ['does not add a trailing slash', 'https://a.test/dir', 'https://a.test/dir'],
    ['root path is always "/"', 'https://A.test', 'https://a.test/'],
    ['keeps the root slash', 'https://a.test/', 'https://a.test/'],
    ['keeps the root slash before a query', 'https://a.test/?q=1', 'https://a.test/?q=1'],
    ['root "//" loses one slash only', 'https://a.test//', 'https://a.test/'],
    // WHATWG URL serializes IDN hosts as punycode (A-label); pinned so
    // the key matches whatever the browser reports for the same tab.
    ['IDN host becomes punycode', 'https://BÜCHER.example/ä', 'https://xn--bcher-kva.example/%C3%A4'],
    ['punycode host is stable', 'https://xn--bcher-kva.example/', 'https://xn--bcher-kva.example/'],
    ['leaves a clean URL alone', 'https://a.test/p?x=1', 'https://a.test/p?x=1'],
    ['drops user and password', 'https://u:p@example.com/a?x=1#f', 'https://example.com/a?x=1'],
    ['drops a bare user', 'https://alice@a.test/doc', 'https://a.test/doc'],
    ['drops an empty user with a password', 'https://:secret@a.test/', 'https://a.test/'],
    ['drops the host trailing dot', 'https://Example.COM./p', 'https://example.com/p'],
    ['drops the trailing dot before a port', 'http://a.test.:8080/p', 'http://a.test:8080/p'],
  ])('%s', (_name, input, want) => {
    expect(normalizeUrl(input)).toBe(want);
  });

  it('tracking list is the ADR-081 list', () => {
    expect([...TRACKING_QUERY_KEYS]).toEqual([
      'utm_*',
      'fbclid',
      'gclid',
      'dclid',
      'msclkid',
      'mc_cid',
      'mc_eid',
      'igshid',
      '_hsenc',
      '_hsmi',
      'ref_src',
    ]);
  });

  it.each(TRACKING_QUERY_KEYS.map((k) => k.replace('*', 'source')))('strips %s', (key) => {
    expect(normalizeUrl(`https://a.test/p?a=1&${key}=v&b=2`)).toBe('https://a.test/p?a=1&b=2');
    expect(normalizeUrl(`https://a.test/p?${key.toUpperCase()}=v`)).toBe('https://a.test/p');
  });

  it.each(['token=t', 'sig=s', 'code=c', 'X-Amz-Signature=x'])('keeps credential-shaped %s', (pair) => {
    expect(normalizeUrl(`https://a.test/p?${pair}&utm_source=x`)).toBe(`https://a.test/p?${pair}`);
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

  it.each(['page', 'selection', 'element'] as const)('%s key: /a and /a/ are one source', async (kind) => {
    const a = await sourceKey(kind, 'https://a.test/docs?id=1', 'd');
    const b = await sourceKey(kind, 'https://a.test/docs/?id=1', 'd');
    expect(b).toBe(a);
  });

  it.each(['page', 'selection', 'element'] as const)('%s key carries no userinfo', async (kind) => {
    const key = await sourceKey(kind, 'https://u:p@a.test/p?id=1', 'd');
    expect(key.startsWith('https://a.test/p?id=1')).toBe(true);
    expect(key).not.toMatch(/u:p|@/);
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

describe('isCredentialQueryKey', () => {
  it.each([
    'token',
    'key',
    'code',
    'session',
    'sig',
    'password',
    'auth',
    'X-Amz-Signature',
    'X-Amz-Credential',
    'X-Amz-Security-Token',
    'x-amz-date',
    'X-Goog-Signature',
    'X-Goog-Credential',
    'Signature',
    'TOKEN',
    'Sig',
    'PassWord',
  ])('flags %s', (k) => {
    expect(isCredentialQueryKey(k)).toBe(true);
  });

  it.each(['', 'q', 'id', 'tokens', 'apikey', 'keyword', 'author', 'signal', 'X-Amz', 'x-amzdate', 'X-Goog', 'signatures', 'utm_source'])(
    'passes %s',
    (k) => {
      expect(isCredentialQueryKey(k)).toBe(false);
    },
  );
});

describe('hasCredentialQueryKey', () => {
  it.each([
    'https://a.test/p?token=abc',
    'https://a.test/p?q=1&Session=s',
    'https://a.test/p?x=1&code',
    'https://a.test/p?%73ig=v',
    'https://bucket.s3.amazonaws.com/o?X-Amz-Algorithm=AWS4&X-Amz-Signature=f',
    'https://a.test/p?auth=1#frag',
  ])('flags %s', (u) => {
    expect(hasCredentialQueryKey(u)).toBe(true);
  });

  it.each([
    'https://a.test/p',
    'https://a.test/p?q=token',
    'https://a.test/p?id=7&utm_source=x',
    'https://a.test/p#token=abc',
    'https://u:p@a.test/p',
  ])('passes %s', (u) => {
    expect(hasCredentialQueryKey(u)).toBe(false);
  });

  it('throws on an unparsable URL', () => {
    expect(() => hasCredentialQueryKey('not a url')).toThrow();
  });
});
