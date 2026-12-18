import { userClick, userDispatch, userKey } from '../../tests/user-event';
import { OUTLINE_CSS, PickerCancelled, buildSelector, startPicker } from './picker';

declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, e: 'utf8'): string };
const { join } = require('node:path') as { join(...p: string[]): string };

afterEach(() => {
  document.body.innerHTML = '';
});

/** What a page script can do: an untrusted, synthetic click. */
function syntheticClick(el: Element): boolean {
  return el.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, composed: true }));
}

const settled = async (p: Promise<unknown>): Promise<boolean> => {
  let done = false;
  p.then(
    () => (done = true),
    () => (done = true),
  );
  await new Promise((r) => setTimeout(r, 0));
  return done;
};

describe('buildSelector', () => {
  it('uses tag#id when the id is unique', () => {
    document.body.innerHTML = '<div><table id="rainfall"><tr><td>1</td></tr></table></div>';
    const el = document.getElementById('rainfall')!;
    expect(buildSelector(el)).toBe('table#rainfall');
  });

  it('builds a tag.class path and resolves to the same element', () => {
    document.body.innerHTML = `
      <div class="post"><p class="lead">a</p><p class="lead">b</p></div>
      <div class="post"><p class="lead">c</p><p class="lead">d</p></div>`;
    const target = document.querySelectorAll('p')[3];
    const sel = buildSelector(target);
    expect(document.querySelectorAll(sel)).toHaveLength(1);
    expect(document.querySelector(sel)).toBe(target);
  });

  it('escapes ids and classes that are not plain identifiers', () => {
    document.body.innerHTML = '<div><span id="1:a.b">x</span><i class="w-1/2 md:flex">y</i></div>';
    const span = document.querySelector('span')!;
    const i = document.querySelector('i')!;
    expect(document.querySelector(buildSelector(span))).toBe(span);
    expect(document.querySelector(buildSelector(i))).toBe(i);
  });

  it('ignores a duplicated id and falls back to a path', () => {
    document.body.innerHTML = '<section><b id="dup">1</b></section><section><b id="dup">2</b></section>';
    const second = document.querySelectorAll('b')[1];
    const sel = buildSelector(second);
    expect(document.querySelector(sel)).toBe(second);
    expect(document.querySelectorAll(sel)).toHaveLength(1);
  });

  it('walks at most 5 ancestors', () => {
    document.body.innerHTML =
      '<div><div><div><div><div><div><div><span>x</span></div></div></div></div></div></div></div>';
    const sel = buildSelector(document.querySelector('span')!);
    expect(sel.split(' > ').length).toBeLessThanOrEqual(6);
    expect(document.querySelector(sel)).toBe(document.querySelector('span'));
  });
});

/** startPicker, with rejections marked handled so a failing test cannot crash the run. */
function pick(...args: Parameters<typeof startPicker>): ReturnType<typeof startPicker> {
  const p = startPicker(...args);
  p.catch(() => undefined);
  return p;
}

