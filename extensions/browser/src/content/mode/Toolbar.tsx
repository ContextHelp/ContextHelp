import { FileText, Highlighter, ListChecks, MousePointerClick, StickyNote } from 'lucide-react';
import { useId, type SyntheticEvent } from 'react';
import { StancePicker } from '../../ui/composites/StancePicker';
import { Alert, AlertDescription } from '../../ui/primitives/alert';
import { INBOX_TEXT_NOTICE } from '../../ui/note-notice';
import { Button } from '../../ui/primitives/button';
import { Card, CardContent } from '../../ui/primitives/card';
import { Separator } from '../../ui/primitives/separator';
import { Textarea } from '../../ui/primitives/textarea';
import { Toggle } from '../../ui/primitives/toggle';
import type { Stance } from '../../ui/stance';

export interface ToolbarProps {
  /** The stance the next captures are staged with. */
  stance: Stance | null;
  onStance: (next: Stance | null) => void;
  /** Highlight on release armed. */
  highlight: boolean;
  onHighlight: (on: boolean) => void;
  /** The element picker armed: each pick stages the element, until Esc or off. */
  picking: boolean;
  onPicking: (on: boolean) => void;
  /** The item picker armed: each click in a list picks or drops an item, until Esc or off. */
  pickingItems: boolean;
  onPickingItems: (on: boolean) => void;
  /** The note field shown, and what is typed in it. */
  noteOpen: boolean;
  onNoteOpen: (on: boolean) => void;
  note: string;
  onNote: (text: string) => void;
  onAddNote: () => void;
  onWholePage: () => void;
  onDone: () => void;
  /** The last refusal, shown until the next capture. */
  error: string | null;
  /** Whether an event came from the user; anything else is stopped before a control sees it. */
  trusted: (e: Event) => boolean;
}

/**
 * The capture-mode toolbar (M3), drawn in a closed shadow root: Highlight
 * (stage each selection on release), Pick element (stays armed between
 * picks), Note, Whole page, the active stance (toolbar picker) and Done.
 * Pick items (FR-24: click an item of a list or grid, then toggle its
 * siblings; stays armed until Esc or off). Esc also leaves; leaving
 * discards nothing. Only the user's own clicks and keys reach the controls.
 */
export function Toolbar({
  stance,
  onStance,
  highlight,
  onHighlight,
  picking,
  onPicking,
  pickingItems,
  onPickingItems,
  noteOpen,
  onNoteOpen,
  note,
  onNote,
  onAddNote,
  onWholePage,
  onDone,
  error,
  trusted,
}: ToolbarProps) {
  const noteId = useId();
  const guard = (e: SyntheticEvent) => {
    if (trusted(e.nativeEvent)) return;
    e.stopPropagation();
    e.preventDefault();
  };
  return (
    <Card
      role="group"
      aria-label="Capture mode"
      className="gap-2 py-2 shadow-md"
      onClickCapture={guard}
      onKeyDownCapture={guard}
      onPointerDownCapture={guard}
      // Keys inside the toolbar stop at its host, so Esc is taken here too.
      onKeyDown={(e) => {
        if (e.key === 'Escape') onDone();
      }}
    >
      <CardContent className="flex flex-col gap-2 px-2">
        <div className="flex items-center gap-2">
          <Toggle size="sm" pressed={highlight} onPressedChange={onHighlight}>
            <Highlighter aria-hidden />
            Highlight
          </Toggle>
          <Toggle size="sm" pressed={picking} onPressedChange={onPicking}>
            <MousePointerClick aria-hidden />
            Pick element
          </Toggle>
          <Toggle size="sm" pressed={pickingItems} onPressedChange={onPickingItems}>
            <ListChecks aria-hidden />
            Pick items
          </Toggle>
          <Toggle size="sm" pressed={noteOpen} onPressedChange={onNoteOpen}>
            <StickyNote aria-hidden />
            Note
          </Toggle>
          <Button type="button" variant="ghost" size="sm" onClick={onWholePage}>
            <FileText aria-hidden />
            Whole page
          </Button>
          <Separator orientation="vertical" className="h-6" />
          <StancePicker size="toolbar" value={stance} onChange={onStance} label="Stance" />
          <Separator orientation="vertical" className="h-6" />
          <Button type="button" size="sm" onClick={onDone}>
            Done
          </Button>
        </div>
        {noteOpen && (
          <form
            className="flex flex-col gap-1.5"
            onSubmit={(e) => {
              e.preventDefault();
              onAddNote();
            }}
          >
            <label htmlFor={noteId} className="text-sm font-medium">
              Note
            </label>
            <Textarea
              id={noteId}
              value={note}
              aria-describedby={`${noteId}-notice`}
              onChange={(e) => onNote(e.target.value)}
              className="min-h-12"
            />
            <p id={`${noteId}-notice`} className="text-xs text-muted-foreground">
              {INBOX_TEXT_NOTICE}
            </p>
            <Button type="submit" variant="outline" size="sm" className="self-start">
              Add note
            </Button>
          </form>
        )}
        {error && (
          <Alert variant="destructive">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        )}
      </CardContent>
    </Card>
  );
}
