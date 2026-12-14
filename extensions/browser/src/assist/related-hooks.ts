import { useQuery } from '@tanstack/react-query';
import { useEffect, useState } from 'react';
import { useActiveProfile } from '../data/hooks';
import { keys } from '../data/keys';
import { useData } from '../data/provider';
import type { RelatedAnswer } from './related';

/** Typed text waits this long after the last keystroke before it is asked with. */
export const RELATED_DEBOUNCE_MS = 400;

export interface RelatedDraft {
  /** The tab the form shows; none: no request. */
  tabId?: number;
  /** The page it shows (a new page in the same tab asks again). */
  url: string;
  mentions: string[];
  /** Typed text; the worker decides whether it is sent. */
  content: string;
}

export interface RelatedState {
  /** Undefined while loading, failed, or when the source has no related read. */
  answer: RelatedAnswer | undefined;
  isLoading: boolean;
}

function useDebounced<T>(value: T, ms: number): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setV(value), ms);
    return () => clearTimeout(t);
  }, [value, ms]);
  return v;
}

/** The page part of a related query key: what a seen-before belongs to. */
function pageOf(key: readonly unknown[]): string {
  const draft = key.at(-1) as { tabId?: number; url?: string } | undefined;
  return JSON.stringify([key.slice(0, -2), draft?.tabId, draft?.url]);
}

/**
 * Related objects and seen-before for the form's draft, through the one
 * data provider (the worker's related service). Keyed by the active
 * profile, so a switch asks again (FR-22); the profile sent is the
 * worker's, never the page's. While new
 * mentions or typed text are asked about, the last answer stays shown;
 * for another tab, URL or profile it does not, so its seen-before is never
 * shown (nor added to) on a page or profile it was not found for (FR-19
 * amendment). A failure leaves no answer: related never blocks or errors
 * the capture.
 */
export function useRelated(draft: RelatedDraft): RelatedState {
  const { source, client } = useData();
  const { profile, isLoading: sessionLoading } = useActiveProfile();
  const content = useDebounced(draft.content.trim(), RELATED_DEBOUNCE_MS);
  const mentions = draft.mentions.join(' ');
  const { tabId, url } = draft;
  const related = source.related;
  const queryKey = keys.related(profile, { tabId, url, mentions, content });
  const q = useQuery(
    {
      queryKey,
      queryFn: () =>
        related!.forDraft({
          tabId: tabId!,
          ...(draft.mentions.length ? { mentions: draft.mentions } : {}),
          ...(content ? { content } : {}),
        }),
      enabled: !!related && tabId !== undefined && !sessionLoading,
      placeholderData: (prev, prevQuery) => (prevQuery && pageOf(prevQuery.queryKey) === pageOf(queryKey) ? prev : undefined),
      retry: false,
    },
    client,
  );
  return { answer: q.error ? undefined : q.data, isLoading: q.isLoading };
}
