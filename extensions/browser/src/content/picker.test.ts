import { userClick, userDispatch, userKey } from '@ideacrafters/page-tools/testing';
import { PickerCancelled, buildSelector } from '@ideacrafters/page-tools';
import { spans } from '@ideacrafters/redact';
import { isPositionSelector } from '../models/selection-draft';
import { startPicker } from './picker';

declare const __dirname: string;
declare const require: (id: string) => unknown;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, enc: 'utf8'): string };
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

/**
 * Whether `sel` is made of standard tag names and positions only: steps of
 * `tag`, `tag:nth-of-type(n)` or `*:nth-child(n)` joined by ` > `.
 */
/** The shape the worker holds element selectors to: tag names and positions only. */
const positionsOnly = (sel: string): boolean => isPositionSelector(sel);

describe('buildSelector', () => {
  it('names a lone element by its tag', () => {
    document.body.innerHTML = '<div><table id="rainfall"><tr><td>1</td></tr></table></div>';
    expect(buildSelector(document.querySelector('table')!)).toBe('table');
  });

  it('builds a path of positions that resolves to the same element', () => {
    document.body.innerHTML = `
      <div class="post"><p class="lead">a</p><p class="lead">b</p></div>
      <div class="post"><p class="lead">c</p><p class="lead">d</p></div>`;
    const target = document.querySelectorAll('p')[3];
    const sel = buildSelector(target);
    expect(sel).toBe('div:nth-of-type(2) > p:nth-of-type(2)');
    expect(document.querySelectorAll(sel)).toHaveLength(1);
    expect(document.querySelector(sel)).toBe(target);
  });

  it('stops at the first level that names one element', () => {
    document.body.innerHTML =
      '<div><div><div><div><div><div><div><span>x</span></div></div></div></div></div></div></div>';
    expect(buildSelector(document.querySelector('span')!)).toBe('span');
  });

  it('climbs to the root when nothing shorter names one element', () => {
    const branch = '<section><div><div><div><div><div><p>x</p></div></div></div></div></div></section>';
    document.body.innerHTML = branch + branch;
    const target = document.querySelectorAll('p')[1];
    const sel = buildSelector(target);
    expect(document.querySelectorAll(sel)).toHaveLength(1);
    expect(document.querySelector(sel)).toBe(target);
    expect(positionsOnly(sel)).toBe(true);
  });

  it('a detached element: SelectorNotUnique', () => {
    expect(() => buildSelector(document.createElement('p'))).toThrow(expect.objectContaining({ name: 'SelectorNotUnique' }));
  });
});

const fixture = JSON.parse(readFileSync(join(__dirname, '..', '..', '..', 'packages', 'redact', 'src', 'testdata', 'parity.json'), 'utf8')) as {
  cases: { spans: { text: string }[] }[];
};
/** Every text the shared redaction fixture marks as a secret, once each. */
const SECRETS = [...new Set(fixture.cases.flatMap((c) => c.spans.map((x) => x.text)))];

