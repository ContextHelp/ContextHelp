import { createContext, useContext, useEffect, useId, useMemo, useRef, type ReactNode } from 'react';
import { Rating, type RatingRef } from '@exo/adapter-react/rating';
import type { RatingItem, RatingOptions } from '@exo/rating';
import { ratingCss, ratingSheet } from '@exo/rating/styles';
import { cn } from '../lib/cn';
import '../stance-thumbs';
import { STANCE_LABEL, STANCE_STYLE_DEFAULT, STANCES, isStanceStyle, type Stance, type StanceStyle } from '../stance';

/** Shown beside a compact picker: the keys that pick a stance. */
export const STANCE_KEYS_HINT = 'keys 1 to 5';

export type StancePickerSize = 'full' | 'compact' | 'toolbar';

/**
 * The stance style the pickers below draw in (options' Stance style): a
 * page provides the saved one, the in-page card and bar the one the worker
 * answered. None provided, or one not offered: the default (thumbs and faces).
 */
const StanceStyleContext = createContext<StanceStyle>(STANCE_STYLE_DEFAULT);

export function StanceStyleProvider({ value, children }: { value: StanceStyle; children?: ReactNode }) {
  return <StanceStyleContext.Provider value={isStanceStyle(value) ? value : STANCE_STYLE_DEFAULT}>{children}</StanceStyleContext.Provider>;
}

/**
 * Control options per size: the scale only (the style draws the stances).
 * Items at least 6px apart at every size (8px in the panel): the focus
 * ring reaches 4px past an item and stays clear of the next one.
 */
const SIZE_OPTIONS: Record<StancePickerSize, Pick<RatingOptions, 'variant' | 'size' | 'spacing'>> = {
  full: { variant: 'outline', size: 'default', spacing: 1.5 },
  compact: { variant: 'outline', size: 'default', spacing: 2 },
  toolbar: { variant: 'default', size: 'lg', spacing: 1.5 },
};

/** Utilities on the control's root per size (they win over the control's own layer). */
const ROOT_CLASS: Record<StancePickerSize, string> = { full: 'flex-wrap', compact: 'flex-wrap', toolbar: 'flex-nowrap' };

/**
 * Utilities on the control's items per style. Icon and label: no tint
 * behind the icon, so each stance's icon keeps >= 3:1 against the surface
 * as a swatch does; the outline stays. Face: the picked face is ringed on
 * its own edge (border and a 1px inset shadow, 2px in all) in its stance
 * colour over a tint of it (--stance-tint), no bar under the glyph (the
 * control's own bar is turned off), as drawn; the others keep
 * full contrast (no fade). Keyboard focus is the shared focus ring, 2px
 * clear of the tile: outside the picked ring, in --ring, its gap
 * transparent over whatever surface the picker sits on; the focused face
 * paints above its neighbours. The two rings differ in place, not hue: the
 * ring's teal is close to the green, teal and blue stances. Thumbs and faces
 * draw as the faces do.
 */
const FACE_ITEM = cn(
  'focus-visible:focus-ring focus-visible:z-10',
  // Under the pointer: a darker edge, no ring round the tile.
  'hover:not-data-[state=on]:shadow-none hover:not-data-[state=on]:border-border-stronger',
  'data-[state=on]:bg-[color-mix(in_oklch,var(--exo-rating-stroke)_var(--stance-tint),var(--background))]',
  'data-[state=on]:border-[var(--exo-rating-stroke)]',
  'data-[state=on]:shadow-[inset_0_0_0_1px_var(--exo-rating-stroke)]',
  'data-[state=on]:after:content-none',
);

const ITEM_CLASS: Partial<Record<StanceStyle, string>> = {
  'icon-label': 'bg-transparent',
  thumbs: FACE_ITEM,
  face: FACE_ITEM,
};

/**
 * Extra item utilities for the face style at the compact size (the side
 * panel and the options page's Defaults): tiles filled
 * with the surface (--card), 18px icons on the 36px tiles, a heavier
 * stroke on the picked one. The picked tint
 * mixes over --secondary (white), as the design's picked tile: over the
 * light surface agree and lean agree would fall under 3:1 on their own
 * tint. In dark the design lays the stance colour at --stance-tint over
 * the ground, not the surface: a plain sRGB blend into --background.
 */
const COMPACT_FACE_ITEM = cn(
  'bg-card [&_svg]:size-[18px] data-[state=on]:[&_svg]:stroke-[2.2]',
  'data-[state=on]:bg-[color-mix(in_oklch,var(--exo-rating-stroke)_var(--stance-tint),var(--secondary))]',
  'dark:data-[state=on]:bg-[color-mix(in_srgb,var(--exo-rating-stroke)_var(--stance-tint),var(--background))]',
);

