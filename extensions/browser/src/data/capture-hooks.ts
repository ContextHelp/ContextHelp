import { useQuery } from '@tanstack/react-query';
import { useEffect, useState } from 'react';
import type { EntitySummary, TagSummary } from '../api/types';
import { normalizeQuery, rank, slugToMention, type ActiveToken } from '../hint';
import { keys } from './keys';
import { useData } from './provider';
import { NotSupported, type ConnectionState } from './source';
import type { Loadable } from './hooks';

/** How long a connection test answers for (FR-15 header). */
export const CONNECTION_TTL_MS = 30_000;
/** Typing pause before a completion request. */
export const COMPLETION_DEBOUNCE_MS = 150;
const COMPLETION_LIMIT = 8;

function loadable<T>(q: { data: T | undefined; isLoading: boolean; error: unknown }, supported: boolean): Loadable<T> {
  return { data: q.data, isLoading: supported && q.isLoading, error: supported ? q.error : null, supported };
}

/**
 * The saved server and token as the connection test finds them, tested at
 * most once per 30 s however many views ask; unsupported without a test.
 */
export function useConnection(): Loadable<ConnectionState> {
  const { source, client } = useData();
  const test = source.connection?.test;
  const q = useQuery(
    {
      queryKey: keys.connection(),
      queryFn: () => (test ? source.connection!.test() : Promise.reject(new NotSupported('connection test'))),
      staleTime: CONNECTION_TTL_MS,
      enabled: !!test,
    },
    client,
  );
  return loadable(q, !!test);
}

/**
 * Whether the saved token is the server owner's. False until known, when
 * the source cannot tell, and when the check fails: the restricted wording
 * is true for every caller.
 */
export function useIsOwner(): boolean {
  const { source, client } = useData();
  const isOwner = source.caller?.isOwner;
  const q = useQuery(
    {
      queryKey: keys.owner(),
      queryFn: () => source.caller!.isOwner(),
      enabled: !!isOwner,
      retry: false,
    },
    client,
  );
  return q.data === true;
}

/** A completion for the token at the caret: `@ns.name` or `#tag`. */
export interface Completion {
  value: string;
  /** How many objects use a tag. */
  count?: number;
  /** An entity's title. */
  detail?: string;
}

async function ranked(
  suggest: NonNullable<ReturnType<typeof useData>['source']['suggest']>,
  sigil: '@' | '#',
  query: string,
): Promise<Completion[]> {
  const q = normalizeQuery(sigil, query);
  if (sigil === '@') {
    const es: EntitySummary[] = await suggest.entities(query, COMPLETION_LIMIT);
    return rank(
      es.map((e) => ({ text: slugToMention(e.slug).slice(1), title: e.title })),
      q,
    ).map((r) => ({ value: `@${r.text}`, ...(r.title ? { detail: r.title } : {}) }));
  }
  const ts: TagSummary[] = await suggest.tags(query, COMPLETION_LIMIT);
  return rank(
    // a label with whitespace or a comma cannot be typed as one `#token`
    ts.filter((t) => !/[\s,]/.test(t.label)).map((t) => ({ text: t.label, count: t.count })),
    q,
  ).map((r) => ({ value: `#${r.text}`, ...(r.count ? { count: r.count } : {}) }));
}

/**
 * Completions for the `#`/`@` token at the caret, ranked prefix-first,
 * fetched 150 ms after typing pauses and cached per sigil and prefix. No
 * token, no completion source or a failed read: none.
 */
export function useCompletions(token: ActiveToken | null): Completion[] {
  const { source, client } = useData();
  const typed = token ? { sigil: token.sigil, query: token.query } : null;
  const [settled, setSettled] = useState<{ sigil: '@' | '#'; query: string } | null>(null);
  const key = typed ? `${typed.sigil}${typed.query}` : '';
  useEffect(() => {
    if (!typed) {
      setSettled(null);
      return;
    }
    const t = setTimeout(() => setSettled(typed), COMPLETION_DEBOUNCE_MS);
    return () => clearTimeout(t);
    // Keyed on the token's text: the object is rebuilt every render.
  }, [key]);
  const current = settled && typed && settled.sigil === typed.sigil && settled.query === typed.query ? settled : null;
  const q = useQuery(
    {
      queryKey: keys.suggest(current?.sigil ?? '#', current?.query ?? ''),
      queryFn: () => ranked(source.suggest!, current!.sigil, current!.query),
      enabled: !!current && !!source.suggest,
      retry: false,
      staleTime: Infinity,
    },
    client,
  );
  return current && q.data ? q.data : [];
}
