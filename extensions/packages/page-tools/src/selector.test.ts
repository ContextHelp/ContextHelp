import { SelectorNotUnique, buildSelector, findBySelector } from './selector';

const PAGE = `
  <main id="content">
    <section class="plans css-1x2y3z">
      <div class="plan"><h3>Solo</h3><button class="btn is-active">Get started</button></div>
      <div class="plan"><h3>Pair</h3><button class="Button_root__a1B2c active btn">Get started</button><a>More</a></div>
    </section>
    <p id="twice">a</p><p id="twice">b</p><p id="row-42">c</p>
    <user-card><b>custom tag</b></user-card>
  </main>
  <ul><li>1</li><li>2</li><li><svg><g></g></svg></li></ul>`;

beforeEach(() => {
  document.body.innerHTML = PAGE;
});

describe('buildSelector', () => {
  it.each([
    ['shortest', {}],
    ['anchored', { anchored: true }],
    ['with names', { names: true }],
    ['anchored, with names', { anchored: true, names: true }],
  ])('%s: every element gets a selector that finds it and nothing else', (_, options) => {
    const all = Array.from(document.querySelectorAll('body, body *'));
    expect(all.length).toBeGreaterThan(20);
    for (const el of all) expect(findBySelector(buildSelector(el, options))).toBe(el);
  });

  it('holds no name of the page unless asked to', () => {
    const button = document.querySelectorAll('button')[1];
    expect(buildSelector(button)).toBe('div:nth-of-type(2) > button');
    expect(buildSelector(button, { anchored: true })).toBe('body > main > section > div:nth-of-type(2) > button');
    for (const el of Array.from(document.querySelectorAll('body *'))) {
      expect(buildSelector(el, { anchored: true })).not.toMatch(/plan|btn|content|twice|row|user|card|[#.]/);
    }
  });

  it('names: chosen ids and classes and custom tags, not generated, repeated or passing ones', () => {
    const [first, second] = Array.from(document.querySelectorAll('button'));
    const named = (el: Element) => buildSelector(el, { names: true, anchored: true });
    expect(named(first)).toBe('#content > section.plans > div.plan:nth-of-type(1) > button.btn');
    expect(named(second)).toBe('#content > section.plans > div.plan:nth-of-type(2) > button.btn');
    const paragraphs = Array.from(document.querySelectorAll('p'));
    expect(paragraphs.map(named)).toEqual([1, 2, 3].map((n) => `#content > p:nth-of-type(${n})`));
    expect(named(document.querySelector('b')!)).toBe('#content > user-card > b');
  });

  it('anchored keeps naming the same element when something like it is added; the shortest does not', () => {
    const link = document.querySelector('a')!;
    const short = buildSelector(link);
    const long = buildSelector(link, { anchored: true });
    expect(short).toBe('a');
    document.body.insertAdjacentHTML('beforeend', '<a>Another</a>');
    expect(findBySelector(short)).toBeNull();
    expect(findBySelector(long)).toBe(link);
  });

  it('a detached element has none', () => {
    expect(() => buildSelector(document.createElement('p'), { anchored: true })).toThrow(SelectorNotUnique);
  });
});

describe('findBySelector', () => {
  it('null for none, for several, and for what is no selector', () => {
    expect(findBySelector('nav')).toBeNull();
    expect(findBySelector('button')).toBeNull();
    expect(findBySelector('p:nope(')).toBeNull();
  });
});
