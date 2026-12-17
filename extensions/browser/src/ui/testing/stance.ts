import { STANCE_LABEL, STANCES } from '../stance';

/**
 * Accessible name of a stance radio, from its label: the rating control
 * names each item by its position and label ("2 of 5, Lean agree").
 */
export function stanceName(label: string): string {
  const i = STANCES.findIndex((s) => STANCE_LABEL[s] === label);
  if (i < 0) throw new Error(`not a stance label: ${label}`);
  return `${i + 1} of ${STANCES.length}, ${label}`;
}
