import { useCallback, useEffect, useRef, useState } from 'react';
import { TagChips, type Chip } from '../ui/composites/TagChips';
import { feedbackOf, type Backends, type SuggestService, type Suggestion, type SuggestionFeedback } from './suggest';

/** Under the chips while the server's suggest model is hosted: no draft goes to it (FR-17, no opt-in yet). */
export const MATCH_ONLY_HOSTED = "Suggestions use this page's URL and title only: this server's suggest model is hosted.";

/** What the chips are about: the tab the form shows, and the profile the capture goes into. */
export interface SuggestContext {
  tabId?: number;
  /** The tab's URL: a new page asks again. */
  url: string;
  /** The profile shown: a switch asks again. Not sent; the worker reads its own (FR-22). */
  profile: string | null;
}

type Decision = { row: Suggestion; accepted: boolean };

export interface SuggestedChipsState {
  chips: Chip[];
  /** Take a suggestion; returns it (for the caller to add to the hints), or undefined if unknown. */
  accept(value: string): Suggestion | undefined;
  dismiss(value: string): void;
  /** The decisions so far, as the capture body's `suggestions_feedback`. */
  feedback(): SuggestionFeedback[];
  /** After a send: decisions start over. */
  reset(): void;
}

/**
 * Suggestions for the form's page, asked once per tab, URL and profile
 * (match-only, through the worker). Never blocks: until they arrive, and
 * when the worker refuses or the server cannot be reached, there are none.
 * An answer for a page the form no longer shows is dropped.
 */
export function useSuggestedChips(
  suggest: Pick<SuggestService, 'draft'> | undefined,
  { tabId, url, profile }: SuggestContext,
  onBackends: (b: Backends) => void,
): SuggestedChipsState {
  const [rows, setRows] = useState<Suggestion[]>([]);
  const [decided, setDecided] = useState<ReadonlyMap<string, Decision>>(new Map());
  const report = useRef(onBackends);
  report.current = onBackends;

  useEffect(() => {
    setRows([]);
    setDecided(new Map());
    if (!suggest || tabId === undefined) return;
    let live = true;
    suggest.draft({ tabId }).then(
      (a) => {
        if (!live || !a) return;
        setRows(a.rows);
        report.current(a.backends);
      },
      () => undefined, // unreachable, refused: no chips, capture unaffected
    );
    return () => {
      live = false;
    };
  }, [suggest, tabId, url, profile]);

  const decide = (value: string, accepted: boolean) => {
    const row = rows.find((r) => r.value === value);
    if (row) setDecided((m) => new Map(m).set(value, { row, accepted }));
    return row;
  };

  const chips: Chip[] = rows
    .filter((r) => decided.get(r.value)?.accepted !== false)
    .map((r) => ({ value: r.value, state: decided.get(r.value) ? 'accepted' : 'suggested', isNew: !r.existing }));

  return {
    chips,
    accept: (value) => decide(value, true),
    dismiss: (value) => void decide(value, false),
    feedback: () => feedbackOf(decided),
    reset: useCallback(() => setDecided(new Map()), []),
  };
}

export interface SuggestedChipsProps {
  chips: Chip[];
  onAccept: (value: string) => void;
  onDismiss: (value: string) => void;
}

/**
 * Suggested tags and mentions as chips (TagChips): accept or dismiss in
 * one click each, NEW on a value not in the knowledge base. None: nothing.
 * The form shows MATCH_ONLY_HOSTED beside them, as its own help text.
 */
export function SuggestedChips({ chips, onAccept, onDismiss }: SuggestedChipsProps) {
  return <TagChips chips={chips} label="Suggested" onAccept={onAccept} onDismiss={onDismiss} />;
}
