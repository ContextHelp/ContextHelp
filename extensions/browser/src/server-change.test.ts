import { tokenToSave } from './server-change';

const SAVED = { url: 'https://ctxt.example.test', token: 'old-token' };

describe('tokenToSave', () => {
  it('keeps the token while the server origin stays the same', () => {
    expect(tokenToSave(SAVED, { url: 'https://ctxt.example.test/prefix', token: 'old-token' })).toEqual({
      token: 'old-token',
      cleared: false,
    });
    expect(tokenToSave(SAVED, { url: 'https://ctxt.example.test', token: 'new-token' })).toEqual({
      token: 'new-token',
      cleared: false,
    });
  });

  it.each(['https://other.example.test', 'https://ctxt.example.test:8443', 'http://localhost:8080'])(
    'clears the saved token when the origin changes to %s',
    (url) => {
      expect(tokenToSave(SAVED, { url, token: 'old-token' })).toEqual({ token: '', cleared: true });
    },
  );

  it('keeps a token entered for the new server', () => {
    expect(tokenToSave(SAVED, { url: 'https://other.example.test', token: 'new-token' })).toEqual({
      token: 'new-token',
      cleared: false,
    });
  });

  it('has nothing to clear when no token was saved', () => {
    expect(tokenToSave({ url: SAVED.url, token: '' }, { url: 'https://other.example.test', token: '' })).toEqual({
      token: '',
      cleared: false,
    });
  });
});
