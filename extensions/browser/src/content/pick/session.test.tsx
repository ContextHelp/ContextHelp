/**
 * The side panel's picking on the page: each round shows the staged
 * elements, numbered, and the picker bar (Picking, count, Clear, Done),
 * then answers one click. The bar stays up between rounds; Done, Esc and
 * the panel's stop take it off.
 */
import { act } from '@testing-library/react';
import { userClick, userKey } from '@ideacrafters/page-tools/testing';
import { PickerCancelled } from '@ideacrafters/page-tools';
import { LINGER_MS, PickerCleared, pickStaged, stopPicking } from './session';

let shadows: ShadowRoot[] = [];
const attach = Element.prototype.attachShadow;
beforeEach(() => {
  shadows = [];
  jest.spyOn(Element.prototype, 'attachShadow').mockImplementation(function (this: Element, init) {
    const root = attach.call(this, init);
    shadows.push(root);
    return root;
  });
  document.body.innerHTML = `
    <main>
      <figure class="chart">Reading pace by chapter</figure>
      <blockquote>A question is a note you can come back to.</blockquote>
      <table><tr><td>Sessions per week</td></tr></table>
    </main>`;
});

afterEach(() => {
  act(() => stopPicking());
  jest.useRealTimers();
  jest.restoreAllMocks();
  document.body.innerHTML = '';
});

/** The pick, with its rejection marked handled so a failing test cannot crash the run. */
function round(staged: string[]) {
  let p!: ReturnType<typeof pickStaged>;
  act(() => {
    p = pickStaged({ staged, css: '' });
  });
  p.catch(() => undefined);
  return p;
}

/** The layer's shadow root: the one the session mounted (the picker's own outline root is the other). */
const layer = (): ShadowRoot => {
  const root = shadows.find((s) => s.querySelector('[data-picker-bar]'));
  if (!root) throw new Error('no picker bar on the page');
  return root;
};
const bar = () => layer().querySelector<HTMLElement>('[data-picker-bar]')!;
const button = (name: string) =>
  Array.from(layer().querySelectorAll('button')).find((b) => b.textContent?.trim() === name) as HTMLButtonElement;
const labels = () => Array.from(layer().querySelectorAll('[data-staged-label]'), (e) => e.textContent);
const hosts = () => Array.from(document.documentElement.children).filter((e) => e.localName === 'div');

