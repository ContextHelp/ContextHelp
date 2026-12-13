import { createHashHistory, createMemoryHistory } from './history';

describe('memory history', () => {
  it('starts at the given path and pushes, goes back and notifies', () => {
    const h = createMemoryHistory('/page');
    const seen: string[] = [];
    h.subscribe(() => seen.push(h.location()));
    expect(h.location()).toBe('/page');
    expect(h.canGoBack()).toBe(false);
    h.push('/objects/o1');
    expect(h.canGoBack()).toBe(true);
    h.back();
    expect(h.location()).toBe('/page');
    expect(seen).toEqual(['/objects/o1', '/page']);
  });

  it('back at the first entry stays put', () => {
    const h = createMemoryHistory();
    h.back();
    expect(h.location()).toBe('/');
  });

  it('pushing the current path adds no entry', () => {
    const h = createMemoryHistory('/page');
    h.push('/page');
    expect(h.canGoBack()).toBe(false);
  });

  it('touches no URL', () => {
    window.location.hash = '';
    createMemoryHistory().push('/objects/o1');
    expect(window.location.hash).toBe('');
  });
});

describe('hash history', () => {
  beforeEach(() => {
    window.location.hash = '';
  });

  it('reads and writes the location hash', () => {
    const h = createHashHistory(window);
    expect(h.location()).toBe('/');
    h.push('/entities/people.ada');
    expect(window.location.hash).toBe('#/entities/people.ada');
    expect(h.location()).toBe('/entities/people.ada');
  });

  it('follows a hash change made outside (address bar, link)', async () => {
    const h = createHashHistory(window);
    const seen: string[] = [];
    const off = h.subscribe(() => seen.push(h.location()));
    window.location.hash = '#/lists/l1';
    window.dispatchEvent(new HashChangeEvent('hashchange'));
    expect(seen).toContain('/lists/l1');
    off();
  });

  it('can go back only after a push of its own', () => {
    const h = createHashHistory(window);
    expect(h.canGoBack()).toBe(false);
    h.push('/page');
    expect(h.canGoBack()).toBe(true);
  });
});
