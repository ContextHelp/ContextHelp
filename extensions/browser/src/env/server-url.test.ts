import { checkServerUrl, effectiveServer, isLoopbackHost, sameOrigin } from './server-url.ts';

describe('isLoopbackHost', () => {
  it.each(['localhost', 'LOCALHOST', 'ctxt.localhost', '127.0.0.1', '127.1.2.3', '[::1]'])(
    '%s is loopback',
    (h) => {
      expect(isLoopbackHost(h)).toBe(true);
    },
  );
  it.each(['example.test', '192.168.1.5', '10.0.0.2', '128.0.0.1', '127.0.0.1.nip.io', 'localhost.example', '[::2]', ''])(
    '%s is not loopback',
    (h) => {
      expect(isLoopbackHost(h)).toBe(false);
    },
  );
});

describe('checkServerUrl', () => {
  it.each([
    ['https://ctxt.example.test', 'https://ctxt.example.test'],
    ['https://ctxt.example.test:8443/prefix/', 'https://ctxt.example.test:8443/prefix'],
    ['  https://ctxt.example.test//  ', 'https://ctxt.example.test'],
    ['http://127.0.0.1:8080', 'http://127.0.0.1:8080'],
    ['http://localhost:8080/', 'http://localhost:8080'],
    ['http://[::1]:8080', 'http://[::1]:8080'],
  ])('accepts %j', (raw, url) => {
    expect(checkServerUrl(raw)).toEqual({ ok: true, url });
  });

  it.each(['http://192.168.1.5:9000', 'http://ctxt.example.test', 'http://127.0.0.1.nip.io'])(
    'rejects plain http to a non-loopback host: %j',
    (raw) => {
      const r = checkServerUrl(raw);
      expect(r.ok).toBe(false);
      expect(!r.ok && r.reason).toMatch(/https/);
    },
  );

  it.each(['', '   ', 'nope', 'ctxt.example.test', 'ftp://x.test', 'javascript:alert(1)', 'file:///etc/hosts'])(
    'rejects %j',
    (raw) => {
      expect(checkServerUrl(raw).ok).toBe(false);
    },
  );
});

describe('checkServerUrl userinfo', () => {
  it.each([
    'https://user:pw@ctxt.example.test',
    'https://user@ctxt.example.test',
    'https://:pw@ctxt.example.test',
    'http://user:pw@127.0.0.1:8080',
  ])('rejects credentials in the URL: %j', (raw) => {
    const r = checkServerUrl(raw);
    expect(r.ok).toBe(false);
    expect(!r.ok && r.reason).toMatch(/user name or password/);
  });

  it.each(['https://user:pw@10.0.0.2', 'https://x@ctxt.example.test'])(
    'never falls back to a URL with credentials: %j',
    (saved) => {
      expect(effectiveServer(saved, 'http://127.0.0.1:8080')).toBe('http://127.0.0.1:8080');
    },
  );
});

describe('sameOrigin', () => {
  it.each([
    ['https://ctxt.example.test', 'https://ctxt.example.test/'],
    ['https://ctxt.example.test/a', 'https://CTXT.example.test/b'],
    ['https://ctxt.example.test:443', 'https://ctxt.example.test'],
  ])('%j and %j are one origin', (a, b) => {
    expect(sameOrigin(a, b)).toBe(true);
  });

  it.each([
    ['https://ctxt.example.test', 'https://other.example.test'],
    ['https://ctxt.example.test', 'https://ctxt.example.test:8443'],
    ['http://localhost:8080', 'https://localhost:8080'],
    ['https://ctxt.example.test', 'nope'],
    ['nope', 'nope'],
  ])('%j and %j differ', (a, b) => {
    expect(sameOrigin(a, b)).toBe(false);
  });
});

describe('effectiveServer', () => {
  const fallback = 'http://127.0.0.1:8080';
  it('uses a valid saved server', () => {
    expect(effectiveServer('https://ctxt.example.test/', fallback)).toBe('https://ctxt.example.test');
    expect(effectiveServer('http://localhost:9000', fallback)).toBe('http://localhost:9000');
  });
  it.each([undefined, '', '  ', 'http://10.0.0.2:8080', 'nope'])(
    'falls back to the default for %j',
    (saved) => {
      expect(effectiveServer(saved, fallback)).toBe(fallback);
    },
  );
});
