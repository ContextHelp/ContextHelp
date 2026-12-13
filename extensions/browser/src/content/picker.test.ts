import { PickerCancelled, buildSelector, startPicker } from './picker';

afterEach(() => {
  document.body.innerHTML = '';
});

function click(el: Element): boolean {
  return el.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, composed: true }));
}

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

describe('startPicker', () => {
  beforeEach(() => {
    document.body.innerHTML = `<h1>Report</h1>
      <table id="rainfall"><tr><th>Station</th><th>Q1</th></tr><tr><td>Crag End</td><td>451</td></tr></table>
      <p>after</p>`;
  });

  it('click picks the element: selector resolves to it, markdown is the element', async () => {
    const picked = startPicker();
    const td = document.querySelector('td')!;
    const table = document.getElementById('rainfall')!;
    td.dispatchEvent(new MouseEvent('mouseover', { bubbles: true }));
    expect(click(table)).toBe(false);
    const { selector, markdown } = await picked;
    expect(document.querySelector(selector)).toBe(table);
    expect(markdown).toContain('| Station | Q1 |');
    expect(markdown).toContain('| Crag End | 451 |');
    expect(markdown).not.toContain('after');
  });

  it('overlay is one attribute-free host with a closed shadow root, removed after pick', async () => {
    const before = document.documentElement.childElementCount;
    const picked = startPicker();
    expect(document.documentElement.childElementCount).toBe(before + 1);
    const host = document.documentElement.lastElementChild as HTMLElement;
    expect(host.attributes).toHaveLength(0);
    expect(host.shadowRoot).toBeNull();
    click(document.querySelector('h1')!);
    await picked;
    expect(document.documentElement.childElementCount).toBe(before);
  });

  it('Esc rejects with PickerCancelled and removes the overlay', async () => {
    const before = document.documentElement.childElementCount;
    const picked = startPicker();
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    await expect(picked).rejects.toBeInstanceOf(PickerCancelled);
    expect(document.documentElement.childElementCount).toBe(before);
    // Listeners are gone: a later click is not swallowed.
    expect(click(document.querySelector('h1')!)).toBe(true);
  });

  it('abort signal cancels like Esc', async () => {
    const ctl = new AbortController();
    const picked = startPicker({ signal: ctl.signal });
    ctl.abort();
    await expect(picked).rejects.toBeInstanceOf(PickerCancelled);
  });

  it('a second picker cancels the first', async () => {
    const first = startPicker();
    const second = startPicker();
    await expect(first).rejects.toBeInstanceOf(PickerCancelled);
    click(document.querySelector('h1')!);
    await expect(second).resolves.toMatchObject({ selector: 'h1' });
  });
});
