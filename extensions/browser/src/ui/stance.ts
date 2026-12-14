import {
  ChevronDown,
  ChevronUp,
  ChevronsDown,
  ChevronsUp,
  Equal,
  type LucideIcon,
} from 'lucide-react';
import { cn } from './lib/cn';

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

/**
 * Picked toggle item of a stance row (picker, filter): no item fill (the
 * toggle's --accent would sink a swatch under 3:1); a ring and a foreground
 * bar along its bottom edge carry it instead.
 */
export const STANCE_PICKED_ITEM = cn(
  'relative gap-1.5 data-[state=on]:bg-transparent data-[state=on]:ring-2 data-[state=on]:ring-ring',
  'data-[state=on]:after:absolute data-[state=on]:after:inset-x-1.5 data-[state=on]:after:bottom-0.5 data-[state=on]:after:h-0.5 data-[state=on]:after:rounded-full data-[state=on]:after:bg-foreground',
);

/** The swatch behind a stance's icon: its fill under a foreground icon; `lg` for the toolbar. */
export function stanceSwatch(stance: Stance, size: 'sm' | 'lg' = 'sm'): string {
  return cn(
    'inline-flex items-center justify-center rounded-sm text-stance-foreground',
    size === 'lg' ? 'size-5' : 'size-4',
    STANCE_FILL[stance],
  );
}

/** The stances counted "for" in a spread ("8 for, 3 against"). */
export const STANCE_FOR: readonly Stance[] = ['agree', 'lean-agree'];
/** The stances counted "against" in a spread. */
export const STANCE_AGAINST: readonly Stance[] = ['lean-disagree', 'disagree'];

/** Stance bound to a number key (`'1'`…`'5'`), or null. */
export function stanceForKey(key: string): Stance | null {
  const i = Number(key) - 1;
  return Number.isInteger(i) && i >= 0 && i < STANCES.length ? STANCES[i] : null;
}

export function isStance(v: unknown): v is Stance {
  return typeof v === 'string' && (STANCES as readonly string[]).includes(v);
}
