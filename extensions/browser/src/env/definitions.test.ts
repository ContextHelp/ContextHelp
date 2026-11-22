import {
  CUSTOM_SERVER_HOSTS,
  MODES,
  hostAccess,
  effectiveServer,
  isAllowedServer,
  parseMode,
  resolveMode,
} from './definitions.ts';

const DEV = { EXO_PUBLIC_CTXT_SERVER_URL: 'http://127.0.0.1:8080' };
const STAGING = { EXO_PUBLIC_CTXT_SERVER_URL: 'https://staging.example.test' };
const PROD = { EXO_PUBLIC_CTXT_SERVER_URL: 'https://ctxt.example.test', CTXT_GECKO_ID: 'ctxt@example.test' };

describe('parseMode', () => {
  it.each(['development', 'staging', 'production'])('accepts %s', (m) => {
    expect(parseMode(m)).toBe(m);
  });
  it.each(['dev', 'prod', 'qa', ''])('rejects %j', (m) => {
    expect(() => parseMode(m)).toThrow(/development, staging or production/);
  });
});

describe('resolveMode', () => {
  it('development resolves the loopback server', () => {
    const r = resolveMode('development', DEV);
    expect(r.serverUrl).toBe('http://127.0.0.1:8080');
    expect(r.displayName).toBe('ctxt (dev)');
  });
  it('trims a trailing slash', () => {
    expect(
      resolveMode('development', { EXO_PUBLIC_CTXT_SERVER_URL: 'http://192.168.1.5:9000/' }).serverUrl,
    ).toBe('http://192.168.1.5:9000');
  });
  it.each([
    ['development', {}],
    ['staging', {}],
    ['production', { CTXT_GECKO_ID: 'x@y.z' }],
    ['staging', { EXO_PUBLIC_CTXT_SERVER_URL: '   ' }],
  ] as const)('%s fails without a server URL (%j)', (mode, vars) => {
    expect(() => resolveMode(mode, vars)).toThrow('EXO_PUBLIC_CTXT_SERVER_URL');
  });
  it('production fails without a gecko id', () => {
    expect(() =>
      resolveMode('production', { EXO_PUBLIC_CTXT_SERVER_URL: PROD.EXO_PUBLIC_CTXT_SERVER_URL }),
    ).toThrow('CTXT_GECKO_ID');
  });
  it('a set gecko id overrides the placeholder default', () => {
    expect(resolveMode('staging', { ...STAGING, CTXT_GECKO_ID: 'real@example.test' }).geckoId).toBe(
      'real@example.test',
    );
  });
  it('staging and production require https', () => {
    expect(() => resolveMode('staging', { EXO_PUBLIC_CTXT_SERVER_URL: 'http://s.test' })).toThrow(/https/);
    expect(() =>
      resolveMode('production', { ...PROD, EXO_PUBLIC_CTXT_SERVER_URL: 'http://p.test' }),
    ).toThrow(/https/);
  });
  it('rejects a non-URL', () => {
    expect(() => resolveMode('staging', { EXO_PUBLIC_CTXT_SERVER_URL: 'staging.example' })).toThrow(
      /absolute URL/,
    );
  });
  it('every mode has a distinct name and gecko id', () => {
    const rs = [resolveMode('development', DEV), resolveMode('staging', STAGING), resolveMode('production', PROD)];
    for (const key of ['displayName', 'geckoId'] as const) {
      expect(new Set(rs.map((r) => r[key])).size).toBe(3);
    }
    expect(MODES.production.badge).toBe('');
  });
});

describe('hostAccess', () => {
  it('requires only the environment server', () => {
    const r = resolveMode('staging', STAGING);
    expect(hostAccess(r, 'chrome').required).toEqual(['https://staging.example.test/*']);
  });
  it('keeps a non-default port on chrome and drops it on firefox', () => {
    const r = resolveMode('development', DEV);
    expect(hostAccess(r, 'chrome').required).toEqual(['http://127.0.0.1:8080/*']);
    expect(hostAccess(r, 'firefox').required).toEqual(['http://127.0.0.1/*']);
  });
  it('broad optional hosts only where a custom server is allowed', () => {
    expect(hostAccess(resolveMode('development', DEV), 'chrome').optional).toEqual([...CUSTOM_SERVER_HOSTS]);
    expect(hostAccess(resolveMode('staging', STAGING), 'firefox').optional).toEqual([...CUSTOM_SERVER_HOSTS]);
    expect(hostAccess(resolveMode('production', PROD), 'chrome').optional).toEqual([]);
  });
});

describe('isAllowedServer', () => {
  const prod = resolveMode('production', PROD);
  const dev = resolveMode('development', DEV);
  it('production accepts only its own origin (any path)', () => {
    expect(isAllowedServer('https://ctxt.example.test', prod)).toBe(true);
    expect(isAllowedServer('https://ctxt.example.test/api-prefix', prod)).toBe(true);
    expect(isAllowedServer('https://evil.example.test', prod)).toBe(false);
    expect(isAllowedServer('http://ctxt.example.test', prod)).toBe(false);
    expect(isAllowedServer('https://ctxt.example.test:8443', prod)).toBe(false);
  });
  it('development accepts any http(s) URL', () => {
    expect(isAllowedServer('http://192.168.1.5:9000', dev)).toBe(true);
    expect(isAllowedServer('https://x.test', dev)).toBe(true);
  });
  it.each(['', 'nope', 'ftp://x.test', 'javascript:alert(1)'])('rejects %j', (u) => {
    expect(isAllowedServer(u, dev)).toBe(false);
    expect(isAllowedServer(u, prod)).toBe(false);
  });
});

describe('effectiveServer', () => {
  const prod = resolveMode('production', PROD);
  const dev = resolveMode('development', DEV);
  it('falls back to the environment default when unset or empty', () => {
    expect(effectiveServer(undefined, dev)).toBe('http://127.0.0.1:8080');
    expect(effectiveServer('  ', prod)).toBe('https://ctxt.example.test');
  });
  it('uses a saved custom server only where allowed', () => {
    expect(effectiveServer('http://10.0.0.2:8080', dev)).toBe('http://10.0.0.2:8080');
    expect(effectiveServer('http://10.0.0.2:8080', prod)).toBe('https://ctxt.example.test');
  });
});