describe('selectors carry no page values', () => {
  /** The selector of the element marked `data-target` under `markup`, checked to name it and to be positions only. */
  function selectorIn(markup: string): string {
    document.body.innerHTML = `<main><p>before</p>${markup}<p>after</p></main><main><p>other</p></main>`;
    const target = document.querySelector('[data-target]')!;
    const sel = buildSelector(target);
    expect(document.querySelectorAll(sel)).toHaveLength(1);
    expect(document.querySelector(sel)).toBe(target);
    expect(positionsOnly(sel)).toBe(true);
    return sel;
  }

  it('never names an attribute: no [attr], no data-* value, no href, title or aria text', () => {
    const sel = selectorIn(
      '<p data-target data-user="jane.doe@example.com" data-token="tok_live_9f8e7d" href="/u/jane" title="Jane Doe" aria-label="Jane\'s account">x</p>', // gitleaks:allow attribute value, not a key
    );
    expect(sel).not.toMatch(/\[|jane|tok_|9f8e|Doe|account/i);
  });

  it.each([
    ['a short plain id', 'id="jsmith"', 'jsmith'],
    ['a long id', 'id="customer-account-summary-panel"', 'customer'],
    ['a random id', 'id="a8f3c2d9"', 'a8f3'],
    ['a lowercase random id', 'id="tok-kq7zvxbwpl"', 'kq7z'],
    ['a numbered id', 'id="post-48213"', '48213'],
    ['a uuid id', 'id="0f8fad5b-d9cb-469f-a165-70867728950e"', '0f8f'],
    ['an email in an id', 'id="jane.doe@example.com"', 'jane'],
    ['a plain class', 'class="chart"', 'chart'],
    ['a username in a class', 'class="profile-jsmith"', 'jsmith'],
    ['a short number in a class', 'class="pin-48"', 'pin'],
    ['a hashed class', 'class="css-1q2w3e4"', 'css-'],
    ['a class holding a token', 'class="ghp_abcdefghijklmnopqrstuvwxyz0123456789"', 'ghp_'],
  ])('leaves out %s', (_name, attr, leak) => {
    expect(selectorIn(`<p data-target ${attr}>x</p>`)).not.toContain(leak);
  });

  it('names a custom element and a custom ancestor by position, never by their tag', () => {
    const sel = selectorIn('<user-jane-doe-4821><acct-4111111111111111><p data-target>x</p></acct-4111111111111111></user-jane-doe-4821>');
    expect(sel).not.toMatch(/jane|4821|acct|4111/);
    // A custom ancestor shows up as a position when the path needs it.
    document.body.innerHTML = '<user-jane><p>a</p></user-jane><user-jane><p>b</p></user-jane>';
    const second = document.querySelectorAll('p')[1];
    const path = buildSelector(second);
    expect(path).toBe('*:nth-child(2) > p');
    expect(document.querySelector(path)).toBe(second);
  });

  it('names an unknown tag with no hyphen by position too', () => {
    expect(selectorIn('<jsmith data-target>x</jsmith>')).not.toContain('jsmith');
  });

  it('names SVG and MathML elements by position when their name is not a known SVG one: the page writes those names', () => {
    expect(selectorIn('<svg><janedoe42 data-target></janedoe42></svg>')).not.toContain('janedoe42');
    expect(selectorIn('<svg><g><accttok9f3 data-target></accttok9f3></g></svg>')).not.toContain('accttok9f3');
    expect(selectorIn('<math><mysecretname data-target>x</mysecretname></math>')).not.toContain('mysecretname');
    // MathML has one interface for every name, known or not: every MathML element goes by position.
    expect(selectorIn('<math data-target><mi>x</mi></math>')).not.toMatch(/\bmath\b/);
    // A known SVG element keeps its tag (jsdom knows few SVG interfaces; svg is one).
    expect(selectorIn('<svg data-target><g></g></svg>')).toMatch(/\bsvg$/);
  });

  it('names an element of any other namespace by position', () => {
    document.body.innerHTML = '<main><p>before</p></main>';
    const el = document.createElementNS('urn:x', 'jdoe');
    el.setAttribute('data-target', '');
    document.querySelector('main')!.append(el);
    const sel = buildSelector(el);
    expect(sel).not.toContain('jdoe');
    expect(document.querySelector(sel)).toBe(el);
    expect(positionsOnly(sel)).toBe(true);
  });

  it.each(SECRETS.map((s) => [s]))('leaves out the fixture secret %j as an id, a class, a plain-name class and a data value', (secret) => {
    const attr = secret.replace(/&/g, '&amp;').replace(/"/g, '&quot;');
    const plain = secret.replace(/\W+/g, '-');
    for (const markup of [
      `<p data-target id="${attr}">x</p>`,
      `<p data-target class="${attr}">x</p>`,
      `<p data-target class="p-${plain}">x</p>`,
      `<p data-target data-v="${attr}">x</p>`,
    ]) {
      const sel = selectorIn(markup);
      for (const word of secret.split(/\W+/).filter((w) => w.length >= 3)) expect(sel).not.toContain(word);
      expect(spans(sel)).toEqual([]);
    }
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

  it('the hover outline is two tones from the theme, ink and a halo of the ground: it shows on a light or a dark page; system colours under forced colours', async () => {
    const shadows: ShadowRoot[] = [];
    const attach = Element.prototype.attachShadow;
    const spy = jest.spyOn(Element.prototype, 'attachShadow').mockImplementation(function (this: Element, init) {
      const root = attach.call(this, init);
      shadows.push(root);
      return root;
    });
    const picked = pick();
    spy.mockRestore();
    const css = shadows[0].querySelector('style')!.textContent!;
    expect(css).toContain('border: 2px dashed var(--foreground)');
    expect(css).toContain('box-shadow: 0 0 0 2px var(--background)');
    expect(css).not.toMatch(/#[0-9a-f]{3,8}\b|rgb\(/i);
    expect(css).toMatch(/@media \(forced-colors: active\)\s*{\s*div\s*{[^}]*border-color: CanvasText;[^}]*box-shadow: 0 0 0 2px Canvas;[^}]*background: transparent;/);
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
