import { useEffect, useId, useRef } from 'react';
import { Rating, type RatingRef } from '@exo/adapter-react/rating';
import type { RatingItem, RatingOptions } from '@exo/rating';
import { ratingCss, ratingSheet } from '@exo/rating/styles';
import { cn } from '../lib/cn';
import { STANCE_LABEL, STANCES, type Stance } from '../stance';

/** Shown beside a compact picker while no stance is picked. */
export const STANCE_UNSET_HINT = 'optional · none set';

export type StancePickerSize = 'full' | 'compact' | 'toolbar';

/** What each size draws per stance: icon and label (full), or a swatch with an icon. */
export const STANCE_APPEARANCE: Record<StancePickerSize, 'icon-label' | 'swatch'> = {
  full: 'icon-label',
  compact: 'swatch',
  toolbar: 'swatch',
};

/** Control options per size, besides the appearance. */
const SIZE_OPTIONS: Record<StancePickerSize, Pick<RatingOptions, 'variant' | 'size' | 'spacing'>> = {
  full: { variant: 'outline', size: 'default', spacing: 1 },
  compact: { variant: 'outline', size: 'default', spacing: 1 },
  toolbar: { variant: 'default', size: 'lg', spacing: 0.5 },
};

/**
 * Utilities on the control's parts per size (they win over the control's
 * own layer). Full: no tint behind the icon, so each stance's icon keeps
 * >= 3:1 against the surface as a swatch does; the outline stays.
 */
const FULL_CLASSES = { root: 'flex-wrap', item: 'bg-transparent' };
const COMPACT_CLASSES = { root: 'flex-wrap' };
const TOOLBAR_CLASSES = { root: 'flex-nowrap' };

/** The five stances in key order (1–5); icons come from the appearance. */
const ITEMS: RatingItem[] = STANCES.map((s) => ({ value: s, label: STANCE_LABEL[s] }));

/**
 * Put the control's stylesheet into the document or shadow root the picker
 * renders in, once per root: adopted where constructable sheets work, else a
 * `<style>`. Its rules sit in `@layer exo-rating`, which the extension's
 * sheets order before their own layers.
 */
function ensureRatingStyles(node: Node): void {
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
   * `full` (in-page card, options): icon and label per stance. `compact`
   * (side panel): swatch and icon, with dashed outlines and an "optional"
   * hint until a stance is picked. `toolbar` (capture-mode toolbar): large
   * swatches, tight. Every size names each stance for assistive tech.
   */
  size?: StancePickerSize;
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
  label = 'Stance',
  labelledBy,
  disabled,
  className,
}: StancePickerProps) {
  const hintId = useId();
  const ref = useRef<RatingRef>(null);
  const unset = value === null;
  const showHint = size === 'compact' && unset;

  useEffect(() => {
    const root = ref.current?.root;
    if (root) ensureRatingStyles(root);
  }, []);

  const group = (
    <Rating
      ref={ref}
      items={ITEMS}
      appearance={STANCE_APPEARANCE[size]}
      {...SIZE_OPTIONS[size]}
      clearable
      value={value}
      onValueChange={(v) => onChange(v as Stance | null)}
      label={labelledBy ? undefined : label}
      labelledBy={labelledBy}
      describedBy={showHint ? hintId : undefined}
      disabled={disabled}
      classes={size === 'full' ? FULL_CLASSES : size === 'toolbar' ? TOOLBAR_CLASSES : COMPACT_CLASSES}
      data-size={size}
      data-unset={size === 'compact' && unset ? 'true' : undefined}
      className={cn(
        'max-w-full data-[unset=true]:[&_[data-slot=rating-item]]:border-dashed',
        size !== 'compact' && className,
      )}
    />
  );

  if (size !== 'compact') return group;
  return (
    <div className={cn('flex flex-wrap items-center gap-2', className)}>
      {group}
      {showHint && (
        <span id={hintId} className="text-xs text-muted-foreground">
          {STANCE_UNSET_HINT}
        </span>
      )}
    </div>
  );
}
