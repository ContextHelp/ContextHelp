import { useEffect, useRef, useState } from 'react';
import type { EntitySummary, TagSummary } from '../../api/types';
import { normalizeQuery, rank, slugToMention, type ActiveToken } from '../../hint';

export const DEBOUNCE_MS = 150;
const CACHE_MAX = 50;
const LIMIT = 8;

/** Where suggestions come from: the worker's api service, or a fake. */
export interface Suggester {
  entities(q: string, limit: number): Promise<EntitySummary[]>;
  tags(prefix: string, limit: number): Promise<TagSummary[]>;
}

/** Suggested replacement for the active token, e.g. `@project.foo` or `#bar`. */
export interface Suggestion {
  value: string;
  detail?: string;
}

async function fetchRanked(
  client: Suggester,
  sigil: '@' | '#',
  query: string,
): Promise<Suggestion[]> {
  const q = normalizeQuery(sigil, query);
  if (sigil === '@') {
    const es = await client.entities(query, LIMIT);
    return rank(
      es.map((e) => ({ text: slugToMention(e.slug).slice(1), title: e.title })),
      q,
    ).map((r) => ({ value: `@${r.text}`, detail: r.title }));
  }
  const ts = await client.tags(query, LIMIT);
  return rank(
    // a label with whitespace/commas cannot be typed as one `#token`
    ts.filter((t) => !/[\s,]/.test(t.label)).map((t) => ({ text: t.label, count: t.count })),
    q,
  ).map((r) => ({ value: `#${r.text}`, detail: r.count ? String(r.count) : undefined }));
}

/**
 * Debounced (150ms) suggestions for the active `@` / `#` token, ranked
 * prefix-first. Stale results are dropped and recent results are cached per
 * sigil+prefix; failures yield an empty list.
 */
export function useSuggestions(client: Suggester | null, token: ActiveToken | null): Suggestion[] {
  const [items, setItems] = useState<Suggestion[]>([]);
  const cache = useRef<{ client: Suggester | null; map: Map<string, Suggestion[]> }>({
    client: null,
    map: new Map(),
  });
  const sigil = token?.sigil;
  const query = token?.query;

  useEffect(() => {
    if (!client || sigil === undefined || query === undefined) {
      setItems([]);
      return;
    }
    if (cache.current.client !== client) cache.current = { client, map: new Map() };
    const { map } = cache.current;
    const key = `${sigil}${query}`;
    const hit = map.get(key);
    if (hit) {
      map.delete(key); // refresh recency
      map.set(key, hit);
      setItems(hit);
      return;
    }
    const ctrl = new AbortController();
    const timer = setTimeout(() => {
      fetchRanked(client, sigil, query)
        .then((r) => {
          if (ctrl.signal.aborted) return;
          map.set(key, r);
          if (map.size > CACHE_MAX) map.delete(map.keys().next().value as string);
          setItems(r);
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
