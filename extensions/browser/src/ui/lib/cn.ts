import { clsx, type ClassValue } from 'clsx';
import { extendTailwindMerge } from 'tailwind-merge';

/**
 * The theme's type-scale sizes (the --text-* names in src/ui/theme.css).
 * Registered as font sizes so `text-body` and a text colour both survive a
 * merge; tailwind-merge alone would read `text-body` as a colour.
 */
export const TYPE_SCALE = ['caption', 'label', 'small', 'body', 'heading', 'title', 'h1'] as const;

/**
 * The theme's elevations (the --shadow-* names in src/ui/theme.css).
 * Registered as shadows so `shadow-elevation-card` replaces a primitive's
 * stock `shadow-sm`; unregistered, tailwind-merge reads it as a shadow
 * colour, keeps both, and the stock shadow can win in the stylesheet.
 */
export const ELEVATIONS = ['elevation-pop', 'elevation-card', 'elevation-bar'] as const;

const twMerge = extendTailwindMerge({ extend: { theme: { text: [...TYPE_SCALE], shadow: [...ELEVATIONS] } } });

/** Join class names; a later Tailwind utility wins over a conflicting earlier one. */
export function cn(...inputs: ClassValue[]): string {
  return twMerge(clsx(inputs));
}
