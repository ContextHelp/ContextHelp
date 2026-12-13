import { STANCES, isStance, stanceForKey } from './stance';

describe('stance', () => {
  it('orders the five values for keys 1–5', () => {
    expect(['1', '2', '3', '4', '5'].map(stanceForKey)).toEqual([...STANCES]);
    expect(['0', '6', 'a', '1.5', ''].map(stanceForKey)).toEqual([null, null, null, null, null]);
  });

  it('accepts only the typed values', () => {
    expect(isStance('lean-agree')).toBe(true);
    expect(isStance('Agree')).toBe(false);
    expect(isStance(undefined)).toBe(false);
  });
});
