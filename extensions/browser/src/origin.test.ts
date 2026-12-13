// The server grant pattern follows the build target from @exo/cli/env,
// so one code path asks Chrome for the exact origin and Firefox for the
// port-less host.
type Target = 'chrome' | 'firefox';

function serverPatternFor(browser: Target): (url: string) => string | null {
  let fn!: (url: string) => string | null;
  jest.isolateModules(() => {
    jest.doMock('@exo/cli/env', () => ({
      target: { browser, manifestVersion: 3 },
      mode: 'development',
      env: { EXO_PUBLIC_CTXT_SERVER_URL: 'http://localhost:8080' },
    }));
    fn = (jest.requireActual('./origin') as typeof import('./origin')).serverPattern;
  });
  return fn;
}

afterEach(() => {
  jest.dontMock('@exo/cli/env');
});

describe('serverPattern', () => {
  it('chrome build: the exact origin, port kept', () => {
    expect(serverPatternFor('chrome')('http://127.0.0.1:8080/api')).toBe('http://127.0.0.1:8080/*');
  });

  it('firefox build: the host without its port', () => {
    expect(serverPatternFor('firefox')('http://127.0.0.1:8080/api')).toBe('http://127.0.0.1/*');
  });

  it.each(['chrome', 'firefox'] as const)('%s build: a default port is never written', (browser) => {
    expect(serverPatternFor(browser)('https://ctxt.example.test:443/')).toBe('https://ctxt.example.test/*');
  });

  it.each(['chrome', 'firefox'] as const)('%s build: null for an invalid or non-http(s) URL', (browser) => {
    const p = serverPatternFor(browser);
    expect(p('not a url')).toBeNull();
    expect(p('ftp://example.test')).toBeNull();
  });
});
