import { RadioGroup as RadioGroupPrimitive } from 'radix-ui';
import { useState } from 'react';
import { BROWSER } from '../../env/build';
import { OPEN_IN_VALUES, type OpenIn } from '../../open-in';
import { settingsService } from '../../services/settings';
import { Field, FieldHelp, FieldLabel } from '../../ui/composites/Field';
import { cn } from '../../ui/lib/cn';
import type { SettingsView } from '../../worker/settings';
import { SettingsPage } from './SettingsPage';
import { LABELS, sentence, useFieldState, type Message } from './shared';
import { openInLabel } from './summaries';

/** A small drawing of each choice: a page with the panel at its side, or a window over a page. */
function Picture({ value }: { value: OpenIn }) {
  return (
    <svg aria-hidden width="56" height="40" viewBox="0 0 56 40" className="shrink-0">
      {value === 'panel' ? (
        <>
          <rect x="0" y="0" width="56" height="40" rx="5" className="fill-raised" />
          <rect x="38" y="0" width="18" height="40" rx="5" className="fill-primary" />
          <rect x="38" y="0" width="8" height="40" className="fill-primary" />
        </>
      ) : (
        <>
          <rect x="0" y="0" width="42" height="30" rx="4" className="fill-muted" />
          <rect x="28" y="12" width="28" height="28" rx="4" className="fill-border" />
        </>
      )}
    </svg>
  );
}

/**
 * Where the toolbar button, shortcuts, menus and the address bar open
 * ctxt: the browser's side panel (Firefox: sidebar) or a window of its own.
 * One tile per choice, one chosen; arrow keys move between them.
 */
export function OpenInPage({ view, onSaved, onBack }: { view: SettingsView; onSaved: (v: SettingsView) => void; onBack: () => void }) {
  const settings = settingsService.get();
  const f = useFieldState(view, ['openIn'], ['openIn']);
  const loaded = view.openIn.status === 'ok' ? view.openIn.value : null;
  const [openIn, setOpenIn] = useState<OpenIn | null>(loaded);
  const [message, setMessage] = useState<Message>(null);
  const dirty = openIn !== loaded || f.anyEntered;

  function cancel() {
    setOpenIn(loaded);
    setMessage(null);
    f.clear();
  }

  async function save() {
    // Entered again but nothing chosen yet: say so on the tiles.
    if (openIn === null) {
      setMessage(null);
      f.markInvalid({ openIn: 'Choose where to open ctxt.' }, { save: true });
      return;
    }
    try {
      const res = await settings.update({ openIn });
      const next = res.settings.openIn;
      setOpenIn(next.status === 'ok' ? next.value : null);
      f.clear();
      setMessage({ kind: 'ok', text: 'Saved.' });
      onSaved(res.settings);
    } catch (err) {
      setMessage({ kind: 'error', text: `Not saved: ${sentence(err)}` });
    }
  }

  return (
    <SettingsPage title="Open ctxt in" onBack={onBack} onSubmit={save} dirty={dirty}
      saveBar={{ invalid: f.errorCount, message, onCancel: cancel }}>
      <Field>
        <FieldLabel id="openIn-label" className="text-small/4 font-bold">
          {LABELS.openIn}
        </FieldLabel>
        <RadioGroupPrimitive.Root
          aria-labelledby="openIn-label"
          {...f.invalid('openIn', 'openIn-help')}
          value={openIn ?? ''}
          disabled={!f.live('openIn')}
          orientation="horizontal"
          onValueChange={(v) => {
            setOpenIn(v as OpenIn);
            f.edited('openIn');
          }}
          className="flex min-w-0 gap-2"
        >
          {OPEN_IN_VALUES.map((v, i) => (
            <RadioGroupPrimitive.Item
              key={v}
              // The first tile takes focus when the choice is marked.
              id={i === 0 ? 'openIn' : undefined}
              value={v}
              className={cn(
                'flex min-w-0 grow basis-0 flex-col items-center gap-2 rounded-xl border bg-secondary px-1.5 pt-3 pb-2.5 text-label font-medium text-foreground outline-none',
                'hover:border-border-strong focus-visible:focus-ring disabled:cursor-not-allowed disabled:bg-disabled disabled:text-disabled-foreground',
                'border-border data-[state=checked]:border-2 data-[state=checked]:border-ring data-[state=checked]:bg-info-bg data-[state=checked]:font-semibold',
              )}
            >
              <Picture value={v} />
              {openInLabel(v, BROWSER)}
            </RadioGroupPrimitive.Item>
          ))}
        </RadioGroupPrimitive.Root>
        {f.fieldError('openIn')}
        {f.unreadable('openIn', LABELS.openIn)}
        <FieldHelp id="openIn-help">Where the toolbar button, shortcuts, menus and the address bar open ctxt.</FieldHelp>
      </Field>
    </SettingsPage>
  );
}
