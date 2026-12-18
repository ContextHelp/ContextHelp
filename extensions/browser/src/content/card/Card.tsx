import { useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode, type SyntheticEvent } from 'react';
import { X } from 'lucide-react';
import { IconButton } from '../../ui/composites/IconButton';
import { StancePicker } from '../../ui/composites/StancePicker';
import { cn } from '../../ui/lib/cn';
import { Alert, AlertDescription } from '../../ui/primitives/alert';
import { Button } from '../../ui/primitives/button';
import { Card } from '../../ui/primitives/card';
import { Textarea } from '../../ui/primitives/textarea';
import { noteNotice } from '../../ui/note-notice';
import { STANCE_FILL, type Stance } from '../../ui/stance';
import { placeCard, type Box } from './place';
import { refusalText } from '../refusal';

/** What the card hands over on Capture; the page and tab are the worker's to know. */
export interface CardSubmit {
  stance: Stance | null;
  note: string;
}

export interface CaptureCardProps {
  /** The selection's bounds, in viewport coordinates when the card opened. */
  bounds: Box;
  /** The selection's line boxes, in viewport coordinates, for the preview. */
  rects: Box[];
  /** Page scroll when the card opened; card and preview scroll with the page. */
  scroll: { x: number; y: number };
  viewport: { width: number; height: number };
  /** The stance the card opens with (the options default for a highlight). */
  initialStance: Stance | null;
  /** The worker confirmed the caller is the server owner: the owner's note notice, else the restricted one. */
  owner: boolean;
  /**
   * Opened at the worker's request (a command or menu click): the card takes
   * focus and Enter captures at once. Opened on a selection release, it
   * takes no focus and Enter captures only once the user reached into it
   * (a press inside it, or focus entering it).
   */
  requested: boolean;
  /** Stage the capture; a rejection is shown in the card, which stays open. */
  onCapture: (v: CardSubmit) => Promise<void>;
  /** Whether Capture may act yet (see CARD_ARM_MS); always, when absent. */
  armed?: () => boolean;
  onCancel: () => void;
  /**
   * Whether an event inside the card came from the user; the browser's
   * `isTrusted` by default. Key presses (keydown), clicks and pointer
   * presses (pointerdown) a script makes are stopped before a control sees
   * them, so no key, click or press of a script acts in the card. Focus and
   * text input are not filtered: a script's focus() is trusted anyway, and
   * neither stages nor closes anything.
   */
  trusted?: (e: Event) => boolean;
  /** Slots for suggested chips and the related strip (later tasks); empty now. */
  chips?: ReactNode;
  related?: ReactNode;
}

/** Tab stops besides the picker, which is one stop (roving focus, as a radiogroup). */
const STOPS = 'textarea:not([disabled]), button:not([disabled]):not([role="radio"])';

/** Under the buttons: what goes with the text, or how the keys move while the keyboard is in use. */
export const URL_LINE = 'Page URL is sent with the text';
export const KEYS_LINE = 'Esc closes · Tab moves between controls';

/** Where focus enters the picker: the picked swatch, else the first. */
function pickerEntry(root: HTMLElement | null): HTMLElement | null {
  return (
    root?.querySelector<HTMLElement>('[role="radio"][aria-checked="true"]') ??
    root?.querySelector<HTMLElement>('[role="radio"]') ??
    null
  );
}

/**
 * The in-page capture card: a header with Close, stance (full picker), note
 * with who can read it, a footer line and Cancel / Capture, drawn under the
 * released selection and never over it, with the selection previewed in the
 * active stance colour. Enter captures (Shift+Enter is a new line in the
 * note) once the card is the user's (see `requested`), Esc closes, Tab
 * stays inside the card. Only the user's own events act in it (`trusted`).
 */
