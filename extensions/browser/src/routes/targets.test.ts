import { HOME, InvalidRoute, MAX_PARAM, parsePath, toPath, type Target } from './targets';

describe('route targets', () => {
  const cases: Array<[Target, string]> = [
    [HOME, '/'],
    [{ kind: 'object', id: 'o1' }, '/objects/o1'],
    [{ kind: 'entity', slug: 'people.ada' }, '/entities/people.ada'],
    [{ kind: 'browse', q: 'type=="article"' }, '/browse?q=type%3D%3D%22article%22'],
    [{ kind: 'list', id: 'l1' }, '/lists/l1'],
    [{ kind: 'page' }, '/page'],
    [{ kind: 'recent' }, '/recent'],
  ];

  it.each(cases)('%j <-> %s', (target, path) => {
    expect(toPath(target)).toBe(path);
    expect(parsePath(path)).toEqual(target);
  });

  it('an empty browse query is the browse page with no query', () => {
    expect(toPath({ kind: 'browse', q: '' })).toBe('/browse');
    expect(parsePath('/browse')).toEqual({ kind: 'browse', q: '' });
  });

  it('encodes an id as one segment: "../settings" stays an object id', () => {
    const path = toPath({ kind: 'object', id: '../settings' });
    expect(path).toBe('/objects/..%2Fsettings');
    expect(parsePath(path)).toEqual({ kind: 'object', id: '../settings' });
  });

  it.each([
    '/objects/../settings',
    '/objects/a/b',
    '/objects/',
    '/entities',
    '/settings',
    '/objects/%E0%A4%A',
    'objects/o1',
    '',
  ])('%s matches no route', (path) => {
    expect(parsePath(path)).toBeNull();
  });

  it('refuses an id longer than the cap', () => {
    expect(parsePath(`/objects/${'a'.repeat(513)}`)).toBeNull();
    expect(() => toPath({ kind: 'object', id: '' })).toThrow();
  });

  it.each([
    ['a number id', { kind: 'object', id: 42 }],
    ['an array slug', { kind: 'entity', slug: ['people.ada'] }],
    ['a null list id', { kind: 'list', id: null }],
    ['an object query', { kind: 'browse', q: { toString: () => 'x' } }],
    ['a missing query', { kind: 'browse' }],
    ['a null target', null],
    ['a string target', 'object'],
    ['an unknown kind', { kind: 'settings' }],
  ])('refuses %s with a typed error, never coerced', (_, target) => {
    let err: unknown;
    try {
      toPath(target as unknown as Target);
    } catch (e) {
      err = e;
    }
    expect(err).toBeInstanceOf(InvalidRoute);
    expect((err as InvalidRoute).kind).toBe('invalid-route');
  });

  it('caps the browse query like an id', () => {
    const max = 'q'.repeat(MAX_PARAM);
    expect(parsePath(toPath({ kind: 'browse', q: max }))).toEqual({ kind: 'browse', q: max });
    expect(() => toPath({ kind: 'browse', q: max + 'q' })).toThrow(InvalidRoute);
    expect(parsePath(`/browse?q=${max}q`)).toBeNull();
  });
});
