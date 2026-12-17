import { useCallback, useState, useSyncExternalStore } from 'react';
import type { CaptureKind, Stance } from '../models/captures';
import type { PickedElement } from '../services/contracts';

/** The Element tab's pick, held until it is sent or cleared, with the tab it was picked in. */
export type StagedElement = PickedElement & { tabId: number };

/**
 * The capture form's draft. Held outside the form so opening a related
 * object in the side panel and coming back keeps it: the panel
 * remounts its start view per route.
 */
export interface FormDraft {
  kind: CaptureKind;
  /** Stance picked per kind; a kind not in it starts at its default. */
  pickedStance: Partial<Record<CaptureKind, Stance | null>>;
  hint: string;
  note: string;
  /** The Note tab's text. */
  text: string;
  /** "Add to it": the seen-before object the next capture becomes part of; null: a new capture. */
  attachTo: string | null;
  /** The Element tab's picked element; null: none picked. A pick again replaces it. */
  element: StagedElement | null;
}

export const EMPTY_DRAFT: Readonly<FormDraft> = Object.freeze({
  kind: 'page',
  pickedStance: {},
  hint: '',
  note: '',
  text: '',
  attachTo: null,
  element: null,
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
