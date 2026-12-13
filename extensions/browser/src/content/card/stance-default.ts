import { createChromeStorageAdapter, persisted } from '@exo/storage';
import { isStanceValue, type Stance } from '../../models/captures';
import { HIGHLIGHT_STANCE_KEY, SETTINGS_DEFAULTS } from '../../models/settings';

type Persisted = ReturnType<typeof persisted<Stance | null>>;
let store: Persisted | undefined;

/**
 * The stance a new highlight starts with, as set in options, read from the
 * local storage area when the card opens; it follows a change made in
 * options. The only setting the content script reads, read-only; the
 * worker's settings service stays closed to content scripts.
 */
export async function highlightStanceDefault(): Promise<Stance | null> {
  store ??= persisted<Stance | null>(HIGHLIGHT_STANCE_KEY, SETTINGS_DEFAULTS.defaultHighlightStance, {
    adapter: createChromeStorageAdapter('local'),
  });
  await store.ready;
  const v: unknown = store.get();
  return v === null || isStanceValue(v) ? v : SETTINGS_DEFAULTS.defaultHighlightStance;
}
