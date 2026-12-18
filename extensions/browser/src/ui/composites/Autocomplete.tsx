import { useEffect, useId, useRef, useState, type KeyboardEvent } from 'react';
import { activeToken, applySuggestion, ghostRemainder, type ActiveToken } from '../../hint';
import { cn } from '../lib/cn';
import { Input } from '../primitives/input';
import { Textarea } from '../primitives/textarea';

export interface AutocompleteItem {
  /** With sigil: `#tag` or `@ns.entity`. */
  value: string;
  /** How many objects use it. */
  count?: number;
  /** A short description shown beside it (an entity's title). */
  detail?: string;
}

export interface AutocompleteProps {
  value: string;
  onChange: (value: string) => void;
  /** Candidates for the current token; the caller fetches them on `onQuery`. */
  items: AutocompleteItem[];
  /** The `#`/`@` token at the caret changed (null: none). */
  onQuery: (token: ActiveToken | null) => void;
  /** A value not in `items` was committed through the "Create … as new" row. */
  onCreate?: (value: string) => void;
  label: string;
  /** Said after the label, quieter: "(optional, private to you)". Part of the field's name. */
  aside?: string;
  placeholder?: string;
  multiline?: boolean;
  /**
   * Single-line only: while the highlighted entry extends the typed token
   * (case-exact) and the caret is at the end, its rest shows inline, faded;
   * ArrowRight accepts it.
   */
  ghost?: boolean;
  /** Marks the field invalid (aria-invalid); the caller shows why. */
  invalid?: boolean;
  /** id of the element describing the field (help, error). */
  describedBy?: string;
  /** The field's tooltip (help shown on hover). */
  title?: string;
  className?: string;
}

/** Case variants (`#Go`, `#go`) as one entry: first spelling kept, counts added. */
export function mergeVariants(items: AutocompleteItem[]): AutocompleteItem[] {
  const byKey = new Map<string, AutocompleteItem>();
  for (const it of items) {
    const key = it.value.toLowerCase();
    const seen = byKey.get(key);
    if (!seen) byKey.set(key, { ...it });
    else if (it.count !== undefined) seen.count = (seen.count ?? 0) + it.count;
  }
  return [...byKey.values()];
}

interface Option {
  value: string;
  count?: number;
  detail?: string;
  create?: boolean;
}

function optionsFor(token: ActiveToken | null, items: AutocompleteItem[]): Option[] {
  if (!token) return [];
  const merged = mergeVariants(items.filter((i) => i.value.startsWith(token.sigil)));
  const typed = `${token.sigil}${token.query}`;
  const known = merged.some((i) => i.value.toLowerCase() === typed.toLowerCase());
  return token.query && !known ? [...merged, { value: typed, create: true }] : merged;
}

/**
 * Text field with `#tag` / `@mention` completion over caller-supplied items:
 * case variants merged, usage count per entry, last row "Create … as new".
 * Arrows move, Enter or Tab accept, Esc closes.
 */