/**
 * Extra item utilities for the face style at the full size (in-page
 * card): white tiles, 17px icons, a heavier stroke on the picked one,
 * the picked tint mixed over the tile's white.
 */
const FULL_FACE_ITEM = cn(
  'bg-secondary [&_svg]:size-[17px] data-[state=on]:[&_svg]:stroke-[2.2]',
  'data-[state=on]:bg-[color-mix(in_oklch,var(--exo-rating-stroke)_var(--stance-tint),var(--secondary))]',
);

/** The five stances in key order (1–5); icons come from the style. */
export const STANCE_ITEMS: RatingItem[] = STANCES.map((s) => ({ value: s, label: STANCE_LABEL[s] }));

/**
 * The Stance style field's tiles (the shared appearance picker on Defaults)
 * as the design draws them: a column of 202px
 * tiles 8 apart (Icon and label spans the field), each white with the
 * line, r12, 12 / 6 / 10 padding, the preview over a 12/16 label; the
 * picked one on the info fill with a 2px line in the ring colour and a
 * semibold label, no ring or bar of the control's own. Preview cells
 * 32x32 r8 with the line and 16px icons (thumbs on white, faces and emoji
 * on the surface; each emoji in a 1em text box centred in the cell, the
 * glyph running past the box's end, so it sits right of centre as drawn);
 * swatch cells 32x24 r6 with 14px icons; Icon and label cells py 6 / px 12 on the stance at 15%, icon over a 12/16 label. The
 * picker's tile rule reaches the preview cells too (height auto, padding),
 * so every cell size is set here.
 */
export const STANCE_STYLE_PICKER_CLASSES = {
  root: 'flex w-full flex-col items-start gap-2',
  item: cn(
    'w-[202px] max-w-full gap-2 rounded-xl border-border bg-secondary px-1.5 pt-3 pb-2.5 shadow-none data-[value=icon-label]:w-full',
    'data-[state=on]:border-2 data-[state=on]:border-ring data-[state=on]:bg-info-bg data-[state=on]:shadow-none data-[state=on]:after:content-none',
    '[&>[data-part=label]]:text-label [&>[data-part=label]]:font-medium data-[state=on]:[&>[data-part=label]]:font-semibold',
    '[&_[data-slot=rating-preview]]:max-w-full [&_[data-slot=rating-preview]]:flex-wrap [&_[data-slot=rating-preview]]:justify-center [&_[data-slot=rating-preview]]:gap-1',
    '[&_[data-slot=rating-preview]>[data-slot=rating-item]]:size-8 [&_[data-slot=rating-preview]>[data-slot=rating-item]]:min-w-8 [&_[data-slot=rating-preview]>[data-slot=rating-item]]:gap-0 [&_[data-slot=rating-preview]>[data-slot=rating-item]]:rounded-md [&_[data-slot=rating-preview]>[data-slot=rating-item]]:border-border [&_[data-slot=rating-preview]>[data-slot=rating-item]]:p-0',
    '[&_[data-slot=rating-preview]_svg]:size-4',
    '[&_[data-slot=rating-preview][data-appearance=thumbs]>[data-slot=rating-item]]:bg-raised [&_[data-slot=rating-preview][data-appearance=face]>[data-slot=rating-item]]:bg-card [&_[data-slot=rating-preview][data-appearance=emoji]>[data-slot=rating-item]]:bg-card [&_[data-slot=rating-preview][data-appearance=emoji]>[data-slot=rating-item]]:text-[16px]/[20px] [&_[data-slot=rating-preview][data-appearance=emoji]_[data-part=icon]]:w-[1em] [&_[data-slot=rating-preview][data-appearance=emoji]_[data-part=icon]]:whitespace-nowrap',
    '[&_[data-slot=rating-preview][data-appearance=swatch]>[data-slot=rating-item]]:h-6 [&_[data-slot=rating-preview][data-appearance=swatch]>[data-slot=rating-item]]:rounded-[6px] [&_[data-slot=rating-preview][data-appearance=swatch]>[data-slot=rating-item]]:border-0 [&_[data-slot=rating-preview][data-appearance=swatch]_svg]:size-3.5',
    '[&_[data-slot=rating-preview][data-appearance=icon-label]>[data-slot=rating-item]]:size-auto [&_[data-slot=rating-preview][data-appearance=icon-label]>[data-slot=rating-item]]:flex-col [&_[data-slot=rating-preview][data-appearance=icon-label]>[data-slot=rating-item]]:gap-1 [&_[data-slot=rating-preview][data-appearance=icon-label]>[data-slot=rating-item]]:px-3 [&_[data-slot=rating-preview][data-appearance=icon-label]>[data-slot=rating-item]]:py-1.5 [&_[data-slot=rating-preview][data-appearance=icon-label]>[data-slot=rating-item]]:bg-[color-mix(in_srgb,var(--exo-rating-stroke)_15%,transparent)]',
    '[&_[data-slot=rating-preview]_[data-part=label]]:text-label [&_[data-slot=rating-preview]_[data-part=label]]:font-medium',
  ),
};

