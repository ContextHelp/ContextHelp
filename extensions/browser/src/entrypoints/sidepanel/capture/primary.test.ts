import type { PageView } from '../../../services/page';
import { primaryLabel, updatesCapture, viewOfPage } from './primary';

const object = { id: 'o1', type: 'article', created_at: '2026-03-01T00:00:00Z', updated_at: '2026-03-01T00:00:00Z' };
const URL = 'https://example.com/a';
const keyed: PageView = { url: URL, title: 'A', total: 2, object, keyed: true };
const found: PageView = { url: URL, title: 'A', total: 2, object };
const none: PageView = { url: URL, title: 'A', total: 0 };
const off: PageView = { blocked: 'lookups-off' };

describe('the primary button: Update only where the server updates the earlier capture', () => {
  it.each<[string, 'page' | 'selection' | 'element', PageView | undefined, string]>([
    ['page, its page object found in this profile', 'page', keyed, 'Update'],
    ['page, captured but no page object in this profile', 'page', found, 'Capture page'],
    ['page, never captured', 'page', none, 'Capture page'],
    ['page, not looked up', 'page', off, 'Capture page'],
    ['page, still loading', 'page', undefined, 'Capture page'],
    ['selection, on a page with its page object', 'selection', keyed, 'Capture selection'],
    ['element, on a page with its page object', 'element', keyed, 'Capture element'],
    ['page, the answer is about another page', 'page', { ...keyed, url: 'https://example.com/b' }, 'Capture page'],
  ])('%s: %s', (_, kind, view, label) => {
    expect(primaryLabel(kind, view, URL)).toBe(label);
    expect(updatesCapture(kind, view, URL)).toBe(label === 'Update');
  });

  it('no Update while the shown page has no capturable address', () => {
    expect(primaryLabel('page', keyed, undefined)).toBe('Capture page');
  });
});

describe('the view of the shown page', () => {
  it('an answer about the shown page is kept', () => {
    expect(viewOfPage(keyed, URL)).toBe(keyed);
  });

  it('an answer about another page is treated as absent', () => {
    expect(viewOfPage({ ...keyed, url: 'https://example.com/b' }, URL)).toBeUndefined();
    expect(viewOfPage(keyed, undefined)).toBeUndefined();
  });

  it('a reason nothing was looked up is kept: it names no page', () => {
    expect(viewOfPage(off, URL)).toBe(off);
  });
});