describe('pickStaged', () => {
  it('design values: the bar has its own elevation; text on 16px lines; Clear and Done 28 tall at 13px, Done semibold', () => {
    round(['main > figure']);
    const c = (el: Element) => (el.getAttribute('class') ?? '').split(/\s+/);
    expect(c(bar())).toContain('shadow-elevation-bar');
    for (const span of Array.from(bar().querySelectorAll(':scope > span')).slice(1)) expect(c(span)).toContain('leading-4');
    expect(c(button('Clear'))).toEqual(expect.arrayContaining(['h-7', 'text-small', 'border-picker-clear-edge']));
    expect(c(bar().querySelector('[aria-live]')!)).toContain('text-picker-count');
    expect(c(button('Done (Esc)'))).toEqual(expect.arrayContaining(['h-7', 'text-small', 'font-semibold']));
  });

  it('shows the bar with the count, and each staged element numbered with its label', () => {
    round(['main > figure', 'main > blockquote']);
    expect(bar().getAttribute('role')).toBe('region');
    expect(bar().getAttribute('aria-label')).toBe('Picking elements');
    expect(bar().textContent).toContain('Picking');
    expect(bar().textContent).toContain('2 staged · click to add, click again to remove');
    expect(button('Clear')).toBeTruthy();
    expect(button('Done (Esc)')).toBeTruthy();
    expect(labels()).toEqual(['1 · figure.chart', '2 · blockquote']);
  });

  it('at the limit the bar says so: a click on the page adds nothing, one on a staged element removes it', () => {
    round(Array.from({ length: 50 }, (_, i) => `main > p:nth-of-type(${i + 1})`));
    expect(bar().textContent).toContain('50 staged · the most one capture holds; click one to remove it');
  });

  it("outlines and the bar's focus ring hold on any page, light or dark: a halo round the outline, the ring in the bar's text colour", () => {
    round(['main > figure']);
    const outline = layer().querySelector('[data-staged-label]')!.parentElement!;
    expect(outline.className).toMatch(/\bring-background\b/);
    for (const name of ['Clear', 'Done (Esc)']) expect(button(name).className).toContain('focus-visible:outline-background!');
  });

  it('nothing staged yet: 0 staged, no labels', () => {
    round([]);
    expect(bar().textContent).toContain('0 staged');
    expect(labels()).toEqual([]);
  });

  it('a staged selector no longer on the page keeps its number for the rest, and draws no label', () => {
    round(['main > aside', 'main > blockquote']);
    expect(bar().textContent).toContain('2 staged');
    expect(labels()).toEqual(['2 · blockquote']);
  });

  it("the user's click answers the element: positions-only selector, markdown, and the label for the panel", async () => {
    const p = round([]);
    act(() => void userClick(document.querySelector('figure')!));
    await expect(p).resolves.toMatchObject({ selector: 'figure', label: 'figure.chart', markdown: expect.stringContaining('Reading pace') });
  });

  it('the bar stays up between rounds, and goes once no next round comes', async () => {
    jest.useFakeTimers();
    const p = round([]);
    act(() => void userClick(document.querySelector('figure')!));
    await p;
    expect(() => bar()).not.toThrow();
    const next = round(['figure']);
    act(() => void jest.advanceTimersByTime(LINGER_MS * 2));
    expect(labels()).toEqual(['1 · figure.chart']);
    act(() => void userClick(document.querySelector('blockquote')!));
    await next;
    act(() => void jest.advanceTimersByTime(LINGER_MS + 1));
    expect(shadows.some((s) => s.isConnected && s.host.isConnected && s.querySelector('[data-picker-bar]'))).toBe(false);
    expect(hosts()).toHaveLength(0);
  });

  it('Done on the bar between rounds: the layer goes, and the next round ends at once as Done does', async () => {
    jest.useFakeTimers();
    const p = round([]);
    act(() => void userClick(document.querySelector('figure')!));
    await p;
    act(() => void userClick(button('Done (Esc)')));
    expect(hosts()).toHaveLength(0);
    await expect(round(['figure'])).rejects.toBeInstanceOf(PickerCancelled);
    expect(hosts()).toHaveLength(0);
  });

  it("the panel's stop between rounds: the layer goes at once, and a later round picks", async () => {
    jest.useFakeTimers();
    const p = round([]);
    act(() => void userClick(document.querySelector('figure')!));
    await p;
    expect(() => bar()).not.toThrow();
    act(() => stopPicking());
    expect(hosts()).toHaveLength(0);
    const later = round([]);
    act(() => void userClick(document.querySelector('blockquote')!));
    await expect(later).resolves.toMatchObject({ selector: 'blockquote' });
  });

  it('Clear on the bar between rounds: the next round ends at once as Clear does', async () => {
    jest.useFakeTimers();
    const p = round([]);
    act(() => void userClick(document.querySelector('figure')!));
    await p;
    act(() => void userClick(button('Clear')));
    await expect(round(['figure'])).rejects.toBeInstanceOf(PickerCleared);
  });

  it('a press between rounds is forgotten once the layer would have gone: a later round picks', async () => {
    jest.useFakeTimers();
    const p = round([]);
    act(() => void userClick(document.querySelector('figure')!));
    await p;
    act(() => void userClick(button('Done (Esc)')));
    act(() => void jest.advanceTimersByTime(LINGER_MS + 1));
    const later = round([]);
    act(() => void userClick(document.querySelector('blockquote')!));
    await expect(later).resolves.toMatchObject({ selector: 'blockquote' });
  });

  it('a click on a staged element answers its place in the staged list; any other click, none', async () => {
    const p = round(['main > aside', 'main > blockquote']);
    act(() => void userClick(document.querySelector('blockquote')!));
    expect((await p).stagedIndex).toBe(1);
    const q = round(['main > blockquote']);
    act(() => void userClick(document.querySelector('figure')!));
    expect((await q).stagedIndex).toBeUndefined();
  });

  it('a staged selector that now names another element: its place goes with the element it names now', async () => {
    // Staged as the first paragraph; one inserted before it takes that place.
    document.querySelector('main')!.insertAdjacentHTML('afterbegin', '<p>Moved down</p>');
    const staged = ['main > p:nth-of-type(1)'];
    document.querySelector('main')!.insertAdjacentHTML('afterbegin', '<p>Inserted</p>');
    const p = round(staged);
    act(() => void userClick(document.querySelectorAll('p')[1]));
    const moved = await p;
    expect(moved.stagedIndex).toBeUndefined();
    const q = round(staged);
    act(() => void userClick(document.querySelectorAll('p')[0]));
    expect((await q).stagedIndex).toBe(0);
  });

  it('a click on the bar is not a pick', async () => {
    const p = round([]);
    let settled = false;
    p.then(() => (settled = true), () => (settled = true));
    act(() => void userClick(bar()));
    await Promise.resolve();
    expect(settled).toBe(false);
  });

  it('Clear: PickerCleared; the bar stays for the next round', async () => {
    const p = round(['figure']);
    act(() => void userClick(button('Clear')));
    await expect(p).rejects.toBeInstanceOf(PickerCleared);
    expect(() => bar()).not.toThrow();
  });

  it('Done (Esc): PickerCancelled, and the layer is gone at once', async () => {
    const p = round(['figure']);
    act(() => void userClick(button('Done (Esc)')));
    await expect(p).rejects.toBeInstanceOf(PickerCancelled);
    expect(hosts()).toHaveLength(0);
  });

  it('Esc on the page: PickerCancelled, the layer gone', async () => {
    const p = round([]);
    act(() => void userKey(window, 'Escape'));
    await expect(p).rejects.toBeInstanceOf(PickerCancelled);
    expect(hosts()).toHaveLength(0);
  });

  it("the panel's stop: PickerCancelled, the layer gone", async () => {
    const p = round(['figure']);
    act(() => stopPicking());
    await expect(p).rejects.toBeInstanceOf(PickerCancelled);
    expect(hosts()).toHaveLength(0);
  });

  it("a page script's click on Clear or Done does nothing", async () => {
    const p = round(['figure']);
    let settled = false;
    p.then(() => (settled = true), () => (settled = true));
    for (const name of ['Clear', 'Done (Esc)'])
      act(() => void button(name).dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, composed: true })));
    // A whole turn, long enough for an abort to settle the round.
    await new Promise((r) => setTimeout(r, 0));
    expect(settled).toBe(false);
    expect(bar()).toBeTruthy();
  });

  it('the layer is one attribute-free host with a closed shadow root', () => {
    round(['figure']);
    const host = layer().host;
    expect(host.attributes).toHaveLength(host.getAttribute('style') !== null ? 1 : 0);
    expect((host as HTMLElement & { shadowRoot: ShadowRoot | null }).shadowRoot).toBeNull();
  });
});