export function CaptureCard({
  bounds,
  rects,
  scroll,
  viewport,
  initialStance,
  owner,
  requested,
  armed = () => true,
  onCapture,
  onCancel,
  trusted = (e) => e.isTrusted,
  chips,
  related,
}: CaptureCardProps) {
  const [stance, setStance] = useState<Stance | null>(initialStance);
  const [note, setNote] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  // Enter captures only once the user is in the card: a page can open a
  // card under focus it holds, never put the user's Enter into it.
  const [reached, setReached] = useState(requested);
  // The keyboard moves through the card (Tab): the footer says how.
  const [moving, setMoving] = useState(false);
  const [size, setSize] = useState<{ width: number; height: number }>({ width: 0, height: 0 });
  const root = useRef<HTMLDivElement>(null);
  const stanceLabel = useId();
  const noteId = useId();
  const noticeId = useId();

  useLayoutEffect(() => {
    const el = root.current;
    if (el) setSize({ width: el.offsetWidth, height: el.offsetHeight });
  }, [error]);

  useEffect(() => {
    if (requested) pickerEntry(root.current)?.focus();
  }, [requested]);

  async function capture() {
    if (busy || !armed()) return;
    setBusy(true);
    setError(null);
    try {
      await onCapture({ stance, note: note.trim() });
    } catch (e) {
      setError(refusalText(e));
      setBusy(false);
    }
  }

  /** Tab from the last stop goes to the first (Close), Shift+Tab from the first to the last. */
  function trapTab(e: KeyboardEvent) {
    const items = Array.from(root.current?.querySelectorAll<HTMLElement>(STOPS) ?? []);
    const first = items[0];
    const last = items[items.length - 1];
    const active = e.target as HTMLElement;
    if (e.shiftKey && active === first && last) {
      e.preventDefault();
      last.focus();
    } else if (!e.shiftKey && active === last && first) {
      e.preventDefault();
      first.focus();
    }
  }

  /** An event a script made, not the user: stopped before any control in the card sees it. */
  function untrusted(e: SyntheticEvent): boolean {
    if (trusted(e.nativeEvent)) return false;
    e.stopPropagation();
    e.preventDefault();
    return true;
  }

  function onKeyDown(e: KeyboardEvent<HTMLDivElement>) {
    if (e.key === 'Escape') {
      e.preventDefault();
      onCancel();
    } else if (e.key === 'Tab') {
      setMoving(true);
      trapTab(e);
    } else if (capturesOnEnter(e) && (e.target as HTMLElement).tagName !== 'BUTTON') {
      // Cancel and Capture answer Enter themselves.
      e.preventDefault();
      void capture();
    }
  }

  /** Enter that captures: the user is in the card, no Shift, not composing. */
  function capturesOnEnter(e: KeyboardEvent<HTMLDivElement>): boolean {
    return e.key === 'Enter' && reached && !e.shiftKey && !e.nativeEvent.isComposing;
  }

  // On a stance, Enter captures with the picked stance instead of picking
  // or clearing it: taken here, before the stance control sees the key.
  function onKeyDownCapture(e: KeyboardEvent<HTMLDivElement>) {
    if (untrusted(e)) return;
    if (!capturesOnEnter(e) || (e.target as HTMLElement).getAttribute('role') !== 'radio') return;
    e.preventDefault();
    e.stopPropagation();
    void capture();
  }

  const at = placeCard(bounds, size, viewport);
  const fill = STANCE_FILL[stance ?? 'none'];

  return (
    <>
      {rects.map((r, i) => (
        <div
          key={i}
          aria-hidden
          data-preview=""
          className={cn('pointer-events-none absolute rounded-sm opacity-40', fill)}
          style={{ top: r.top + scroll.y, left: r.left + scroll.x, width: r.width, height: r.height }}
        />
      ))}
      <div
        ref={root}
        role="dialog"
        aria-label="Capture selection"
        data-side={at.side}
        onKeyDown={onKeyDown}
        // A script's keydown, click and pointerdown stop here (see `trusted`).
        onKeyDownCapture={onKeyDownCapture}
        onClickCapture={untrusted}
        onPointerDownCapture={untrusted}
        onPointerDown={() => {
          setReached(true);
          setMoving(false);
        }}
        onFocus={() => setReached(true)}
        className="absolute w-[340px] max-w-[calc(100vw-1rem)]"
        style={{ top: at.top + scroll.y, left: at.left + scroll.x }}
      >
        <Card className="gap-3 rounded-[14px] bg-background p-3.5 text-foreground shadow-lg">
          <div className="flex items-center gap-2">
            <p className="min-w-0 flex-1 text-small font-semibold">Capture selection</p>
            <IconButton icon={X} label="Close" className="-my-1.5 -mr-1.5" onClick={onCancel} />
          </div>
          <div className="flex flex-col gap-1.5">
              <p className="text-label">
                <span id={stanceLabel} className="font-semibold">
                  Stance
                </span>{' '}
                <span className="text-muted-foreground">· keys 1 to 5</span>
              </p>
              <StancePicker size="full" value={stance} onChange={setStance} labelledBy={stanceLabel} />
            </div>
            <div className="flex flex-col gap-1.5">
              <label htmlFor={noteId} className="text-label font-semibold">
                Note (optional)
              </label>
              <Textarea
                id={noteId}
                value={note}
                aria-describedby={noticeId}
                onChange={(e) => setNote(e.target.value)}
                className="min-h-11 bg-card"
              />
              <p id={noticeId} className="text-xs text-muted-foreground">
                {noteNotice(owner)}
              </p>
            </div>
            {chips}
            {related}
            {error && (
              <Alert variant="destructive">
                <AlertDescription>{error}</AlertDescription>
              </Alert>
            )}
          <div className="flex items-center gap-2">
            <p className="min-w-0 flex-1 text-caption text-muted-foreground">{moving ? KEYS_LINE : URL_LINE}</p>
            <Button variant="ghost" size="sm" className="text-small text-muted-foreground" onClick={onCancel}>
              Cancel
            </Button>
            <Button size="sm" className="text-small font-semibold" onClick={() => void capture()} disabled={busy}>
              Capture
            </Button>
          </div>
        </Card>
      </div>
    </>
  );
}
