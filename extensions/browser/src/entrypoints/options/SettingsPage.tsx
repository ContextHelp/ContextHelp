import { ChevronLeft } from 'lucide-react';
import { useEffect, useRef, type FormEvent, type ReactNode } from 'react';
import { Button } from '../../ui/primitives/button';
import { cn } from '../../ui/lib/cn';
import type { Message } from './shared';

/**
 * A settings screen's top bar: Back on the left, the title centred. With
 * `autoFocus` (a page opened from the root, or settings opened in the
 * panel) the title takes focus, so a screen reader announces where Back or
 * a row led.
 */
export function SettingsHeader({ title, onBack, autoFocus = true }: { title: string; onBack?: () => void; autoFocus?: boolean }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (autoFocus) ref.current?.focus();
    // Once, when the screen opens.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  return (
    <header className="flex min-w-0 items-center gap-2 border-b border-border px-3 py-2.5">
      {/* As drawn: Back as wide as its content; without it, a block as wide as the right end's keeps the title centred. */}
      {onBack ? (
        <Button
          type="button"
          variant="ghost"
          size="sm"
          onClick={onBack}
          className="h-[30px] shrink-0 gap-1 pr-2.5 pl-1.5 text-body/[18px] font-medium has-[>svg]:pr-2.5 has-[>svg]:pl-1.5"
        >
          <ChevronLeft aria-hidden className="size-[18px]" />
          Back
        </Button>
      ) : (
        <div aria-hidden className="w-16 shrink-0" />
      )}
      {/* The title takes the rest of the bar, centred; its ink a pixel under the line's centre, as drawn. */}
      <div
        ref={ref}
        role="heading"
        aria-level={1}
        tabIndex={-1}
        className="relative top-px min-w-0 grow basis-0 text-center text-heading font-semibold break-words text-foreground outline-none"
      >
        {title}
      </div>
      <div aria-hidden className="w-16 shrink-0" />
    </header>
  );
}

export interface SaveBarProps {
  dirty: boolean;
  /** Fields a save marked invalid: Save waits for them. */
  invalid: number;
  /** The last save's result (or the reason it failed). */
  message: Message;
  onCancel: () => void;
}

/** "Fix N fields to save". */
const fixText = (n: number) => `Fix ${n} ${n === 1 ? 'field' : 'fields'} to save`;

/**
 * The foot of a settings page: what state the page is in, Cancel (with
 * unsaved changes) and Save. Two live regions stay in place: a polite one
 * for the state ("Unsaved changes", "Saved.") and an alert, empty unless a
 * save needs fixing or failed. Save stays focusable while nothing changed
 * (aria-disabled), so focus is not lost when a save succeeds; Cancel hands
 * focus to Save, as it goes.
 */
export function SaveBar({ dirty, invalid, message, onCancel }: SaveBarProps) {
  const save = useRef<HTMLButtonElement>(null);
  const failedSave = message?.kind === 'error';
  const warning = invalid > 0 ? fixText(invalid) : failedSave ? message.text : '';
  const status = warning ? '' : dirty ? 'Unsaved changes' : (message?.text ?? 'No unsaved changes');
  return (
    <div className="flex min-w-0 items-center gap-3 border-t border-border px-4 py-3">
      <div className="min-w-0 grow basis-0 text-small/4">
        <p id="save-status" role="status" className={dirty ? 'font-medium text-warning' : 'text-muted-foreground'}>
          {status}
        </p>
        <p id="save-alert" role="alert" className="font-medium text-destructive">
          {warning}
        </p>
      </div>
      {dirty && (
        <Button
          type="button"
          variant="ghost"
          className="px-3.5 text-body font-medium text-muted-foreground active:text-accent-foreground"
          onClick={() => {
            save.current?.focus();
            onCancel();
          }}
        >
          Cancel
        </Button>
      )}
      <Button
        ref={save}
        type="submit"
        aria-disabled={!dirty}
        aria-describedby="save-status save-alert"
        className={cn(
          'h-[38px] rounded-[9px] px-[18px] font-semibold',
          'aria-disabled:cursor-not-allowed aria-disabled:bg-disabled aria-disabled:text-disabled-foreground aria-disabled:hover:bg-disabled aria-disabled:active:bg-disabled',
        )}
      >
        Save
      </Button>
    </div>
  );
}

export interface SettingsPageProps {
  title: string;
  onBack?: () => void;
  onSubmit: () => void | Promise<void>;
  /** Unsaved changes: Save does nothing without them. */
  dirty: boolean;
  children: ReactNode;
  saveBar: Omit<SaveBarProps, 'dirty'>;
  /** Spacing of the fields, when a page's design sets its own. */
  bodyClassName?: string;
}

/**
 * A settings page: header, the fields, and the save bar under them. The
 * page's own checks speak for the fields (noValidate): a field marked
 * invalid stays marked until edited.
 */
export function SettingsPage({ title, onBack, onSubmit, dirty, children, saveBar, bodyClassName }: SettingsPageProps) {
  return (
    <div className="flex min-w-0 flex-col">
      <SettingsHeader title={title} onBack={onBack} />
      <form
        noValidate
        className="flex min-w-0 flex-col"
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          if (dirty) void onSubmit();
        }}
      >
        <div className={cn('flex min-w-0 flex-col gap-[18px] p-4', bodyClassName)}>{children}</div>
        <SaveBar dirty={dirty} {...saveBar} />
      </form>
    </div>
  );
}
