import { useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode, type SyntheticEvent } from 'react';
import { Check, CircleCheck, X } from 'lucide-react';
import { IconButton } from '../../ui/composites/IconButton';
import { ProfileAvatar } from '../../ui/composites/ProfileAvatar';
import { StancePicker } from '../../ui/composites/StancePicker';
import { cn } from '../../ui/lib/cn';
import { Alert, AlertDescription } from '../../ui/primitives/alert';
import { Button } from '../../ui/primitives/button';
import { Card } from '../../ui/primitives/card';
import { Textarea } from '../../ui/primitives/textarea';
import { noteNotice } from '../../ui/note-notice';
import { STANCE_FILL, type Stance } from '../../ui/stance';
import { ago } from './ago';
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
  /** The worker confirmed the caller is the server owner: the note is labelled private; else the restricted notice. */
  owner: boolean;
  /** The profile captures go into, checked; empty for the server's default (no name, no tile). */
  profile: string;
  /** When the page was first captured, checked; absent when the worker found none (lookups off included). */
  capturedAt?: string;
  /** The wall clock, in ms, "captured before" is told against. */
  today: number;
  /**
   * Opened at the worker's request (a command or menu click): the card takes
   * focus and Enter captures at once. Opened on a selection release, it
   * takes no focus and Enter captures only once the user reached into it
   * (a press inside it, or focus entering it).
   */
  requested: boolean;
  /**
   * Stage the capture; once it resolves the card says it was added (nothing
   * is sent until the side panel's Capture). A rejection is shown in the
   * card, which keeps the form.
   */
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

/** Once Capture staged the selection: it waits in the side panel, nothing was sent. */
export const ADDED_TITLE = 'Added to your capture';
export const ADDED_TEXT = 'Selection added. Nothing is sent until you capture from the side panel.';

/** Where focus enters the picker: the picked swatch, else the first. */
function pickerEntry(root: HTMLElement | null): HTMLElement | null {
  return (
    root?.querySelector<HTMLElement>('[role="radio"][aria-checked="true"]') ??
    root?.querySelector<HTMLElement>('[role="radio"]') ??
    null
  );
}

/**
 * The in-page capture card: a header naming the profile with Close, when
 * the page was captured before, stance (full picker), note with who can
 * read it, a footer line and Cancel / Capture, drawn under the released
 * selection and never over it, with the selection previewed in the active
 * stance colour. Capture stages the selection and the card then says it
 * was added, with Done. Enter captures (Shift+Enter is a new line in the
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
  profile,
  capturedAt,
  today,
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
  const [added, setAdded] = useState(false);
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
  const addedId = useId();
  const titleId = useId();
  const urlId = useId();
  const beforeId = useId();
  const done = useRef<HTMLButtonElement>(null);

  useLayoutEffect(() => {
    const el = root.current;
    if (el) setSize({ width: el.offsetWidth, height: el.offsetHeight });
  }, [error, added, moving]);

  // Capture's button is gone once the selection is added: focus goes to Done.
  useEffect(() => {
    if (added) done.current?.focus();
  }, [added]);

  useEffect(() => {
    if (requested) pickerEntry(root.current)?.focus();
  }, [requested]);

  async function capture() {
    if (busy || !armed()) return;
    setBusy(true);
    setError(null);
    try {
      await onCapture({ stance, note: note.trim() });
      setAdded(true);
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
    return e.key === 'Enter' && reached && !added && !e.shiftKey && !e.nativeEvent.isComposing;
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
  const before = capturedAt === undefined ? null : ago(capturedAt, today);
  const title = added ? ADDED_TITLE : profile ? `Capture selection into ${profile}` : 'Capture selection';

  return (
    <>
      {/* Once added, capture mode marks the passage; the preview goes. */}
      {!added && rects.map((r, i) => (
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
        // The short name stays; the visible title (with the profile) and the captured-before line describe it.
        aria-describedby={added || !before ? titleId : `${titleId} ${beforeId}`}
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
        <Card className="gap-3 rounded-[14px] bg-background p-3.5 text-foreground shadow-elevation-card">
          <div className="flex items-center gap-2">
            {profile && <ProfileAvatar profile={profile} />}
            <p id={titleId} data-card-title="" className="min-w-0 flex-1 text-small leading-4 font-semibold break-words">
              {title}
            </p>
            <IconButton icon={X} label="Close" quiet className="-my-1.5 -mr-1.5" onClick={onCancel} />
          </div>
          {added ? (
            <>
              <p
                id={addedId}
                data-added=""
                className="flex gap-2 rounded-md bg-success-bg px-3 py-2.5 text-small leading-[18px] text-foreground"
              >
                <CircleCheck aria-hidden className="mt-px size-4 shrink-0 text-success" strokeWidth={2.4} />
                <span>{ADDED_TEXT}</span>
              </p>
              <div className="flex justify-end">
                <Button
                  ref={done}
                  size="sm"
                  className="px-3.5 text-small font-semibold"
                  aria-describedby={addedId}
                  onClick={onCancel}
                >
                  Done
                </Button>
              </div>
            </>
          ) : (
            <>
              {before && (
                <p id={beforeId} data-captured-before="" className="flex gap-1.5 rounded-md bg-success-bg px-2 py-1.5 text-label leading-[17px] text-foreground">
                  <Check aria-hidden className="mt-px size-3.5 shrink-0 text-success" strokeWidth={2.6} />
                  <span>{`Captured before, ${before}.`}</span>
                </p>
              )}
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
                  Note <span className="font-normal text-muted-foreground">{owner ? '(optional, private)' : '(optional)'}</span>
                </label>
                <Textarea
                  id={noteId}
                  value={note}
                  {...(owner ? {} : { 'aria-describedby': noticeId })}
                  onChange={(e) => setNote(e.target.value)}
                  className="min-h-11 bg-card"
                />
                {/* The owner's label says the note is private; anyone else reads who can read it. */}
                {!owner && (
                  <p id={noticeId} className="text-xs text-muted-foreground">
                    {noteNotice(false)}
                  </p>
                )}
              </div>
              {chips}
              {related}
              {error && (
                <Alert variant="destructive">
                  <AlertDescription>{error}</AlertDescription>
                </Alert>
              )}
              <div className="flex items-center gap-2">
                {/* Capture is described by the URL line, kept for assistive tech, as its own text, while the keys line shows. */}
                <p id={moving ? undefined : urlId} className="min-w-0 flex-1 text-caption text-muted-foreground">
                  {moving ? KEYS_LINE : URL_LINE}
                </p>
                {moving && (
                  <p id={urlId} className="sr-only">
                    {URL_LINE}
                  </p>
                )}
                <Button variant="ghost" size="sm" className="text-small text-muted-foreground active:text-accent-foreground" onClick={onCancel}>
                  Cancel
                </Button>
                {/* aria-disabled, not disabled, while staging: the focused button keeps focus. */}
                <Button
                  size="sm"
                  className="px-3.5 text-small font-semibold"
                  aria-describedby={urlId}
                  aria-disabled={busy || undefined}
                  onClick={() => void capture()}
                >
                  Capture
                </Button>
              </div>
            </>
          )}
        </Card>
      </div>
    </>
  );
}
