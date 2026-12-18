import { useCallback, useState, useSyncExternalStore } from 'react';
import type { Stance } from '../models/captures';
import type { ExtractKind, PickedElement } from '../services/contracts';

/** An Element tab pick, held until it is sent, removed or cleared, with the tab it was picked in (its place in a round's list is not kept). */
export type StagedElement = Omit<PickedElement, 'stagedIndex'> & { tabId: number };

/**
 * The capture form's draft. Held outside the form so opening a related
 * object in the side panel and coming back keeps it: the panel
 * remounts its start view per route.
 */
export interface FormDraft {
  /** The kind tab shown: Page, Selection or Element. */
  kind: ExtractKind;
  /** Stance picked per kind; a kind not in it starts at its default. */
  pickedStance: Partial<Record<ExtractKind, Stance | null>>;
  hint: string;
  note: string;
  /** The Element tab's staged elements, in the order picked; one capture holds them all. */
  elements: StagedElement[];
}

export const EMPTY_DRAFT: Readonly<FormDraft> = Object.freeze({
  kind: 'page',
  pickedStance: {},
  hint: '',
  note: '',
  elements: [],
});

export interface FormDraftStore {
  get(): FormDraft;
  update(patch: Partial<FormDraft>): void;
  subscribe(listener: () => void): () => void;
}

/** A draft store for one panel page, in memory: closing the panel drops it. */
export function createFormDraft(initial: FormDraft = EMPTY_DRAFT): FormDraftStore {
  let draft = initial;
  const listeners = new Set<() => void>();
  return {
    get: () => draft,
    update(patch) {
      draft = { ...draft, ...patch };
      listeners.forEach((l) => l());
    },
    subscribe(l) {
      listeners.add(l);
      return () => listeners.delete(l);
    },
  };
}

/** The draft in `store` (a store of the form's own when none is given) and its updater. */
export function useFormDraft(store?: FormDraftStore): [FormDraft, (patch: Partial<FormDraft>) => void] {
  const [own] = useState(createFormDraft);
  const s = store ?? own;
  const draft = useSyncExternalStore(s.subscribe, s.get, s.get);
  const update = useCallback((patch: Partial<FormDraft>) => s.update(patch), [s]);
  return [draft, update];
}
