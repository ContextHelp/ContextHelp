import { X } from 'lucide-react';
import { useEffect, useRef, type SVGProps } from 'react';
import type { StagedElement } from '../../../assist/related-draft';
import { EmptyState } from '../../../ui/composites/EmptyState';
import { IconButton } from '../../../ui/composites/IconButton';
import { StagedRow } from '../../../ui/composites/StagedRow';
import { Button } from '../../../ui/primitives/button';
import { Help } from './field';

/** Under the staged list while the shown page is not the one they were picked on: they are not sent there. */
export const PICKED_ELSEWHERE = 'Picked on another page. Go back to it to clip, or pick again here.';

/** Under the list when a pick would pass the server's limit of elements in one capture. */
export const ELEMENT_LIMIT_TEXT = 'At most 50 elements go in one capture. Remove one to add another.';

/** Where focus goes once the list changes under it: the pick button, or the remove button of a row. */
export type ElementFocus = { to: 'pick' } | { to: 'remove'; index: number } | null;

/** The kind of picture a staged element gets, from its tag. */
export function thumbKind(label: string): 'chart' | 'quote' | 'table' | 'text' {
  const tag = label.split('.')[0];
  if (['figure', 'img', 'picture', 'svg', 'canvas', 'video'].includes(tag)) return 'chart';
  if (['blockquote', 'q'].includes(tag)) return 'quote';
  if (['table', 'thead', 'tbody', 'tr'].includes(tag)) return 'table';
  return 'text';
}

/** A 40px picture of what kind of element is staged; decorative, the label names it. */
/** The pick prompt's mark: four corners of a frame and a pointer inside it. */
function PickIcon({ strokeWidth = 1.6, ...props }: SVGProps<SVGSVGElement> & { strokeWidth?: number | string }) {
  return (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={strokeWidth} strokeLinecap="round" strokeLinejoin="round" {...props}>
      <path d="M4 4h5M4 4v5M20 4h-5M20 4v5M4 20h5M4 20v-5" />
      <path d="M12 11l7 3-3 1.5L14.5 19z" />
    </svg>
  );
}

function Thumb({ label }: { label: string }) {
  const kind = thumbKind(label);
  return (
    <svg data-thumb={kind} aria-hidden width="44" height="44" viewBox="0 0 44 44" className="shrink-0">
      <rect x="0.5" y="0.5" width="43" height="43" rx="6" className="fill-raised stroke-border" />
      {kind === 'chart' && (
        <>
          <path d="M8 36h30M8 8v28" fill="none" strokeWidth="1.5" className="stroke-border-stronger" />
          <rect x="12" y="24" width="5" height="12" className="fill-primary" />
          <rect x="20" y="15" width="5" height="21" className="fill-ring" />
          <rect x="28" y="20" width="5" height="16" className="fill-primary" />
        </>
      )}
      {kind === 'quote' && (
        <>
          <rect x="9" y="9" width="3" height="26" className="fill-primary" />
          <rect x="16" y="11" width="20" height="3" rx="1" className="fill-muted-foreground" />
          <rect x="16" y="18" width="16" height="3" rx="1" className="fill-border-stronger" />
          <rect x="16" y="25" width="20" height="3" rx="1" className="fill-border-strong" />
        </>
      )}
      {kind === 'table' && (
        <>
          <rect x="6" y="8" width="32" height="7" className="fill-info-bg" />
          <path d="M6 8h32v28H6zM6 15h32M6 22h32M6 29h32M17 8v28M28 8v28" fill="none" className="stroke-border-stronger" />
        </>
      )}
      {kind === 'text' && (
        <>
          <rect x="9" y="11" width="26" height="3" rx="1" className="fill-muted-foreground" />
          <rect x="9" y="18" width="22" height="3" rx="1" className="fill-border-stronger" />
          <rect x="9" y="25" width="26" height="3" rx="1" className="fill-border-stronger" />
          <rect x="9" y="32" width="14" height="3" rx="1" className="fill-border-strong" />
        </>
      )}
    </svg>
  );
}

/**
 * "Staged · …": the count, and while not picking how many and that they go
 * as one capture. Not picking, it is a status, so a remove is announced
 * (while picking the page's bar announces the count).
 */
function StagedHeader({ count, picking, onClearAll }: { count: number; picking: boolean; onClearAll?: () => void }) {
  const detail = picking ? `${count}` : count === 1 ? '1 element' : `${count} elements, one capture`;
  return (
    <div className="flex items-center gap-2">
      <p role={picking ? undefined : 'status'} className="min-w-0 flex-1 text-label text-foreground">
        <span className="font-semibold">Staged</span>
        <span className="text-muted-foreground"> · {detail}</span>
      </p>
      {onClearAll && (
        <Button type="button" variant="ghost" size="xs" className="text-destructive hover:text-destructive active:bg-destructive-bg" onClick={onClearAll}>
          Clear all
        </Button>
      )}
    </div>
  );
}