export function Autocomplete({
  value,
  onChange,
  items,
  onQuery,
  onCreate,
  label,
  aside,
  placeholder,
  multiline = false,
  ghost = false,
  invalid = false,
  describedBy,
  title,
  className,
}: AutocompleteProps) {
  const id = useId();
  const ref = useRef<HTMLInputElement & HTMLTextAreaElement>(null);
  const [caret, setCaret] = useState(0);
  const [focused, setFocused] = useState(false);
  const [dismissed, setDismissed] = useState(false);
  const [active, setActive] = useState(0);

  const token = focused && !dismissed ? activeToken(value, caret) : null;
  const tokenKey = token ? `${token.sigil}${token.query}@${token.start}` : '';
  const options = optionsFor(token, items);
  const open = options.length > 0;
  const index = Math.min(active, Math.max(options.length - 1, 0));
  const highlighted = options[index];
  const rest =
    ghost && !multiline && token && highlighted && !highlighted.create && caret === value.length
      ? ghostRemainder(token, highlighted.value)
      : null;

  const onQueryRef = useRef(onQuery);
  onQueryRef.current = onQuery;
  useEffect(() => {
    onQueryRef.current(token);
    // Keyed on the token's identity: the object itself is rebuilt every render.
  }, [tokenKey]);

  function pick(i: number) {
    const opt = options[i];
    if (!token || !opt) return;
    const next = applySuggestion(value, token, opt.value);
    onChange(next.text);
    if (opt.create) onCreate?.(opt.value);
    setActive(0);
    setCaret(next.caret);
    requestAnimationFrame(() => ref.current?.setSelectionRange(next.caret, next.caret));
  }

  function onKeyDown(e: KeyboardEvent<HTMLInputElement | HTMLTextAreaElement>) {
    if (!open) return;
    switch (e.key) {
      case 'ArrowDown':
        e.preventDefault();
        setActive((index + 1) % options.length);
        break;
      case 'ArrowUp':
        e.preventDefault();
        setActive((index - 1 + options.length) % options.length);
        break;
      case 'ArrowRight': {
        const el = e.currentTarget;
        if (rest !== null && el.selectionStart === value.length && el.selectionEnd === value.length) {
          e.preventDefault();
          pick(index);
        }
        break;
      }
      case 'Enter':
      case 'Tab':
        e.preventDefault();
        pick(index);
        break;
      case 'Escape':
        e.preventDefault();
        setDismissed(true);
        break;
    }
  }

  const sync = (el: HTMLInputElement | HTMLTextAreaElement) =>
    setCaret(el.selectionStart ?? el.value.length);
  const field = {
    id: `${id}-field`,
    ref,
    role: 'combobox',
    'aria-expanded': open,
    'aria-controls': `${id}-list`,
    'aria-autocomplete': 'list' as const,
    'aria-activedescendant': open ? `${id}-opt-${index}` : undefined,
    'aria-invalid': invalid || undefined,
    'aria-describedby': describedBy,
    title,
    autoComplete: 'off',
    placeholder,
    value,
    onChange: (e: { target: HTMLInputElement | HTMLTextAreaElement }) => {
      setDismissed(false);
      setActive(0);
      onChange(e.target.value);
      sync(e.target);
    },
    onFocus: (e: { currentTarget: HTMLInputElement | HTMLTextAreaElement }) => {
      setFocused(true);
      sync(e.currentTarget);
    },
    onBlur: () => setFocused(false),
    onKeyDown,
    onKeyUp: (e: { currentTarget: HTMLInputElement | HTMLTextAreaElement }) => sync(e.currentTarget),
    onClick: (e: { currentTarget: HTMLInputElement | HTMLTextAreaElement }) => sync(e.currentTarget),
  };

  return (
    <div className={cn('relative grid w-full min-w-0 gap-1.5', className)}>
      <label htmlFor={field.id} className="text-label font-semibold">
        {label}
        {aside && <span className="font-normal text-muted-foreground"> {aside}</span>}
      </label>
      {multiline ? (
        <Textarea {...field} rows={3} />
      ) : ghost ? (
        <div className="relative">
          {/* Same box, padding and type as the Input, so the rest lines up after the typed text. */}
          <div
            aria-hidden
            className="pointer-events-none absolute inset-0 flex items-center overflow-hidden border border-transparent px-3 py-2.5 text-sm whitespace-pre"
          >
            <span className="invisible">{value}</span>
            {rest !== null && (
              <span data-ghost className="text-muted-foreground">
                {rest}
              </span>
            )}
          </div>
          <Input {...field} type="text" className="relative" />
        </div>
      ) : (
        <Input {...field} type="text" />
      )}
      <ul
        id={`${id}-list`}
        role="listbox"
        aria-label={`${label} suggestions`}
        hidden={!open}
        className="absolute top-full right-0 left-0 z-50 mt-1 max-h-48 overflow-auto rounded-md border bg-popover p-1 text-sm text-popover-foreground shadow-md"
      >
        {options.map((o, i) => (
          <li
            key={o.create ? `create:${o.value}` : o.value}
            id={`${id}-opt-${i}`}
            role="option"
            aria-selected={i === index}
            data-create={o.create || undefined}
            className="flex cursor-default items-center justify-between gap-2 rounded-sm px-2 py-1 aria-selected:bg-accent aria-selected:text-accent-foreground"
            onMouseDown={(e) => {
              e.preventDefault(); // keep focus in the field
              pick(i);
            }}
          >
            <span className="truncate">{o.create ? `Create ${o.value} as new` : o.value}</span>
            {(o.detail ?? o.count) !== undefined && (
              <span className="truncate text-xs text-muted-foreground">{o.detail ?? o.count}</span>
            )}
          </li>
        ))}
      </ul>
      <div role="status" aria-live="polite" className="sr-only">
        {open ? `${options.length} suggestions` : ''}
      </div>
    </div>
  );
}
