import { useId, useRef, useState, type KeyboardEvent } from 'react';
import { cn } from '../lib/cn';

export interface ChipInputProps {
  /** Names the list and the text field ("Allowed domains"). */
  label: string;
  values: readonly string[];
  onChange: (values: string[]) => void;
  placeholder?: string;
  /** Normalises a typed entry; null refuses it (it stays in the field). */
  accept?: (raw: string) => string | null;
  id?: string;
  disabled?: boolean;
  'aria-invalid'?: boolean;
  'aria-describedby'?: string;
}

/**
 * A list of short entries as chips, each with its own remove button, and
 * a text field after them. Enter, comma or leaving the field adds what
 * was typed; Backspace in an empty field takes the last chip back into
 * the field. A duplicate is not added twice.
 */
export function ChipInput({ label, values, onChange, placeholder, accept = (s) => s, id, disabled, ...aria }: ChipInputProps) {
  const own = useId();
  const inputId = id ?? own;
  const [draft, setDraft] = useState('');
  // What the last action did, for screen readers ("Added a.test").
  const [said, setSaid] = useState('');
  const root = useRef<HTMLDivElement>(null);
  const field = useRef<HTMLInputElement>(null);

  function add(): boolean {
    const raw = draft.trim();
    if (!raw) return true;
    const v = accept(raw);
    if (v === null) return false;
    if (!values.includes(v)) onChange([...values, v]);
    setSaid(values.includes(v) ? `${v} is already in the list` : `Added ${v}`);
    setDraft('');
    return true;
  }

  function onKeyDown(e: KeyboardEvent<HTMLInputElement>) {
    if (e.key === 'Enter' || e.key === ',') {
      e.preventDefault();
      add();
    } else if (e.key === 'Backspace' && draft === '' && values.length > 0) {
      e.preventDefault();
      const last = values[values.length - 1];
      setDraft(last);
      onChange(values.slice(0, -1));
      setSaid(`${last} moved back to the field`);
    }
  }

  return (
    <div
      ref={root}
      className={cn(
        'flex min-w-0 flex-wrap items-center gap-1.5 rounded-md border border-input bg-muted p-2',
        'focus-within:focus-ring',
        disabled && 'cursor-not-allowed bg-disabled text-disabled-foreground',
        aria['aria-invalid'] && 'border-destructive',
      )}
    >
      {values.length > 0 && (
        <ul role="list" aria-label={label} className="contents">
          {values.map((v) => (
            <li
              key={v}
              className="inline-flex max-w-full items-center rounded-full border border-border bg-secondary px-2 py-[3px] text-label text-foreground"
            >
              <span className="min-w-0 truncate">{v}</span>
              <button
                type="button"
                aria-label={`Remove ${v}`}
                disabled={disabled}
                // The design's mark: a space and × in the chip's own type, drawn so the chip still reads as its name.
                // An empty 24px square centred on it takes the clicks; nothing of it is drawn.
                className="relative shrink-0 rounded-sm text-label leading-4 whitespace-pre text-foreground outline-none before:content-['_×'] after:absolute after:top-1/2 after:left-1/2 after:size-6 after:-translate-1/2 after:content-[''] hover:bg-accent focus-visible:focus-ring disabled:text-disabled-foreground"
                onClick={() => {
                  // Focus moves to the next chip's remove button, else the previous one, else the field.
                  const buttons = [...(root.current?.querySelectorAll<HTMLButtonElement>('li button') ?? [])];
                  const i = buttons.findIndex((b) => b.getAttribute('aria-label') === `Remove ${v}`);
                  (buttons[i + 1] ?? buttons[i - 1] ?? field.current)?.focus();
                  onChange(values.filter((x) => x !== v));
                  setSaid(`Removed ${v}`);
                }}
              >
              </button>
            </li>
          ))}
        </ul>
      )}
      <input
        ref={field}
        id={inputId}
        aria-label={label}
        aria-invalid={aria['aria-invalid'] || undefined}
        aria-describedby={aria['aria-describedby']}
        value={draft}
        disabled={disabled}
        placeholder={placeholder}
        autoComplete="off"
        spellCheck={false}
        className="min-w-24 grow basis-24 bg-transparent p-[3px] text-small/4 text-foreground outline-none placeholder:text-muted-foreground"
        onChange={(e) => setDraft(e.target.value)}
        onKeyDown={onKeyDown}
        onBlur={() => void add()}
      />
      <span role="status" className="sr-only">
        {said}
      </span>
    </div>
  );
}
