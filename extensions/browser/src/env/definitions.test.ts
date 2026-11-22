import {
  CUSTOM_SERVER_HOSTS,
  ENVIRONMENTS,
  hostAccess,
  effectiveServer,
  isAllowedServer,
  parseEnvName,
  resolveEnv,
} from './definitions.ts';

const STAGING = { CTXT_STAGING_URL: 'https://staging.example.test' };
const PROD = { CTXT_PROD_URL: 'https://ctxt.example.test', CTXT_PROD_GECKO_ID: 'ctxt@example.test' };

describe('parseEnvName', () => {
  it('defaults to development', () => {
    expect(parseEnvName(undefined)).toBe('development');
    expect(parseEnvName('  ')).toBe('development');
  });
  it.each([
    ['dev', 'development'],
    ['Staging', 'staging'],
    ['prod', 'production'],
    ['production', 'production'],
  ])('%s -> %s', (raw, name) => {
    expect(parseEnvName(raw)).toBe(name);
  });
  it('rejects unknown names', () => {
    expect(() => parseEnvName('qa')).toThrow(/development, staging or production/);
  });
});

describe('resolveEnv', () => {
  it('development defaults to the loopback server', () => {
    const r = resolveEnv('development', {});
    expect(r.serverUrl).toBe('http://127.0.0.1:8080');
    expect(r.displayName).toBe('ctxt (dev)');
  });
  it('development server can be overridden, trailing slash trimmed', () => {
    expect(resolveEnv('development', { CTXT_DEV_URL: 'http://192.168.1.5:9000/' }).serverUrl).toBe(
      'http://192.168.1.5:9000',
    );
  });
  it.each([
    ['staging', {}, 'CTXT_STAGING_URL'],
    ['production', { CTXT_PROD_GECKO_ID: 'x@y.z' }, 'CTXT_PROD_URL'],
    ['staging', { CTXT_STAGING_URL: '   ' }, 'CTXT_STAGING_URL'],
  ] as const)('%s fails without its server URL (%j)', (env, vars, name) => {
    expect(() => resolveEnv(env, vars)).toThrow(name);
  });
  it('production fails without a gecko id', () => {
    expect(() => resolveEnv('production', { CTXT_PROD_URL: PROD.CTXT_PROD_URL })).toThrow(
      'CTXT_PROD_GECKO_ID',
    );
  });
  it('staging and production require https', () => {
    expect(() => resolveEnv('staging', { CTXT_STAGING_URL: 'http://s.test' })).toThrow(/https/);
    expect(() => resolveEnv('production', { ...PROD, CTXT_PROD_URL: 'http://p.test' })).toThrow(/https/);
  });
  it('rejects a non-URL', () => {
    expect(() => resolveEnv('staging', { CTXT_STAGING_URL: 'staging.example' })).toThrow(/absolute URL/);
  });
  it('every environment has a distinct name and gecko id', () => {
    const rs = [
      resolveEnv('development', {}),
      resolveEnv('staging', STAGING),
      resolveEnv('production', PROD),
    ];
    for (const key of ['displayName', 'geckoId'] as const) {
      expect(new Set(rs.map((r) => r[key])).size).toBe(3);
    }
    expect(ENVIRONMENTS.production.badge).toBe('');
  });
});

describe('hostAccess', () => {
  it('requires only the environment server', () => {
    const r = resolveEnv('staging', STAGING);
    expect(hostAccess(r, 'chrome').required).toEqual(['https://staging.example.test/*']);
  });
  it('keeps a non-default port on chrome and drops it on firefox', () => {
    const r = resolveEnv('development', {});
    expect(hostAccess(r, 'chrome').required).toEqual(['http://127.0.0.1:8080/*']);
    expect(hostAccess(r, 'firefox').required).toEqual(['http://127.0.0.1/*']);
  });
  it('broad optional hosts only where a custom server is allowed', () => {
    expect(hostAccess(resolveEnv('development', {}), 'chrome').optional).toEqual([...CUSTOM_SERVER_HOSTS]);
    expect(hostAccess(resolveEnv('staging', STAGING), 'firefox').optional).toEqual([...CUSTOM_SERVER_HOSTS]);
    expect(hostAccess(resolveEnv('production', PROD), 'chrome').optional).toEqual([]);
  });
});

describe('isAllowedServer', () => {
  const prod = resolveEnv('production', PROD);
  const dev = resolveEnv('development', {});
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
  const prod = resolveEnv('production', PROD);
  const dev = resolveEnv('development', {});
  it('falls back to the environment default when unset or empty', () => {
    expect(effectiveServer(undefined, dev)).toBe('http://127.0.0.1:8080');
    expect(effectiveServer('  ', prod)).toBe('https://ctxt.example.test');
  });
  it('uses a saved custom server only where allowed', () => {
    expect(effectiveServer('http://10.0.0.2:8080', dev)).toBe('http://10.0.0.2:8080');
    expect(effectiveServer('http://10.0.0.2:8080', prod)).toBe('https://ctxt.example.test');
  });
});
