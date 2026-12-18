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

/** Non-color cue carried by every stance badge and filter swatch next to its color. */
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
 * Picked toggle item of a toggle row (the stance filter, other single
 * choices): no item fill (the toggle's --accent would sink a swatch under
 * 3:1); a ring and a foreground bar along its bottom edge carry it instead.
 */
export const STANCE_PICKED_ITEM = cn(
  'relative gap-1.5 data-[state=on]:bg-transparent data-[state=on]:ring-2 data-[state=on]:ring-ring',
  'data-[state=on]:after:absolute data-[state=on]:after:inset-x-1.5 data-[state=on]:after:bottom-0.5 data-[state=on]:after:h-0.5 data-[state=on]:after:rounded-full data-[state=on]:after:bg-foreground',
);

/** The swatch behind a stance's icon in a toggle row: its fill under a foreground icon. */
export function stanceSwatch(stance: Stance): string {
  return cn('inline-flex size-4 items-center justify-center rounded-sm text-stance-foreground', STANCE_FILL[stance]);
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

/**
 * How a stance picker draws each stance: the shared rating control's
 * appearances, in the order options offers them. Chosen in options; the
 * same for every picker, whatever its size. `thumbs` (thumbs at the ends,
 * faces between) is registered by ./stance-thumbs; `face` is the five faces.
 */
export const STANCE_STYLES = ['thumbs', 'face', 'swatch', 'emoji', 'icon-label'] as const;
export type StanceStyle = (typeof STANCE_STYLES)[number];

/**
 * The style while none is chosen, and for a stored one no longer offered:
 * thumbs and faces. Nothing stores it, so a style chosen before stays as
 * chosen.
 */
export const STANCE_STYLE_DEFAULT: StanceStyle = 'thumbs';

/** Each style's name in options. */
export const STANCE_STYLE_LABEL: Record<StanceStyle, string> = {
  thumbs: 'Thumbs and faces',
  face: 'Faces',
  swatch: 'Swatch',
  emoji: 'Emoji',
  'icon-label': 'Icon and label',
};

export function isStanceStyle(v: unknown): v is StanceStyle {
  return typeof v === 'string' && (STANCE_STYLES as readonly string[]).includes(v);
}
