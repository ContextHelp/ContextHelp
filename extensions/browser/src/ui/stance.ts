import {
  ChevronDown,
  ChevronUp,
  ChevronsDown,
  ChevronsUp,
  Equal,
  type LucideIcon,
} from 'lucide-react';

/** The five stance values, in picker order (keys 1–5). */
export const STANCES = ['agree', 'lean-agree', 'neutral', 'lean-disagree', 'disagree'] as const;
export type Stance = (typeof STANCES)[number];

export const STANCE_LABEL: Record<Stance, string> = {
  agree: 'Agree',
  'lean-agree': 'Lean agree',
  neutral: 'Neutral',
  'lean-disagree': 'Lean disagree',
  disagree: 'Disagree',
};

/** Non-color cue carried by every swatch next to its color. */
export const STANCE_ICON: Record<Stance, LucideIcon> = {
  agree: ChevronsUp,
  'lean-agree': ChevronUp,
  neutral: Equal,
  'lean-disagree': ChevronDown,
  disagree: ChevronsDown,
};

/**
 * Token-backed fill per stance (`none` = unset). Spelled out in full so the
 * Tailwind scanner sees every class.
 */
export const STANCE_FILL: Record<Stance | 'none', string> = {
  agree: 'bg-stance-agree',
  'lean-agree': 'bg-stance-lean-agree',
  neutral: 'bg-stance-neutral',
  'lean-disagree': 'bg-stance-lean-disagree',
  disagree: 'bg-stance-disagree',
  none: 'bg-stance-none',
};

/** Stance bound to a number key (`'1'`…`'5'`), or null. */
export function stanceForKey(key: string): Stance | null {
  const i = Number(key) - 1;
  return Number.isInteger(i) && i >= 0 && i < STANCES.length ? STANCES[i] : null;
}

export function isStance(v: unknown): v is Stance {
  return typeof v === 'string' && (STANCES as readonly string[]).includes(v);
}
