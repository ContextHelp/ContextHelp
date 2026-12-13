/**
 * Pending marks: each staged passage is painted with the CSS Custom
 * Highlight API under one neutral name, until its capture leaves.
 */
import { MARK_NAME, createMarks } from './marks';

class FakeHighlight {
  readonly ranges: Range[];
  constructor(...ranges: Range[]) {
    this.ranges = ranges;
  }
}

function env() {
  const registry = new Map<string, FakeHighlight>();
  return { registry, api: { registry, Highlight: FakeHighlight as unknown as new (...r: Range[]) => unknown } };
}

const range = () => document.createRange();

afterEach(() => document.head.querySelectorAll('style').forEach((s) => s.remove()));

describe('pending marks', () => {
  it('paints every pending passage under one neutral name; removing one keeps the others', () => {
    const { registry, api } = env();
    const marks = createMarks(document, api);
    const [a, b] = [range(), range()];
    marks.add('c1', a);
    marks.add('c2', b);
    expect(registry.get(MARK_NAME)?.ranges).toEqual([a, b]);
    expect(marks.remove('c1')).toBe(true);
    expect(marks.remove('c1')).toBe(false);
    expect(registry.get(MARK_NAME)?.ranges).toEqual([b]);
    marks.clear();
    expect(registry.has(MARK_NAME)).toBe(false);
  });

  it('injects its stylesheet once, in system colours, naming no stance', () => {
    const { api } = env();
    const marks = createMarks(document, api);
    marks.add('c1', range());
    marks.add('c2', range());
    const styles = Array.from(document.head.querySelectorAll('style'));
    expect(styles).toHaveLength(1);
    expect(styles[0].textContent).toBe(`::highlight(${MARK_NAME}){background-color:Mark;color:MarkText}`);
    expect(MARK_NAME).not.toMatch(/agree|neutral|disagree|stance/);
  });

  it('paints nothing, and fails nothing, where the browser has no highlight API', () => {
    const marks = createMarks(document, null);
    expect(() => {
      marks.add('c1', range());
      marks.remove('c1');
      marks.clear();
    }).not.toThrow();
    expect(document.head.querySelector('style')).toBeNull();
  });
});
