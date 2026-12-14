import type { SyntheticEvent } from 'react';
import { confirmItemsText, type ItemField } from '../../models/item-draft';
import { Alert, AlertDescription } from '../../ui/primitives/alert';
import { Button } from '../../ui/primitives/button';
import { Card, CardContent } from '../../ui/primitives/card';
import { Separator } from '../../ui/primitives/separator';
import { Toggle } from '../../ui/primitives/toggle';
import type { ItemsConfirmation } from './session';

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
  /** The question before more than 50 items at once; null when none. */
  confirmation: ItemsConfirmation | null;
  onConfirm: () => void;
  onCancel: () => void;
  /** Esc inside the bar: leave capture mode, as from the toolbar. */
  onDone: () => void;
  /** Whether an event came from the user; anything else is stopped before a control sees it. */
  trusted: (e: Event) => boolean;
}

/**
 * The in-page items bar (FR-24, M5), above the capture-mode toolbar in its
 * closed shadow root after the first pick: "N selected", "All M on this
 * page", "All across pages" (not available yet: its own task), and a toggle
 * per mapped field. Before more than 50 items at once it asks, with the
 * count and the server's embedder kind (NFR-8). Esc leaves capture mode, as
 * from the toolbar. Only the user's own clicks and keys reach the controls.
 */
export function Bar({
  selected,
  onPage,
  fields,
  enabled,
  onField,
  onSelectAll,
  confirmation,
  onConfirm,
  onCancel,
  onDone,
  trusted,
}: BarProps) {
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
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={selected >= onPage || confirmation !== null}
            onClick={onSelectAll}
          >
            All {onPage} on this page
          </Button>
          <Button type="button" variant="ghost" size="sm" disabled>
            All across pages
          </Button>
        </div>
        {confirmation && (
          <Alert role="status">
            <AlertDescription>
              <p>{confirmItemsText('stage', confirmation.count, confirmation.embedding)}</p>
              <div className="flex items-center gap-2">
                {/* Focus moves to the question: the button that asked is disabled meanwhile. */}
                <Button type="button" variant="ghost" size="sm" autoFocus onClick={onCancel}>
                  Cancel
                </Button>
                <Button type="button" size="sm" onClick={onConfirm}>
                  Select {confirmation.count}
                </Button>
              </div>
            </AlertDescription>
          </Alert>
        )}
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
