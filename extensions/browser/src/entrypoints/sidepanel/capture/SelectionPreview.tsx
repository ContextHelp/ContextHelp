import { useEffect, useId, useLayoutEffect, useRef, useState, type SVGProps } from 'react';
import type { SelectionPeek } from '../../../services/contracts';
import { EmptyState } from '../../../ui/composites/EmptyState';
import { cn } from '../../../ui/lib/cn';
import { Skeleton } from '../../../ui/primitives/skeleton';

/** How often the Selection tab reads the page's selection while it shows. */
export const SELECTION_POLL_MS = 1_000;

/** The empty prompt's mark, 30px: two lines of text in ink and two fainter ones under them. */
function SelectIcon({ strokeWidth = 1.6, className, ...props }: SVGProps<SVGSVGElement> & { strokeWidth?: number | string }) {
  return (
    <svg
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={strokeWidth}
      strokeLinecap="round"
      strokeLinejoin="round"
      {...props}
      className={cn(className, 'size-[30px]')}
    >
      <path d="M5 5h14M5 9h9" />
      <path d="M5 14h14M5 18h6" opacity={0.4} />
    </svg>
  );
}

/** Under a selection shown whole. */
export const SELECTION_HINT = 'One-off quote. Nothing stays marked on the page. The page URL is sent with the text.';

/** Under a selection whose preview is cut. */
export function trimmedHint(length: number): string {
  return `${length.toLocaleString('en-US')} ${length === 1 ? 'character' : 'characters'}. The preview is trimmed; the whole text is captured. Nothing stays marked on the page.`;
}

/**
 * What the page has selected, read through the worker while `tabId` is
 * set: at once, every `SELECTION_POLL_MS` while the panel is visible, and
 * when the panel gets focus back. Undefined until the first answer; null
 * when the tab cannot be read (not capturable, no access, no answer).
 */
export function useSelectionPeek(read: (tabId: number) => Promise<SelectionPeek | null>, tabId: number | undefined, url: string | undefined) {
  const [peek, setPeek] = useState<SelectionPeek | null | undefined>(undefined);
  useEffect(() => {
    setPeek(undefined);
    if (tabId === undefined) return;
    let live = true;
    const once = () => {
      if (document.visibilityState === 'hidden') return;
      read(tabId).then(
        (p) => live && setPeek(p),
        () => live && setPeek(null),
      );
    };
    once();
    const timer = setInterval(once, SELECTION_POLL_MS);
    window.addEventListener('focus', once);
    document.addEventListener('visibilitychange', once);
    return () => {
      live = false;
      clearInterval(timer);
      window.removeEventListener('focus', once);
      document.removeEventListener('visibilitychange', once);
    };
  }, [read, tabId, url]);
  return peek;
}

/** Whether `peek` holds no text worth sending. */
const isEmpty = (peek: SelectionPeek) => peek.length === 0 || peek.text.trim() === '';

/**
 * Whether the form may send a selection on what `peek` shows: text is
 * selected, or the page could not be read (the capture reads the selection
 * itself). Not before the first read answers, nor with nothing selected.
 */
export function selectionSendable(peek: SelectionPeek | null | undefined): boolean {
  if (peek === undefined) return false;
  return peek === null || !isEmpty(peek);
}

/**
 * The Selection tab's body: the selected text in the serif face, cut to
 * six lines, with what is sent; how long it is when the preview is cut;
 * an empty state when nothing is selected. When the page cannot be read
 * (no access yet), only what is sent: the capture reads the selection itself.
 */
export function SelectionPreview({ peek }: { peek: SelectionPeek | null | undefined }) {
  const id = useId();
  const quote = useRef<HTMLParagraphElement>(null);
  const [clamped, setClamped] = useState(false);
  const text = peek && !isEmpty(peek) ? peek.text : '';
  useLayoutEffect(() => {
    const el = quote.current;
    setClamped(!!el && el.scrollHeight > el.clientHeight + 1);
  }, [text]);
  if (peek === undefined) return <Skeleton role="status" aria-label="Loading" className="h-16 w-full" />;
  if (peek === null) return <p className="text-label text-muted-foreground">{SELECTION_HINT}</p>;
  if (!text) {
    return (
      <EmptyState
        icon={SelectIcon}
        title="Select text on the page"
        // As drawn here: the note on an 18px line (the Element prompt's is 16).
        note={<span className="block leading-[18px]">Want passages to stay marked? Use Highlight.</span>}
      >
        Selection captures the text you have selected right now, as a one-off quote. Nothing is left marked on the page.
      </EmptyState>
    );
  }
  const trimmed = clamped || peek.length > Array.from(peek.text).length;
  return (
    <section aria-labelledby={`${id}-label`} aria-describedby={`${id}-hint`} className="flex min-w-0 flex-col gap-1.5">
      <span id={`${id}-label`} className="text-label font-semibold text-foreground">
        Selected text
      </span>
      <div className="rounded-md bg-info-bg px-3 py-2.5">
        <p ref={quote} className="line-clamp-6 font-serif text-body break-words whitespace-pre-line text-foreground">
          {text}
        </p>
      </div>
      <p id={`${id}-hint`} className="text-label text-muted-foreground">
        {trimmed ? trimmedHint(peek.length) : SELECTION_HINT}
      </p>
    </section>
  );
}
