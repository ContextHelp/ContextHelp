import { useId, useRef, useState, type KeyboardEvent } from 'react';
import type { ApiClient } from '../../api/client';
import { activeToken, applySuggestion, committedInvalidMentions, ghostRemainder } from '../../hint';
import { useSuggestions } from './useSuggestions';

interface Props {
  value: string;
  onChange: (next: string) => void;
  client: ApiClient | null;
  /** Validate every token regardless of focus/caret (set on submit). */
  forceValidate?: boolean;
}

/** Text input with inline `@mention` / `#tag` autocomplete (ARIA combobox). */
export function HintField({ value, onChange, client, forceValidate = false }: Props) {
  const id = useId();
  const listId = `${id}-list`;
  const inputRef = useRef<HTMLInputElement>(null);
  const [caret, setCaret] = useState(0);
  const [focused, setFocused] = useState(false);
  const [active, setActive] = useState(0);
  const [dismissed, setDismissed] = useState(false);

  const token = dismissed || !focused ? null : activeToken(value, caret);
  const items = useSuggestions(client, token);
  const open = token !== null && items.length > 0;
  const index = Math.min(active, Math.max(items.length - 1, 0));
  const ghost =
    open && caret === value.length ? ghostRemainder(token, items[index].value) : null;
  const invalid = committedInvalidMentions(value, { caret, focused, force: forceValidate });
  const announce = open ? `${items.length} suggestions, ${items[index].value} selected` : '';

  function sync(el: HTMLInputElement) {
    setCaret(el.selectionStart ?? el.value.length);
  }

  function pick(i: number) {
    if (!token || !items[i]) return;
    const next = applySuggestion(value, token, items[i].value);
    onChange(next.text);
    setActive(0);
    setCaret(next.caret);
    requestAnimationFrame(() => inputRef.current?.setSelectionRange(next.caret, next.caret));
  }

  function onKeyDown(e: KeyboardEvent<HTMLInputElement>) {
    if (!open) return;
    switch (e.key) {
      case 'ArrowDown':
        e.preventDefault();
        setActive((index + 1) % items.length);
        break;
      case 'ArrowUp':
        e.preventDefault();
        setActive((index - 1 + items.length) % items.length);
        break;
      case 'ArrowRight': {
        const el = e.currentTarget;
        if (ghost !== null && el.selectionStart === value.length && el.selectionEnd === value.length) {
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

  return (
    <div className="field">
      <label htmlFor={`${id}-input`}>Hints</label>
      <div className="ghost-wrap">
        <div className="ghost-mirror" aria-hidden="true" data-testid="ghost">
          <span className="ghost-typed">{value}</span>
          {ghost !== null && <span className="ghost-rest">{ghost}</span>}
        </div>
        <input
          id={`${id}-input`}
          ref={inputRef}
          type="text"
          role="combobox"
          aria-expanded={open}
          aria-controls={listId}
          aria-autocomplete="both"
          aria-activedescendant={open ? `${id}-opt-${index}` : undefined}
          aria-invalid={invalid.length > 0 || undefined}
          autoComplete="off"
          placeholder="@project.name #tag keywords"
          value={value}
          onChange={(e) => {
            setDismissed(false);
            setActive(0);
            onChange(e.target.value);
            sync(e.target);
          }}
          onFocus={(e) => {
            setFocused(true);
            sync(e.currentTarget);
          }}
          onBlur={() => setFocused(false)}
          onKeyDown={onKeyDown}
          onKeyUp={(e) => sync(e.currentTarget)}
          onClick={(e) => sync(e.currentTarget)}
        />
      </div>
      <small>@ns.name mentions an entity; #tag or a word is a hint; \@text sends a literal @.</small>
      <ul id={listId} role="listbox" aria-label="Suggestions" hidden={!open}>
        {items.map((s, i) => (
          <li
            key={s.value}
            id={`${id}-opt-${i}`}
            role="option"
            aria-selected={i === index}
            onMouseDown={(e) => {
              e.preventDefault(); // keep focus in the input
              pick(i);
            }}
          >
            <span>{s.value}</span>
            {s.detail ? <small>{s.detail}</small> : null}
          </li>
        ))}
      </ul>
      <div role="status" aria-live="polite" className="sr-only">
        {announce}
      </div>
      {invalid.length > 0 && (
        <p className="warn">
          Not a valid mention (sent as a plain hint): {invalid.join(', ')}. Prefix with <code>\</code> to send a literal @.
        </p>
      )}
    </div>
  );
}
