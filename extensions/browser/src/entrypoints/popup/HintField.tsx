import { useId, useRef, useState, type KeyboardEvent } from 'react';
import type { Client } from '../../api/client';
import { activeToken, applySuggestion } from '../../hint';
import { useSuggestions } from './useSuggestions';

interface Props {
  value: string;
  onChange: (next: string) => void;
  client: Client | null;
}

/** Text input with inline `@mention` / `#tag` autocomplete (ARIA combobox). */
export function HintField({ value, onChange, client }: Props) {
  const id = useId();
  const listId = `${id}-list`;
  const inputRef = useRef<HTMLInputElement>(null);
  const [caret, setCaret] = useState(0);
  const [active, setActive] = useState(0);
  const [dismissed, setDismissed] = useState(false);

  const token = dismissed ? null : activeToken(value, caret);
  const items = useSuggestions(client, token);
  const open = token !== null && items.length > 0;
  const index = Math.min(active, Math.max(items.length - 1, 0));

  function sync(el: HTMLInputElement) {
    setCaret(el.selectionStart ?? el.value.length);
  }

  function pick(i: number) {
    if (!token || !items[i]) return;
    const next = applySuggestion(value, token, items[i].value);
    onChange(next.text);
    setActive(0);
    requestAnimationFrame(() => {
      inputRef.current?.setSelectionRange(next.caret, next.caret);
      setCaret(next.caret);
    });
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
      <input
        id={`${id}-input`}
        ref={inputRef}
        type="text"
        role="combobox"
        aria-expanded={open}
        aria-controls={listId}
        aria-autocomplete="list"
        aria-activedescendant={open ? `${id}-opt-${index}` : undefined}
        autoComplete="off"
        placeholder="@project.name #tag keywords"
        value={value}
        onChange={(e) => {
          setDismissed(false);
          setActive(0);
          onChange(e.target.value);
          sync(e.target);
        }}
        onKeyDown={onKeyDown}
        onKeyUp={(e) => sync(e.currentTarget)}
        onClick={(e) => sync(e.currentTarget)}
      />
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
    </div>
  );
}
