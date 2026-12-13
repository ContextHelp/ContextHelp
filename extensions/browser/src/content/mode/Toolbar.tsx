import { Highlighter } from 'lucide-react';
import type { SyntheticEvent } from 'react';
import { StancePicker } from '../../ui/composites/StancePicker';
import { Alert, AlertDescription } from '../../ui/primitives/alert';
import { Button } from '../../ui/primitives/button';
import { Separator } from '../../ui/primitives/separator';
import { Toggle } from '../../ui/primitives/toggle';
import type { Stance } from '../../ui/stance';

export interface ToolbarProps {
  /** The stance the next captures are staged with. */
  stance: Stance | null;
  onStance: (next: Stance | null) => void;
  /** Highlight on release armed. */
  highlight: boolean;
  onHighlight: (on: boolean) => void;
  onDone: () => void;
  /** The last refusal, shown until the next capture. */
  error: string | null;
  /** Whether an event came from the user; anything else is stopped before a control sees it. */
  trusted: (e: Event) => boolean;
}

/**
 * The capture-mode toolbar (M3), drawn in a closed shadow root: Highlight
 * (stage each selection on release), the active stance (toolbar picker) and
 * Done. Esc also leaves; leaving discards nothing. Only the user's own
 * clicks and keys reach the controls.
 */
export function Toolbar({ stance, onStance, highlight, onHighlight, onDone, error, trusted }: ToolbarProps) {
  const guard = (e: SyntheticEvent) => {
    if (trusted(e.nativeEvent)) return;
    e.stopPropagation();
    e.preventDefault();
  };
  return (
    <div
      role="group"
      aria-label="Capture mode"
      className="flex flex-col gap-2 rounded-lg border bg-card p-2 text-card-foreground shadow-md"
      onClickCapture={guard}
      onKeyDownCapture={guard}
      onPointerDownCapture={guard}
      // Keys inside the toolbar stop at its host, so Esc is taken here too.
      onKeyDown={(e) => {
        if (e.key === 'Escape') onDone();
      }}
    >
      <div className="flex items-center gap-2">
        <Toggle size="sm" pressed={highlight} onPressedChange={onHighlight}>
          <Highlighter aria-hidden />
          Highlight
        </Toggle>
        <Separator orientation="vertical" className="h-6" />
        <StancePicker size="toolbar" value={stance} onChange={onStance} label="Stance" />
        <Separator orientation="vertical" className="h-6" />
        <Button type="button" size="sm" onClick={onDone}>
          Done
        </Button>
      </div>
      {error && (
        <Alert variant="destructive">
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}
    </div>
  );
}
