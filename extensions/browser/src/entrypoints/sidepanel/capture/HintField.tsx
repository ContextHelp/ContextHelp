import { useId, useState } from 'react';
import type { Completions } from '../../../assist/Autocomplete';
import { committedInvalidMentions, type ActiveToken } from '../../../hint';
import { Autocomplete } from '../../../ui/composites/Autocomplete';

/** The hint syntax: the field's tooltip and its accessible description. */
export const HINTS_HELP = '@ns.name mentions an entity; #tag or a word is a hint; \\@text sends a literal @.';

interface Props {
  value: string;
  onChange: (next: string) => void;
  /** Check every token whatever the focus and caret (set on submit). */
  forceValidate?: boolean;
  /** Completion for the token at the caret (the form's prefix lookup). */
  completions: Completions;
  /** A value committed through "Create … as new". */
  onCreate?: (value: string) => void;
  /** The field's label; `Hints` unless set. */
  label?: string;
}

/**
 * Hints: `#tag`, `@ns.name` and plain words, with completion for the token
 * at the caret (shared Autocomplete, ghost on). A malformed `@` mention is
 * flagged once committed (a separator follows it, the field loses focus, or
 * submit) and is sent as a plain hint. The syntax help is the field's
 * tooltip and accessible description, not a visible line.
 */
export function HintField({ value, onChange, forceValidate = false, completions, onCreate, label = 'Hints' }: Props) {
  const id = useId();
  const [token, setToken] = useState<ActiveToken | null>(null);
  const [focused, setFocused] = useState(false);
  // The token the caret is in is the one still being typed; with none, every token is committed.
  const invalid = committedInvalidMentions(value, { caret: token?.end ?? -1, focused, force: forceValidate });

  return (
    <div className="grid gap-2 text-sm" onFocus={() => setFocused(true)} onBlur={() => setFocused(false)}>
      <Autocomplete
        label={label}
        placeholder="@project.name #tag keywords"
        value={value}
        onChange={onChange}
        items={completions.items}
        onQuery={(t) => {
          setToken(t);
          completions.onQuery(t);
        }}
        onCreate={onCreate}
        ghost
        invalid={invalid.length > 0}
        describedBy={invalid.length > 0 ? `${id}-help ${id}-warn` : `${id}-help`}
        title={HINTS_HELP}
      />
      {/* No visible line: the help is the tooltip and, here, the description. */}
      <p id={`${id}-help`} className="sr-only">
        {HINTS_HELP}
      </p>
      {invalid.length > 0 && (
        <p id={`${id}-warn`} role="alert" className="text-xs text-destructive">
          Not a valid mention (sent as a plain hint): {invalid.join(', ')}. Prefix with <code>\</code> to send a literal @.
        </p>
      )}
    </div>
  );
}
