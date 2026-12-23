import { ChevronDown } from 'lucide-react';
import { useCallback, useEffect, useRef, useState } from 'react';
import { Select as SelectPrimitive } from 'radix-ui';
import { usePortalContainer } from '../portal';
import { cn } from '../lib/cn';

export interface SelectOption {
  /** May be '' (none, the server's default): it is mapped for Radix, which takes no empty value. */
  value: string;
  label: string;
}

export interface SelectProps {
  id?: string;
  value: string;
  options: readonly SelectOption[];
  onValueChange: (value: string) => void;
  disabled?: boolean;
  'aria-invalid'?: boolean;
  'aria-describedby'?: string;
  /** The choices are still loading. */
  'aria-busy'?: boolean;
  className?: string;
}

const NONE = '\u0000none';
const toRadix = (v: string) => (v === '' ? NONE : v);
const fromRadix = (v: string) => (v === NONE ? '' : v);
/** The list's gap under the trigger, and the room it keeps from the window's edge. */
const SIDE_OFFSET = 6;
const EDGE = 10;

/**
 * A closed list of choices: the field-like trigger shows the chosen label
 * and a chevron; open, the list sits under it in a raised card with the
 * chosen item filled and bold. The open list holds its place, as drawn:
 * an empty block as tall as the list follows the trigger (in the field's
 * gap), so what comes after moves down under the list, never covered by
 * it. Low in a short window, the page scrolls so the trigger and the whole
 * list under it show, every item whole; it never opens upward. A window too
 * short for that even after the scroll puts the trigger at its top and the
 * list takes the rest, its items scrolling inside. Arrow keys,
 * typeahead, Enter and Escape as a native select. Named by a
 * `<label htmlFor={id}>`.
 */
export function Select({ id, value, options, onValueChange, disabled, className, ...aria }: SelectProps) {
  const container = usePortalContainer();
  const [open, setOpen] = useState(false);
  const [listHeight, setListHeight] = useState(0);
  const place = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  // The list's whole height, every item shown: its box held to the room
  // under the trigger may be shorter (the items scroll inside it).
  const measure = useCallback((el: HTMLDivElement | null) => {
    if (!el) return;
    const whole = () => {
      const items = el.querySelector<HTMLElement>('[data-radix-select-viewport]');
      return items ? el.offsetHeight - items.clientHeight + items.scrollHeight : el.offsetHeight;
    };
    setListHeight(whole());
    if (typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(() => setListHeight(whole()));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  // The page scrolls so all from the trigger's top to the list's bottom and
  // its edge room shows: the held place, its scroll margins reaching up to
  // the trigger and down past the list's gap. Taller than the window, the
  // nearest scroll puts that span's top (the trigger) at the window's top.
  useEffect(() => {
    const el = place.current;
    const t = trigger.current;
    if (!open || listHeight <= 0 || !el || !t) return;
    const p = el.getBoundingClientRect();
    const r = t.getBoundingClientRect();
    el.style.scrollMarginTop = `${Math.max(0, p.top - r.top)}px`;
    el.style.scrollMarginBottom = `${Math.max(0, r.bottom + SIDE_OFFSET + listHeight + EDGE - p.bottom)}px`;
    el.scrollIntoView?.({ block: 'nearest' });
  }, [open, listHeight]);
  return (
    <SelectPrimitive.Root
      value={toRadix(value)}
      onValueChange={(v) => onValueChange(fromRadix(v))}
      disabled={disabled}
      open={open}
      onOpenChange={setOpen}
    >
      <SelectPrimitive.Trigger
        ref={trigger}
        id={id}
        aria-invalid={aria['aria-invalid'] || undefined}
        aria-describedby={aria['aria-describedby']}
        aria-busy={aria['aria-busy'] || undefined}
        className={cn(
          'group flex w-full min-w-0 items-start gap-2 rounded-md border border-input bg-muted px-3 py-2.5 text-left text-body/[18px] text-foreground outline-none',
          'focus-visible:focus-ring data-[state=open]:border-ring data-[state=open]:bg-secondary',
          // Open, the design's 1.5px edge, 41px tall. Chrome snaps a 1.5px border to one device pixel at 1x: a 1px border and a 0.5px inset line inside it, half a pixel more padding each side.
          'data-[state=open]:py-[10.5px] data-[state=open]:shadow-[inset_0_0_0_0.5px_var(--ring)]',
          'disabled:cursor-not-allowed disabled:bg-disabled disabled:text-disabled-foreground aria-invalid:border-destructive',
          className,
        )}
      >
        <span className="min-w-0 grow basis-0 truncate">
          <SelectPrimitive.Value />
        </span>
        {/* Closed, the design's 12px chevron; open, its text triangle. Both at the top of the text line: the design's row sets no cross-axis alignment. */}
        <SelectPrimitive.Icon className="flex shrink-0">
          <ChevronDown aria-hidden strokeWidth={2.6} className="size-3 text-muted-foreground group-data-[state=open]:hidden" />
          <span
            data-slot="select-open-mark"
            className="hidden text-label/4 text-muted-foreground group-data-[state=open]:inline before:content-['▴']"
          />
        </SelectPrimitive.Icon>
      </SelectPrimitive.Trigger>
      <SelectPrimitive.Portal container={container}>
        <SelectPrimitive.Content
          ref={measure}
          position="popper"
          side="bottom"
          avoidCollisions={false}
          sideOffset={SIDE_OFFSET}
          collisionPadding={EDGE}
          className="z-50 max-h-(--radix-select-content-available-height) w-(--radix-select-trigger-width) overflow-hidden rounded-lg border border-border bg-secondary text-popover-foreground shadow-elevation-pop"
        >
          <SelectPrimitive.Viewport>
            {options.map((o) => (
              <SelectPrimitive.Item
                key={o.value}
                value={toRadix(o.value)}
                className={cn(
                  'flex cursor-default items-center gap-2 px-3 py-2.5 text-small/4 outline-none select-none',
                  'data-[state=checked]:bg-info-bg data-[state=checked]:font-semibold data-highlighted:bg-accent',
                  // The keyboard's place in the list: the focus ring, inside the item.
                  'data-highlighted:outline-2 data-highlighted:-outline-offset-2 data-highlighted:outline-ring',
                )}
              >
                {/* The picked item is told by its fill and weight (data-state=checked), no mark. Radix sets aria-selected only while that item has focus; the trigger reads out the pick. */}
                <SelectPrimitive.ItemText>{o.label}</SelectPrimitive.ItemText>
              </SelectPrimitive.Item>
            ))}
          </SelectPrimitive.Viewport>
        </SelectPrimitive.Content>
      </SelectPrimitive.Portal>
      {open && <div ref={place} aria-hidden data-slot="select-place" style={{ height: listHeight }} />}
    </SelectPrimitive.Root>
  );
}
