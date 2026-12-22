/** @jest-environment node */
import { EmbeddingKinds } from './embedding-kinds';

describe('EmbeddingKinds', () => {
  it('a suggest answer sets the kind per server origin; a later one replaces it', () => {
    const k = new EmbeddingKinds();
    expect(k.get('http://a:1')).toBeUndefined();
    k.fromSuggest('http://a:1', { embedding: 'hosted' });
    expect(k.get('http://a:1')).toBe('hosted');
    k.fromSuggest('http://a:1', { embedding: 'local' });
    expect(k.get('http://a:1')).toBe('local');
    expect(k.get('http://b:1')).toBeUndefined();
  });

  it('an unrecognised kind is ignored: what was known stays, an unknown server stays unknown', () => {
    const k = new EmbeddingKinds();
    k.note('http://a:1', 'remote');
    expect(k.get('http://a:1')).toBeUndefined();
    k.note('http://a:1', 'none');
    k.fromSuggest('http://a:1', { embedding: 'cloud' as never });
    expect(k.get('http://a:1')).toBe('none');
  });
});
