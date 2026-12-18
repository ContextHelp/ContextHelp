import { STANCE_PICKED_ITEM, STANCE_STYLE_DEFAULT, STANCE_STYLE_LABEL, STANCE_STYLES, STANCES, isStance, stanceForKey, stanceSwatch } from './stance';

describe('stance', () => {
  it('draws thumbs at the ends and faces between by default; the five faces stay a choice named Faces', () => {
    expect(STANCE_STYLE_DEFAULT).toBe('thumbs');
    expect(STANCE_STYLES[0]).toBe('thumbs');
    expect(STANCE_STYLES).toContain('face');
    expect(STANCE_STYLE_LABEL.face).toBe('Faces');
  });

  it('orders the five values for keys 1–5', () => {
    expect(['1', '2', '3', '4', '5'].map(stanceForKey)).toEqual([...STANCES]);
    expect(['0', '6', 'a', '1.5', ''].map(stanceForKey)).toEqual([null, null, null, null, null]);
  });

  it('accepts only the typed values', () => {
    expect(isStance('lean-agree')).toBe(true);
    expect(isStance('Agree')).toBe(false);
    expect(isStance(undefined)).toBe(false);
  });

  it('picked item: no fill, a ring and a foreground bar; swatch: the stance fill under a foreground icon', () => {
    expect(STANCE_PICKED_ITEM.split(' ')).toEqual(
      expect.arrayContaining(['data-[state=on]:bg-transparent', 'data-[state=on]:ring-2', 'data-[state=on]:after:bg-foreground']),
    );
    for (const s of STANCES) {
      expect(stanceSwatch(s).split(' ')).toEqual(expect.arrayContaining([`bg-stance-${s}`, 'text-stance-foreground', 'rounded-sm']));
    }
  });
});
