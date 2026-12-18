import { clsx, type ClassValue } from 'clsx';
import { extendTailwindMerge } from 'tailwind-merge';

/**
 * The theme's type-scale sizes (the --text-* names in src/ui/theme.css).
 * Registered as font sizes so `text-body` and a text colour both survive a
 * merge; tailwind-merge alone would read `text-body` as a colour.
 */
export const TYPE_SCALE = ['caption', 'label', 'small', 'body', 'title', 'h1'] as const;

const twMerge = extendTailwindMerge({ extend: { theme: { text: [...TYPE_SCALE] } } });

/** Join class names; a later Tailwind utility wins over a conflicting earlier one. */
export function cn(...inputs: ClassValue[]): string {
  return twMerge(clsx(inputs));
}