/**
 * Put the control's stylesheet into the document or shadow root the picker
 * renders in, once per root: adopted where constructable sheets work, else a
 * `<style>`. Its rules sit in `@layer exo-rating`, which the extension's
 * sheets order before their own layers.
 */
export function ensureRatingStyles(node: Node): void {
  const root = node.getRootNode() as Document | ShadowRoot;
  const isDoc = root.nodeType === Node.DOCUMENT_NODE;
  const isShadow = root.nodeType === Node.DOCUMENT_FRAGMENT_NODE && 'host' in root;
  if (!isDoc && !isShadow) return;
  const sheet = ratingSheet();
  if (sheet && 'adoptedStyleSheets' in root) {
    if (!root.adoptedStyleSheets.includes(sheet)) root.adoptedStyleSheets = [...root.adoptedStyleSheets, sheet];
    return;
  }
  if (root.querySelector('style[data-exo-rating]')) return;
  const doc = isDoc ? (root as Document) : (root.ownerDocument ?? document);
  const style = doc.createElement('style');
  style.setAttribute('data-exo-rating', '');
  style.textContent = ratingCss();
  (isDoc ? (root as Document).head : root).append(style);
}

export interface StancePickerProps {
  value: Stance | null;
  /** Called with the picked stance; null when the picked stance is picked again. */
  onChange: (next: Stance | null) => void;
  /**
   * The scale; what each stance draws is the stance style's. `full`
   * (in-page card) at 34px; `compact` (side panel, options' stance
   * defaults) at 36px, with the keys hint beside it unless `keysHint` is
   * false; `toolbar` (capture-mode toolbar): large. Every size names each
   * stance for assistive tech.
   */
  size?: StancePickerSize;
  /**
   * The keys line ("keys 1 to 5") beside a `compact` picker; true unless
   * a page shows the tiles alone (options' stance defaults).
   */
  keysHint?: boolean;
  /** Accessible name, when no visible label names the picker. */
  label?: string;
  /** id of a visible element naming the picker; wins over `label`. */
  labelledBy?: string;
  disabled?: boolean;
  className?: string;
}

/**
 * Five-stance picker on the shared rating control: a radiogroup of five
 * radios (the picked one is checked), keys 1–5 and arrows while focus is
 * inside, picking the picked one again clears it. Every stance carries an
 * icon and a name, never colour alone.
 */
export function StancePicker({
  value,
  onChange,
  size = 'full',
  keysHint = true,
  label = 'Stance',
  labelledBy,
  disabled,
  className,
}: StancePickerProps) {
  const hintId = useId();
  const ref = useRef<RatingRef>(null);
  const style = useContext(StanceStyleContext);
  const classes = useMemo(() => {
    const faces = style === 'face' || style === 'thumbs';
    const item = faces ? cn(ITEM_CLASS[style], size === 'full' && FULL_FACE_ITEM, size === 'compact' && COMPACT_FACE_ITEM) : ITEM_CLASS[style];
    return item ? { root: ROOT_CLASS[size], item } : { root: ROOT_CLASS[size] };
  }, [size, style]);
  const showHint = size === 'compact' && keysHint;

  useEffect(() => {
    const root = ref.current?.root;
    if (root) ensureRatingStyles(root);
  }, []);

  const group = (
    <Rating
      ref={ref}
      items={STANCE_ITEMS}
      appearance={style}
      {...SIZE_OPTIONS[size]}
      clearable
      value={value}
      onValueChange={(v) => onChange(v as Stance | null)}
      label={labelledBy ? undefined : label}
      labelledBy={labelledBy}
      describedBy={showHint ? hintId : undefined}
      disabled={disabled}
      classes={classes}
      data-size={size}
      className={cn(
        'max-w-full',
        size === 'compact' ? '[--exo-rating-size:36px]' : size === 'full' && '[--exo-rating-size:34px]',
        !showHint && className,
      )}
    />
  );

  if (!showHint) return group;
  return (
    <div className={cn('flex flex-wrap items-center gap-2', className)}>
      {group}
      <span id={hintId} className="pl-1 text-caption text-muted-foreground">
        {STANCE_KEYS_HINT}
      </span>
    </div>
  );
}
