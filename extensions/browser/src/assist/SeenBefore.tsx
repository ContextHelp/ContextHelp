import { useId } from 'react';
import { LABEL } from '../entrypoints/sidepanel/capture/field';
import { ToggleGroup, ToggleGroupItem } from '../ui/primitives/toggle-group';
import type { SeenBefore as Seen } from './related';

/** The date part of an RFC 3339 time, as object rows show dates. */
function day(iso: string): string {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? iso : d.toISOString().slice(0, 10);
}

/** "You captured this page on <date> · <n> captures". */
export function seenText(seen: Seen): string {
  return `You captured this page on ${day(seen.capturedAt)} · ${seen.count} ${seen.count === 1 ? 'capture' : 'captures'}`;
}

export interface SeenBeforeProps {
  seen: Seen;
  /** Whether the next capture is added to `seen`'s object. */
  attached: boolean;
  onChange: (attach: boolean) => void;
}

/**
 * The seen-before section (FR-19): the page was captured before; the next
 * capture is either added to that object (**Add to it**, sent as
 * `attach_to`) or a **New capture** (the default). One exclusive choice,
 * written as the stance picker writes its own: a single toggle group, one
 * tab stop, arrow keys between the two.
 */
export function SeenBefore({ seen, attached, onChange }: SeenBeforeProps) {
  const id = useId();
  return (
    <section aria-label="Seen before" className="grid gap-2 text-sm">
      <p id={`${id}-text`} className={LABEL}>
        {seenText(seen)}
      </p>
      <ToggleGroup
        type="single"
        variant="outline"
        size="sm"
        spacing={1}
        role="radiogroup"
        aria-labelledby={`${id}-text`}
        value={attached ? 'attach' : 'new'}
        // Clicking the pressed one again keeps it: one of the two is always chosen.
        onValueChange={(v) => v && onChange(v === 'attach')}
        className="flex-wrap"
      >
        <ToggleGroupItem value="attach">Add to it</ToggleGroupItem>
        <ToggleGroupItem value="new">New capture</ToggleGroupItem>
      </ToggleGroup>
    </section>
  );
}
