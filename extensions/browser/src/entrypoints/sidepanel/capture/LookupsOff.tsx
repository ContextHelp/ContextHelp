import { ChevronDown, ChevronUp, EyeOff } from 'lucide-react';
import { useId, useRef, useState } from 'react';
import { Button } from '../../../ui/primitives/button';
import { CardTitle } from '../../../ui/primitives/card';

/** Under the banner when the browser did not give the tabs grant: lookups stay off. */
export const LOOKUPS_DENIED = 'Lookups stay off: the browser did not allow reading the address of your tabs.';
/** Under the banner when the setting could not be saved. */
export const LOOKUPS_NOT_SAVED = 'Lookups stay off: the setting could not be saved. Try again.';

/** The Turn on lookups button while the grant is asked for and the setting saved. */
export const TURNING_ON = 'Turning on…';

/** What Why? explains; `capturedHere`: when Recent on this device holds a capture of the page. */
export function whyText(capturedHere: string | null): string {
  const base =
    'A lookup sends this page URL to your ctxt server to find earlier captures. With lookups off, nothing is sent until you capture.';
  return capturedHere ? `${base} You captured this page ${capturedHere} (found in Recent on this device).` : base;
}

export interface LookupsOffProps {
  /** How long ago Recent on this device last captured the page; null when it did not. */
  capturedHere: string | null;
  /**
   * Turn lookups on: asks the browser for the tabs grant first thing (the
   * click is the user's gesture), then saves the setting. False when the
   * grant was refused.
   */
  turnOn: () => Promise<boolean>;
  /** Show the settings in the panel, on Privacy; absent where they cannot be shown. */
  openSettings?: (page: 'privacy') => void;
}

/**
 * The Page tab's banner while page lookups are off: nothing about the page
 * was sent, so nothing is known about it. Why? (a disclosure) says what a
 * lookup sends, with a capture of the page Recent on this device holds;
 * "Turn on lookups" turns them on here, "Open in settings" shows the option.
 */
export function LookupsOff({ capturedHere, turnOn, openSettings }: LookupsOffProps) {
  const ids = useId();
  const [why, setWhy] = useState(false);
  const [busy, setBusy] = useState(false);
  const [refusal, setRefusal] = useState('');
  const running = useRef(false);
  async function onTurnOn() {
    if (running.current) return;
    running.current = true;
    setBusy(true);
    // Cleared first, so a second refusal is announced again.
    setRefusal('');
    try {
      setRefusal((await turnOn()) ? '' : LOOKUPS_DENIED);
    } catch {
      setRefusal(LOOKUPS_NOT_SAVED);
    } finally {
      running.current = false;
      setBusy(false);
    }
  }
  return (
    <section aria-labelledby={`${ids}-title`} className="flex flex-col gap-2.5 rounded-[10px] border border-border bg-card p-3">
      <div className="flex items-center gap-2">
        <EyeOff aria-hidden className="size-4 shrink-0 text-muted-foreground" />
        <CardTitle id={`${ids}-title`} role="heading" aria-level={2} className="text-body leading-[18px] text-foreground">
          Page lookups are off
        </CardTitle>
      </div>
      <p className="text-small text-foreground">Turn on lookups to see what you saved from this page.</p>
      <div className="flex flex-col gap-2">
        <Button
          type="button"
          variant="link"
          size="sm"
          aria-expanded={why}
          aria-controls={why ? `${ids}-why` : undefined}
          className="h-6 gap-1 self-start px-0 text-small has-[>svg]:px-0"
          onClick={() => setWhy((w) => !w)}
        >
          Why?
          {why ? <ChevronUp aria-hidden strokeWidth={2.2} className="size-3.5" /> : <ChevronDown aria-hidden strokeWidth={2.2} className="size-3.5" />}
        </Button>
        {why && (
          <p id={`${ids}-why`} className="rounded-md bg-info-bg px-2.5 py-[9px] text-label leading-[17px] text-foreground">
            {whyText(capturedHere)}
          </p>
        )}
      </div>
      {/* Mounted empty, so the refusal is announced when it is filled in. */}
      <p role="status" className={refusal ? 'text-small text-destructive' : 'sr-only'}>
        {refusal}
      </p>
      <div className="flex flex-wrap items-center justify-end gap-2">
        {openSettings && (
          <Button
            type="button"
            variant={null}
            size={null}
            className="min-h-6 rounded-sm p-0 text-small/4 font-medium text-foreground hover:underline"
            onClick={() => openSettings('privacy')}
          >
            {/* One run of text, so the glyph keeps its space; the glyph is not read out. */}
            <span>
              Open in settings<span aria-hidden> ›</span>
            </span>
          </Button>
        )}
        <Button
          type="button"
          aria-busy={busy || undefined}
          className="h-auto rounded-md px-3.5 py-2 text-small/4 font-semibold has-[>svg]:px-3.5"
          onClick={() => void onTurnOn()}
        >
          {busy ? TURNING_ON : 'Turn on lookups'}
        </Button>
      </div>
    </section>
  );
}
