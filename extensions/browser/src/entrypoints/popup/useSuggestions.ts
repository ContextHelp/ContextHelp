import { useEffect, useState } from 'react';
import type { Client } from '../../api/client';
import { slugToMention, type ActiveToken } from '../../hint';

export const DEBOUNCE_MS = 200;

/** Suggested replacement for the active token, e.g. `@project.foo` or `#bar`. */
export interface Suggestion {
  value: string;
  detail?: string;
}

/**
 * Debounced suggestions for the active `@` / `#` token. Stale responses are
 * aborted; failures yield an empty list.
 */
export function useSuggestions(client: Client | null, token: ActiveToken | null): Suggestion[] {
  const [items, setItems] = useState<Suggestion[]>([]);
  const sigil = token?.sigil;
  const query = token?.query;

  useEffect(() => {
    if (!client || sigil === undefined || query === undefined) {
      setItems([]);
      return;
    }
    const ctrl = new AbortController();
    const timer = setTimeout(() => {
      const run =
        sigil === '@'
          ? client.entities(query, 8, ctrl.signal).then((es) =>
              es.map((e) => ({ value: slugToMention(e.slug), detail: e.title })),
            )
          : client
              .tags(query, 8, ctrl.signal)
              .then((ts) => ts.map((t) => ({ value: `#${t}` })));
      run
        .then((r) => {
          if (!ctrl.signal.aborted) setItems(r);
        })
        .catch(() => {
          if (!ctrl.signal.aborted) setItems([]);
        });
    }, DEBOUNCE_MS);
    return () => {
      clearTimeout(timer);
      ctrl.abort();
    };
  }, [client, sigil, query]);

  return items;
}
