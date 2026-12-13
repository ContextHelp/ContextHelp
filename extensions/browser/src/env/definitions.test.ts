import { MODES, hostPattern, parseMode, resolveMode } from './definitions.ts';

const DEV = { EXO_PUBLIC_CTXT_SERVER_URL: 'http://127.0.0.1:8080' };
const STAGING = { EXO_PUBLIC_CTXT_SERVER_URL: 'https://staging.example.test' };
const PROD = { EXO_PUBLIC_CTXT_SERVER_URL: 'https://ctxt.example.test' };

describe('parseMode', () => {
  it.each(['development', 'staging', 'production'])('accepts %s', (m) => {
    expect(parseMode(m)).toBe(m);
  });
  it.each(['dev', 'prod', 'qa', ''])('rejects %j', (m) => {
    expect(() => parseMode(m)).toThrow(/development, staging or production/);
  });
});

describe('resolveMode', () => {
  it('development resolves the loopback default', () => {
    const r = resolveMode('development', DEV);
    expect(r.serverUrl).toBe('http://127.0.0.1:8080');
    expect(r.displayName).toBe('ctxt (dev)');
  });
  it('trims a trailing slash', () => {
    expect(
      resolveMode('development', { EXO_PUBLIC_CTXT_SERVER_URL: 'http://localhost:9000/' }).serverUrl,
    ).toBe('http://localhost:9000');
  });
  it.each([
    ['development', {}],
    ['staging', {}],
    ['production', {}],
    ['staging', { EXO_PUBLIC_CTXT_SERVER_URL: '   ' }],
  ] as const)('%s fails without a default server URL (%j)', (mode, vars) => {
    expect(() => resolveMode(mode, vars)).toThrow('EXO_PUBLIC_CTXT_SERVER_URL');
  });
  it.each(['development', 'staging', 'production'] as const)(
    '%s rejects a plain http default on a non-loopback host',
    (mode) => {
      expect(() => resolveMode(mode, { EXO_PUBLIC_CTXT_SERVER_URL: 'http://192.168.1.5:9000' })).toThrow(
        /EXO_PUBLIC_CTXT_SERVER_URL.*https/,
      );
    },
  );
  it('any mode may default to a loopback http server', () => {
    expect(resolveMode('production', { EXO_PUBLIC_CTXT_SERVER_URL: 'http://127.0.0.1:8080' }).serverUrl).toBe(
      'http://127.0.0.1:8080',
    );
  });
  it('rejects a non-URL', () => {
    expect(() => resolveMode('staging', { EXO_PUBLIC_CTXT_SERVER_URL: 'staging.example' })).toThrow(
      /EXO_PUBLIC_CTXT_SERVER_URL/,
    );
  });
  it('modes differ only in name, badge and default server', () => {
    const rs = [resolveMode('development', DEV), resolveMode('staging', STAGING), resolveMode('production', PROD)];
    expect(new Set(rs.map((r) => r.displayName)).size).toBe(3);
    for (const r of rs) expect(Object.keys(r).sort()).toEqual(['badge', 'displayName', 'mode', 'serverUrl']);
    expect(MODES.production.badge).toBe('');
  });
});

describe('hostPattern', () => {
  it('chrome: keeps a non-default port', () => {
    expect(hostPattern('http://127.0.0.1:8080/x', 'chrome')).toBe('http://127.0.0.1:8080/*');
    expect(hostPattern('https://staging.example.test', 'chrome')).toBe('https://staging.example.test/*');
  });

  it('firefox: drops the port, which Firefox match patterns cannot carry', () => {
    expect(hostPattern('http://127.0.0.1:8080/x', 'firefox')).toBe('http://127.0.0.1/*');
    expect(hostPattern('http://localhost:8080', 'firefox')).toBe('http://localhost/*');
    expect(hostPattern('https://staging.example.test', 'firefox')).toBe('https://staging.example.test/*');
  });

  it.each(['chrome', 'firefox'] as const)('%s: refuses a non-http(s) URL', (target) => {
    expect(() => hostPattern('ftp://example.test', target)).toThrow(TypeError);
  });
});