export interface ElementSectionProps {
  elements: readonly StagedElement[];
  picking: boolean;
  /** The pick buttons are off: the shown page cannot be captured. */
  pickOff: boolean;
  /** The staged elements were picked on another page than the one shown. */
  elsewhere: boolean;
  /** The last pick was not added: the list is at the limit. */
  atLimit: boolean;
  onPick: () => void;
  onDone: () => void;
  onRemove: (index: number) => void;
  onClearAll: () => void;
  id: string;
  /** Focus to move once, after the list changed; `onFocused` says it was used. */
  focus: ElementFocus;
  onFocused: () => void;
}

/**
 * The Element tab: what is staged for one element capture. Empty, the
 * pick prompt; picking, a card saying so with Done picking, and the list
 * as it grows; otherwise the list (number, picture, label, preview,
 * remove), Clear all when there are several, and Pick another element.
 * Nothing is sent from here: the form's submit sends the list as one
 * capture.
 */
export function ElementSection({
  elements,
  picking,
  pickOff,
  elsewhere,
  atLimit,
  onPick,
  onDone,
  onRemove,
  onClearAll,
  id,
  focus,
  onFocused,
}: ElementSectionProps) {
  const root = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!focus || picking || !root.current) return;
    const target =
      focus.to === 'pick'
        ? root.current.querySelector<HTMLElement>('[data-pick]')
        : root.current.querySelectorAll<HTMLElement>('[data-remove] button')[focus.index];
    // An off pick button takes no focus: the tab holds it rather than the body.
    if (target && !target.matches(':disabled')) target.focus();
    else root.current.focus();
    onFocused();
  }, [focus, picking, elements, onFocused]);

  const n = elements.length;
  // A status there from the start, so the limit is announced when it fills.
  const limit = (
    <div role="status" className="empty:hidden">
      {atLimit && <Help id={`${id}-limit`}>{ELEMENT_LIMIT_TEXT}</Help>}
    </div>
  );
  const rows = (removable: boolean) => (
    <div
      role="list"
      aria-label="Staged elements"
      aria-describedby={elsewhere ? `${id}-elsewhere` : undefined}
      className="flex flex-col gap-2"
    >
      {elements.map((e, i) => (
        <StagedRow
          key={e.selector}
          index={n > 1 ? i + 1 : undefined}
          thumbnail={<Thumb label={e.label} />}
          title={e.label}
          preview={e.preview || '(no text)'}
          action={
            removable ? (
              <span data-remove="" className="contents">
                <IconButton
                  icon={X}
                  label={n > 1 ? `Remove ${i + 1} · ${e.label}` : `Remove ${e.label}`}
                  // The face on the row's 10px padding and 10px after the text: the hit area's 2px taken back each side.
                  className="-mx-0.5"
                  onClick={() => onRemove(i)}
                />
              </span>
            ) : undefined
          }
        />
      ))}
    </div>
  );

  if (picking)
    return (
      <div
        ref={root}
        tabIndex={-1}
        className="flex flex-col gap-3.5 outline-none"
        onKeyDown={(e) => {
          // Esc in the panel ends picking as it does in the page.
          if (e.key === 'Escape') {
            e.preventDefault();
            onDone();
          }
        }}
      >
        <section
          aria-labelledby={`${id}-picking`}
          className="flex flex-col gap-2.5 rounded-xl border-[1.5px] border-ring bg-info-bg p-3.5"
        >
          <div className="flex items-center gap-2">
            <span aria-hidden className="size-2 shrink-0 rounded-full bg-primary" />
            <p id={`${id}-picking`} role="heading" aria-level={2} className="text-body/[18px] font-semibold text-foreground">
              Picking on the page
            </p>
          </div>
          <p className="text-small text-foreground">
            Hover to outline an element, click to stage it. Click again to pick more. Nothing is sent yet.
          </p>
          <div className="flex items-center gap-2">
            <Button type="button" variant="outline" size="sm" autoFocus className="text-small/4" onClick={onDone}>
              Done picking
            </Button>
            <span className="text-label text-muted-foreground">or press Esc</span>
          </div>
        </section>
        {n > 0 && (
          <div className="flex flex-col gap-2">
            <StagedHeader count={n} picking />
            {rows(false)}
          </div>
        )}
        {limit}
      </div>
    );

  if (n === 0)
    return (
      <div ref={root} tabIndex={-1} className="outline-none">
        <EmptyState
          icon={PickIcon}
          title="Pick parts of this page"
          action={
            <Button type="button" data-pick="" disabled={pickOff} className="rounded-[9px] font-semibold" onClick={onPick}>
              Pick an element
            </Button>
          }
          note="Esc cancels while picking."
        >
          Click an element on the page to stage it. Pick as many as you like, then send them in one capture.
        </EmptyState>
      </div>
    );

  return (
    <div ref={root} tabIndex={-1} className="flex flex-col gap-2 outline-none">
      <StagedHeader count={n} picking={false} onClearAll={n > 1 ? onClearAll : undefined} />
      {rows(true)}
      {elsewhere && <Help id={`${id}-elsewhere`}>{PICKED_ELSEWHERE}</Help>}
      {limit}
      <Button
        type="button"
        variant="outline"
        data-pick=""
        disabled={pickOff}
        className="w-full rounded-[9px] border-dashed border-border-stronger bg-transparent text-small/4"
        onClick={onPick}
      >
        + Pick another element
      </Button>
    </div>
  );
}
