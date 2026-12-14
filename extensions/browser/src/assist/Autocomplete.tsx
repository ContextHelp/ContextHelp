import { useCallback, useEffect, useRef, useState } from 'react';
import { rank, type ActiveToken } from '../hint';
import { mergeVariants, type AutocompleteItem } from '../ui/composites/Autocomplete';
import type { Chip } from '../ui/composites/TagChips';
import { PREFIX_DEBOUNCE_MS, type Backends, type SuggestService } from './suggest';

/** What a field's completions are about: the tab the form shows and the capture's profile. */
export interface CompletionContext {
  tabId?: number;
  /** The profile shown: a switch asks again. Not sent; the worker reads its own (FR-22). */
  profile: string | null;
}

/** Items and the token callback to hand the shared Autocomplete composite. */
export interface Completions {
  items: AutocompleteItem[];
  onQuery: (token: ActiveToken | null) => void;
}

/**
 * Completions for the `#`/`@` token at a field's caret, from the worker's
 * prefix lookup: asked 150 ms after typing pauses, the token alone, about
 * the form's tab. An answer for any token but the latest is dropped; a
 * refused or failed lookup lists nothing. Case variants merged (counts
 * added), then ranked prefix-first; the composite adds "Create … as new".
 */
export function usePrefixCompletions(
  suggest: Pick<SuggestService, 'prefix'> | undefined,
  { tabId, profile }: CompletionContext,
  onBackends: (b: Backends) => void,
): Completions {
  const [token, setToken] = useState<{ sigil: '#' | '@'; query: string } | null>(null);
  const [items, setItems] = useState<AutocompleteItem[]>([]);
  const latest = useRef(0);
  const report = useRef(onBackends);
  report.current = onBackends;
  const key = token ? `${token.sigil}${token.query}` : '';

  useEffect(() => {
    const seq = ++latest.current;
    if (!token || !suggest || tabId === undefined || !token.query) {
      setItems([]);
      return;
    }
    const t = setTimeout(() => {
      suggest.prefix({ tabId, sigil: token.sigil, query: token.query }).then(
        (a) => {
          if (seq !== latest.current) return; // stale: the token moved on
          setItems(a ? ranked(a.rows, token.query) : []);
          if (a) report.current(a.backends);
        },
        () => seq === latest.current && setItems([]),
      );
    }, PREFIX_DEBOUNCE_MS);
    return () => clearTimeout(t);
    // Keyed on the token's text: the object is rebuilt every render.
  }, [key, suggest, tabId, profile]);

  const onQuery = useCallback((t: ActiveToken | null) => setToken(t ? { sigil: t.sigil, query: t.query } : null), []);
  return { items, onQuery };
}

function ranked(rows: Array<{ value: string; count: number }>, query: string): AutocompleteItem[] {
  const q = query.replace(/\//g, '.');
  // Variants merged before ranking, so a merged entry ranks by its total count.
  const merged = mergeVariants(rows.map((r) => ({ value: r.value, count: r.count })));
  return rank(
    merged.map((r) => ({ text: r.value.slice(1), count: r.count, value: r.value })),
    q,
  ).map((r) => ({ value: r.value, ...(r.count ? { count: r.count } : {}) }));
}

/** Values committed through "Create … as new", shown as new until the capture is sent (FR-18). */
export interface CreatedValues {
  /** Hand to the composite's `onCreate`. */
  onCreate: (value: string) => void;
  /** The created values `text` still holds, as accepted chips marked new. */
  chipsIn: (text: string) => Chip[];
  /** After a send: none. */
  reset: () => void;
}

export function useCreatedValues(): CreatedValues {
  const [created, setCreated] = useState<readonly string[]>([]);
  const onCreate = useCallback(
    (value: string) => setCreated((c) => (c.some((v) => same(v, value)) ? c : [...c, value])),
    [],
  );
  const reset = useCallback(() => setCreated([]), []);
  const chipsIn = (text: string): Chip[] => {
    const tokens = text.split(/[\s,]+/);
    return created
      .filter((v) => tokens.some((t) => same(t, v)))
      .map((value) => ({ value, state: 'accepted', isNew: true }));
  };
  return { onCreate, chipsIn, reset };
}

const same = (a: string, b: string) => a.toLowerCase() === b.toLowerCase();
