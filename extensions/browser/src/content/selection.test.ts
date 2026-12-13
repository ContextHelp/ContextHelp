import { NoSelection, nearestHeading, quoteAnchor, selectionText } from './selection';

function setup(html: string): void {
  document.body.innerHTML = html;
}

function rangeOver(node: Node, start: number, end: number): Range {
  const r = document.createRange();
  r.setStart(node, start);
  r.setEnd(node, end);
  return r;
}

function textOf(sel: string): Text {
  return document.querySelector(sel)!.firstChild as Text;
}

afterEach(() => {
  document.getSelection()?.removeAllRanges();
  document.body.innerHTML = '';
});

describe('nearestHeading', () => {
  beforeEach(() =>
    setup(`<h1>Doc</h1><p id="intro">Intro text.</p>
      <section><h2>Setup</h2><div><p id="a">Install the tool first.</p></div></section>
      <h3>Deep <em>dive</em></h3><p id="b">More words here.</p>`),
  );

  it('closest h1-h6 before the selection start, across nesting', () => {
    expect(nearestHeading(rangeOver(textOf('#a'), 0, 7))).toBe('Setup');
    expect(nearestHeading(rangeOver(textOf('#intro'), 0, 5))).toBe('Doc');
  });

  it('heading text is whitespace-normalised, inline markup flattened', () => {
    expect(nearestHeading(rangeOver(textOf('#b'), 0, 4))).toBe('Deep dive');
  });

  it('selection inside a heading returns that heading', () => {
    expect(nearestHeading(rangeOver(textOf('h2'), 1, 3))).toBe('Setup');
  });

  it('no heading before the start: undefined', () => {
    setup('<p id="x">Nothing above.</p><h2>After</h2>');
    expect(nearestHeading(rangeOver(textOf('#x'), 0, 4))).toBeUndefined();
  });
});

describe('quoteAnchor', () => {
  it('exact plus 32 chars of normalised context each side', () => {
    const before = 'Alpha beta gamma delta epsilon zeta eta theta';
    const after = 'iota kappa lambda mu nu xi omicron pi rho';
    setup(`<p id="p">${before}   TARGET\n  WORDS ${after}</p>`);
    const text = textOf('#p');
    const start = before.length + 3;
    const anchor = quoteAnchor(rangeOver(text, start, start + 'TARGET\n  WORDS'.length));
    expect(anchor.exact).toBe('TARGET WORDS');
    expect(anchor.prefix).toBe(`${before} `.slice(-32));
    expect(anchor.suffix).toBe(` ${after}`.slice(0, 32));
    expect(anchor.prefix).toHaveLength(32);
    expect(anchor.suffix).toHaveLength(32);
  });

  it('context spans element boundaries; short context is not padded', () => {
    setup('<h2>Hi</h2><p id="p">Some <b>bold</b> words</p>');
    const anchor = quoteAnchor(rangeOver(textOf('b'), 0, 4));
    expect(anchor).toEqual({ exact: 'bold', prefix: 'HiSome ', suffix: ' words' });
  });

  it('leading and trailing selection whitespace moves to the context', () => {
    setup('<p id="p">one two three</p>');
    const anchor = quoteAnchor(rangeOver(textOf('#p'), 3, 8));
    expect(anchor).toEqual({ exact: 'two', prefix: 'one ', suffix: ' three' });
  });

  it('never splits a surrogate pair at the 32-char edge', () => {
    setup(`<p id="p">${'😀'.repeat(40)}X</p>`);
    const p = textOf('#p');
    const anchor = quoteAnchor(rangeOver(p, 80, 81));
    expect(anchor.exact).toBe('X');
    expect(Array.from(anchor.prefix)).toHaveLength(32);
    expect(anchor.prefix).not.toMatch(/^[\uDC00-\uDFFF]/);
  });
});

describe('selectionText', () => {
  it('returns the current selection, trimmed', () => {
    setup('<p id="p">  pick me  </p>');
    document.getSelection()!.addRange(rangeOver(textOf('#p'), 0, 11));
    expect(selectionText()).toBe('pick me');
  });

  it('throws NoSelection when nothing is selected', () => {
    setup('<p>x</p>');
    expect(() => selectionText()).toThrow(NoSelection);
  });
});
