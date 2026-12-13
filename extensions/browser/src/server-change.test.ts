import { NO_TOKEN, bindToken, tokenFor } from './server-change';

const BOUND = { origin: 'https://ctxt.example.test', token: 'old-token' };

describe('tokenFor', () => {
  it.each(['https://ctxt.example.test', 'https://ctxt.example.test/prefix', 'https://ctxt.example.test/'])(
    'gives the token for %s, on its bound origin',
    (url) => {
      expect(tokenFor(BOUND, url)).toBe('old-token');
    },
  );

  it.each([
    'https://other.example.test',
    'https://ctxt.example.test:8443',
    'http://ctxt.example.test',
    'https://ctxt.example.test.evil.test',
    'not a url',
    '',
  ])('withholds the token from %s', (url) => {
    expect(tokenFor(BOUND, url)).toBe('');
  });

  it('has nothing to give when no token is saved', () => {
    expect(tokenFor(NO_TOKEN, 'https://ctxt.example.test')).toBe('');
  });

  it('never matches a token bound to no origin', () => {
    expect(tokenFor({ origin: '', token: 't' }, 'not a url')).toBe('');
  });
});

describe('bindToken', () => {
  it('keeps the token while the server origin stays the same', () => {
    expect(bindToken(BOUND, 'https://ctxt.example.test/prefix')).toEqual({ bound: BOUND, cleared: false });
  });

  it('binds an entered token to the server it is saved with', () => {
    expect(bindToken(BOUND, 'https://other.example.test/x', 'new-token')).toEqual({
      bound: { origin: 'https://other.example.test', token: 'new-token' },
      cleared: false,
    });
    expect(bindToken(NO_TOKEN, 'http://localhost:8080', 'tok')).toEqual({
      bound: { origin: 'http://localhost:8080', token: 'tok' },
      cleared: false,
    });
  });

  it.each(['https://other.example.test', 'https://ctxt.example.test:8443', 'http://localhost:8080'])(
    'clears the saved token when the server changes to %s',
    (url) => {
      expect(bindToken(BOUND, url)).toEqual({ bound: NO_TOKEN, cleared: true });
    },
  );

  it('removes the token when an empty one is entered', () => {
    expect(bindToken(BOUND, 'https://ctxt.example.test', '')).toEqual({ bound: NO_TOKEN, cleared: false });
  });

  it('has nothing to clear when no token was saved', () => {
    expect(bindToken(NO_TOKEN, 'https://other.example.test')).toEqual({ bound: NO_TOKEN, cleared: false });
  });

  it('refuses to bind a token to a server URL that does not parse', () => {
    expect(bindToken(BOUND, 'not a url', 'tok')).toEqual({ bound: NO_TOKEN, cleared: true });
  });
});
