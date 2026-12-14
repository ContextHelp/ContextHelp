import type { SyntheticEvent } from 'react';
import type { ItemField } from '../../models/item-draft';
import { Button } from '../../ui/primitives/button';
import { Card, CardContent } from '../../ui/primitives/card';
import { Separator } from '../../ui/primitives/separator';
import { Toggle } from '../../ui/primitives/toggle';

/** How each field is named on its toggle. */
export const FIELD_LABELS: Record<ItemField, string> = {
  title: 'Title',
  link: 'Link',
  authors: 'Authors',
  date: 'Date',
  summary: 'Summary',
};

export interface BarProps {
  /** Items selected (staged) on this page. */
  selected: number;
  /** Candidates on this page. */
  onPage: number;
  /** Fields the first pick has, in order, and those kept. */
  fields: readonly ItemField[];
  enabled: ReadonlySet<ItemField>;
  onField: (field: ItemField) => void;
  onSelectAll: () => void;
  /** Esc inside the bar: leave capture mode, as from the toolbar. */
  onDone: () => void;
  /** Whether an event came from the user; anything else is stopped before a control sees it. */
  trusted: (e: Event) => boolean;
}

/**
 * The in-page items bar (FR-24, M5), above the capture-mode toolbar in its
 * closed shadow root after the first pick: "N selected", "All M on this
 * page", "All across pages" (not available yet: its own task), and a toggle
 * per mapped field. Esc leaves capture mode, as from the toolbar. Only the
 * user's own clicks and keys reach the controls.
 */
export function Bar({ selected, onPage, fields, enabled, onField, onSelectAll, onDone, trusted }: BarProps) {
  const guard = (e: SyntheticEvent) => {
    if (trusted(e.nativeEvent)) return;
    e.stopPropagation();
    e.preventDefault();
  };
  return (
    <Card
      role="group"
      aria-label="Items"
      className="gap-2 py-2 shadow-md"
      onClickCapture={guard}
      onKeyDownCapture={guard}
      onPointerDownCapture={guard}
      // Keys inside the bar stop at capture mode's host, so Esc is taken here too.
      onKeyDown={(e) => {
        if (e.key === 'Escape') onDone();
      }}
    >
      <CardContent className="flex flex-col gap-2 px-2">
        <div className="flex items-center gap-2">
          <span className="text-sm font-medium text-foreground" aria-live="polite">
            {selected} selected
          </span>
          <Separator orientation="vertical" className="h-6" />
          <Button type="button" variant="outline" size="sm" disabled={selected >= onPage} onClick={onSelectAll}>
            All {onPage} on this page
          </Button>
          <Button type="button" variant="ghost" size="sm" disabled>
            All across pages
          </Button>
        </div>
        {fields.length > 0 && (
          <div role="group" aria-label="Fields" className="flex items-center gap-2">
            <span className="text-xs text-muted-foreground">Fields</span>
            {fields.map((f) => (
              <Toggle key={f} size="sm" variant="outline" pressed={enabled.has(f)} onPressedChange={() => onField(f)}>
                {FIELD_LABELS[f]}
              </Toggle>
            ))}
          </div>
        )}
      </CardContent>
    </Card>
  );
}
