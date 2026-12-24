import { containEvents } from './layer';
import { PickerCancelled, pickElement, type PickOptions } from './picker';
import { userClick, userDispatch, userKey } from './testing';

const CSS = 'div { border: 1px solid red; }';

function pick<T = Element>(options: Partial<PickOptions<T>> = {}): Promise<T> {
  const p = pickElement<T>({ css: CSS, read: (el) => el as T, ...options });
  p.catch(() => undefined);
  return p;
}
const over = (el: Element) => userDispatch(el, new MouseEvent('mouseover', { bubbles: true }));
const one = (selector: string): Element => document.querySelector(selector)!;

beforeEach(() => {
  document.body.innerHTML = '<h1>Title</h1><p>Text <svg><g></g></svg></p>';
});

describe('pickElement', () => {
  it('resolves to what `read` makes of the clicked element, read before the page can react', async () => {
    const heading = one('h1');
    const picked = pick({ read: (el) => el.textContent });
    expect(userClick(heading)).toBe(false);
    heading.textContent = 'changed after the click';
    await expect(picked).resolves.toBe('Title');
  });

  it('a throw in `read` rejects the pick, and the picker is gone', async () => {
    const before = document.documentElement.childElementCount;
    const picked = pick({ read: () => { throw new Error('no name'); } });
    userClick(one('h1'));
    await expect(picked).rejects.toThrow('no name');
    expect(document.documentElement.childElementCount).toBe(before);
  });

  it('a page script can neither pick nor cancel', async () => {
    const picked = pick();
    one('h1').dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }));
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    userClick(one('p'));
    await expect(picked).resolves.toBe(one('p'));
  });

  it('`target` chooses another element, or none: the click is still kept from the page', async () => {
    let reached = 0;
    document.body.addEventListener('click', () => (reached += 1));
    const picked = pick({ target: (el) => (el.localName === 'h1' ? null : (el.closest('svg') ?? el)) });
    expect(userClick(one('h1'))).toBe(false);
    userClick(one('g'));
    await expect(picked).resolves.toBe(one('svg'));
    expect(reached).toBe(0);
  });

  it('`onHover` tells each change once, and null at the end', async () => {
    const seen: Array<string | undefined> = [];
    const picked = pick({
      target: (el) => (el === document.body ? null : el),
      onHover: (el) => seen.push(el?.localName),
    });
    over(one('h1'));
    over(one('h1'));
    over(one('p'));
    over(document.body);
    over(one('p'));
    userKey(document, 'Escape');
    await expect(picked).rejects.toBeInstanceOf(PickerCancelled);
    expect(seen).toEqual(['h1', 'p', undefined, 'p', undefined]);
  });
});

describe('cover', () => {
  // jsdom has no layout: the page says what lies where.
  const at = (stack: () => Element[]) => {
    document.elementsFromPoint = () => stack();
  };
  const sheet = () => document.documentElement.lastElementChild!;

  it('finds the element through the sheet, and keeps every press from the page', async () => {
    let reached = 0;
    document.addEventListener('mousedown', () => (reached += 1));
    const seen: Array<string | undefined> = [];
    const picked = pick({ cover: true, onHover: (el) => seen.push(el?.localName) });
    at(() => [sheet(), one('p'), document.body]);
    userDispatch(sheet(), new MouseEvent('mousemove', { bubbles: true }));
    expect(userDispatch(sheet(), new MouseEvent('mousedown', { bubbles: true, cancelable: true }))).toBe(false);
    userClick(sheet());
    await expect(picked).resolves.toBe(one('p'));
    expect(seen).toEqual(['p', undefined]);
    expect(reached).toBe(0);
  });

  it('a press on nothing picks nothing, and is still kept from the page', async () => {
    const picked = pick({ cover: true });
    at(() => [sheet(), document.documentElement]);
    expect(userClick(sheet())).toBe(false);
    userKey(document, 'Escape');
    await expect(picked).rejects.toBeInstanceOf(PickerCancelled);
  });

  it('goes where it is told, such as inside an open dialog', async () => {
    const box = document.body.appendChild(document.createElement('dialog'));
    const picked = pick({ cover: true, parent: box });
    expect(box.childElementCount).toBe(1);
    userKey(document, 'Escape');
    await expect(picked).rejects.toBeInstanceOf(PickerCancelled);
    expect(box.childElementCount).toBe(0);
  });
});

describe('containEvents', () => {
  it('keeps typing and clicks in a layer from the page', () => {
    const host = document.createElement('div');
    document.body.append(host);
    containEvents(host);
    const reached: string[] = [];
    for (const type of ['keydown', 'click', 'input', 'wheel']) document.addEventListener(type, () => reached.push(type));
    for (const type of ['keydown', 'click', 'input', 'wheel']) host.dispatchEvent(new Event(type, { bubbles: true, composed: true }));
    expect(reached).toEqual(['wheel']);
  });
});
