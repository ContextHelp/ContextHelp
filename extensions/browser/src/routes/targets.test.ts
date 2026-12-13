import { HOME, parsePath, toPath, type Target } from './targets';

describe('route targets', () => {
  const cases: Array<[Target, string]> = [
    [HOME, '/'],
    [{ kind: 'object', id: 'o1' }, '/objects/o1'],
    [{ kind: 'entity', slug: 'people.ada' }, '/entities/people.ada'],
    [{ kind: 'browse', q: 'type=="article"' }, '/browse?q=type%3D%3D%22article%22'],
    [{ kind: 'list', id: 'l1' }, '/lists/l1'],
    [{ kind: 'page' }, '/page'],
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
});