describe('startPicker', () => {
  beforeEach(() => {
    document.body.innerHTML = `<h1>Report</h1>
      <table id="rainfall"><tr><th>Station</th><th>Q1</th></tr><tr><td>Crag End</td><td>451</td></tr></table>
      <p>after</p>`;
  });

  it('click picks the element: selector resolves to it, markdown is the element', async () => {
    const picked = pick();
    const td = document.querySelector('td')!;
    const table = document.getElementById('rainfall')!;
    userDispatch(td, new MouseEvent('mouseover', { bubbles: true }));
    expect(userClick(table)).toBe(false);
    const { selector, markdown } = await picked;
    expect(document.querySelector(selector)).toBe(table);
    expect(markdown).toContain('| Station | Q1 |');
    expect(markdown).toContain('| Crag End | 451 |');
    expect(markdown).not.toContain('after');
  });

  it('overlay is one attribute-free host with a closed shadow root, removed after pick', async () => {
    const before = document.documentElement.childElementCount;
    const picked = pick();
    expect(document.documentElement.childElementCount).toBe(before + 1);
    const host = document.documentElement.lastElementChild as HTMLElement;
    expect(host.attributes).toHaveLength(0);
    expect(host.shadowRoot).toBeNull();
    userClick(document.querySelector('h1')!);
    await picked;
    expect(document.documentElement.childElementCount).toBe(before);
  });

  it('Esc rejects with PickerCancelled and removes the overlay', async () => {
    const before = document.documentElement.childElementCount;
    const picked = pick();
    userKey(document, 'Escape');
    await expect(picked).rejects.toBeInstanceOf(PickerCancelled);
    expect(document.documentElement.childElementCount).toBe(before);
    // Listeners are gone: a later click is not swallowed.
    expect(userClick(document.querySelector('h1')!)).toBe(true);
  });

  it("a synthetic click selects nothing; the user's click still picks", async () => {
    const picked = pick();
    const table = document.getElementById('rainfall')!;
    // Not swallowed either: the page's own synthetic events pass through.
    expect(syntheticClick(table)).toBe(true);
    expect(await settled(picked)).toBe(false);
    userClick(document.querySelector('h1')!);
    await expect(picked).resolves.toMatchObject({ selector: 'h1' });
  });

  it('a synthetic Esc does not cancel', async () => {
    const picked = pick();
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
    expect(await settled(picked)).toBe(false);
    userKey(document, 'Escape');
    await expect(picked).rejects.toBeInstanceOf(PickerCancelled);
  });

  it('a synthetic mouseover does not move the outline', async () => {
    const shadows: ShadowRoot[] = [];
    const attach = Element.prototype.attachShadow;
    const spy = jest.spyOn(Element.prototype, 'attachShadow').mockImplementation(function (this: Element, init) {
      const root = attach.call(this, init);
      shadows.push(root);
      return root;
    });
    const picked = pick();
    spy.mockRestore();
    const outline = shadows[0].querySelector('div')!;
    const td = document.querySelector('td')!;
    td.dispatchEvent(new MouseEvent('mouseover', { bubbles: true }));
    expect(outline.style.display).toBe('');
    userDispatch(td, new MouseEvent('mouseover', { bubbles: true }));
    expect(outline.style.display).toBe('block');
    userKey(document, 'Escape');
    await expect(picked).rejects.toBeInstanceOf(PickerCancelled);
  });

  it('abort signal cancels like Esc', async () => {
    const ctl = new AbortController();
    const picked = pick({ signal: ctl.signal });
    ctl.abort();
    await expect(picked).rejects.toBeInstanceOf(PickerCancelled);
  });

  it('an excluded element (the capture-mode toolbar) is neither picked nor swallowed', async () => {
    const bar = document.createElement('div');
    document.documentElement.append(bar);
    let reached = false;
    bar.addEventListener('click', () => (reached = true));
    const picked = pick({ exclude: [bar] });
    userClick(bar);
    expect(reached).toBe(true);
    expect(await settled(picked)).toBe(false);
    userClick(document.querySelector('h1')!);
    await expect(picked).resolves.toMatchObject({ selector: 'h1' });
    bar.remove();
  });

  it('a second picker cancels the first', async () => {
    const first = pick();
    const second = pick();
    await expect(first).rejects.toBeInstanceOf(PickerCancelled);
    userClick(document.querySelector('h1')!);
    await expect(second).resolves.toMatchObject({ selector: 'h1' });
  });
});

describe('the picker outline', () => {
  it('is drawn from the theme tokens, no colour of its own', () => {
    // The outline's shadow root carries the token sheet ahead of its own rules.
    const src = readFileSync(join(__dirname, 'picker.ts'), 'utf8');
    expect(src).toMatch(/^import tokensCss from '\.\.\/ui\/tokens\.css\?inline';$/m);
    const own = OUTLINE_CSS.replace(/^[\s\S]*?:host \{ all: initial; \}/, '');
    expect(own).toMatch(/border: 2px solid var\(--picker-outline\)/);
    expect(own).toMatch(/background: color-mix\(in srgb, var\(--picker-outline\) 12%, transparent\)/);
    expect(own).not.toMatch(/#[0-9a-f]{3,8}\b|\b(rgb|hsl|oklch)a?\(/i);
  });
});
