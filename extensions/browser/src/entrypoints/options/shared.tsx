import { useEffect, useRef, useState } from 'react';
import { UNAVAILABLE_TEXT, type FieldCause, type SettingsFieldsPatch, type StoredSettings } from '../../models/settings';
import { FieldError } from '../../ui/composites/Field';
import { Alert } from '../../ui/primitives/alert';
import { Button } from '../../ui/primitives/button';
import type { SettingsView } from '../../worker/settings';

/** Field names as the pages label them, for validation messages. */
export const LABELS: Record<keyof SettingsFieldsPatch, string> = {
  instanceName: 'Instance name',
  serverUrl: 'Server URL',
  token: 'API token',
  defaultProfile: 'Profile',
  defaultPipeline: 'Pipeline',
  domainAllow: 'Only capture on these domains',
  domainDeny: 'Never capture on these domains',
  lookupsEnabled: 'Look up the page you are on',
  redactPreset: 'Redact secret-shaped text before sending',
  redactCustom: 'Also redact this exact text',
  defaultHighlightStance: 'Default stance for highlights',
  defaultStance: 'Default stance for page and element captures',
  openIn: 'Open ctxt in',
  stanceStyle: 'Stance style',
  reviewQueued: 'Review queued captures after a server change',
};

export type FieldName = keyof StoredSettings;
/** A field a page can mark invalid: its id is its name. */
export type FieldKey = keyof SettingsFieldsPatch;
export type FieldErrors = Partial<Record<FieldKey, string>>;
export type Message = { kind: 'ok' | 'error'; text: string } | null;

/** A check's reason as a sentence: capital first, full stop last. */
export const reasonText = (reason: string) => `${reason.charAt(0).toUpperCase()}${reason.slice(1)}`.replace(/\.?$/, '.');

/** An error's text as a sentence. */
export const sentence = (err: unknown) => `${(err as Error).message}`.replace(/\.?$/, '.');

/** The fixed message for a setting the worker could not read. */
export function unreadableText(f: FieldName): string {
  switch (f) {
    case 'domainAllow':
    case 'domainDeny':
      return UNAVAILABLE_TEXT.domainLists;
    case 'serverUrl':
      return UNAVAILABLE_TEXT.serverUrl;
    case 'redactPreset':
    case 'redactCustom':
      return UNAVAILABLE_TEXT.redaction;
    case 'defaultProfile':
      return UNAVAILABLE_TEXT.defaultProfile;
    case 'defaultPipeline':
      return UNAVAILABLE_TEXT.defaultPipeline;
    default:
      return 'This setting could not be read.';
  }
}

/** The value of a field the worker read, else `fallback`. */
export const valueOf = <K extends FieldName>(view: SettingsView, f: K, fallback: StoredSettings[K]): StoredSettings[K] => {
  const v = view[f];
  return v.status === 'ok' ? (v.value as StoredSettings[K]) : fallback;
};

/** Settings the worker could not read, each with why. */
export function failedIn(view: SettingsView, fields: readonly FieldName[]): Partial<Record<FieldName, FieldCause>> {
  const out: Partial<Record<FieldName, FieldCause>> = {};
  for (const f of fields) {
    const v = view[f];
    if (v.status !== 'ok') out[f] = v.status;
  }
  return out;
}

/**
 * What a page needs to show and mark its fields: which settings failed to
 * read and which of those the user chose to enter again, the fields marked
 * invalid, and the helpers that render each. Focus moves only after the
 * render that marks (or enables) the field, so a screen reader reads the
 * field with its message.
 */
export function useFieldState(view: SettingsView, fields: readonly FieldName[], order: readonly FieldKey[]) {
  const failed = failedIn(view, fields);
  const [entered, setEntered] = useState<ReadonlySet<FieldName>>(new Set());
  const [errors, setErrorsState] = useState<FieldErrors>({});
  // Whether the marks came from a save (counted in the save bar) or a test.
  const [fromSave, setFromSave] = useState(false);
  const focusNext = useRef<string | null>(null);
  useEffect(() => {
    if (focusNext.current === null) return;
    document.getElementById(focusNext.current)?.focus();
    focusNext.current = null;
  });

  /** A setting the page may show and send: read by the worker, or entered again. */
  const live = (f: FieldName) => failed[f] === undefined || entered.has(f);
  /** Enter a failed setting again; focus goes to its field once it is enabled. */
  const enter = (f: FieldName) => {
    focusNext.current = f;
    setEntered((prev) => new Set(prev).add(f));
  };
  /** Focus `id` after the next render. */
  const focusAfter = (id: string) => {
    focusNext.current = id;
  };
  const setErrors = (next: FieldErrors) => {
    setErrorsState(next);
    setFromSave(false);
  };
  /** Mark `next` invalid, replacing every mark, and focus the first; `save`: a save found them. */
  function markInvalid(next: FieldErrors, { save = false } = {}) {
    setErrorsState(next);
    setFromSave(save);
    focusNext.current = order.find((f) => next[f] !== undefined) ?? null;
  }
  /** An edited field is no longer marked. */
  const edited = (f: FieldKey) => setErrorsState((prev) => (prev[f] === undefined ? prev : { ...prev, [f]: undefined }));
  /**
   * aria-invalid, and what the field is described by: its message while
   * marked, then its help (`help`, an id) if it has one.
   */
  const invalid = (f: FieldKey, help?: string) => {
    const ids = [errors[f] === undefined ? null : `${f}-error`, help ?? null].filter((x): x is string => x !== null);
    return {
      ...(errors[f] === undefined ? {} : { 'aria-invalid': true as const }),
      ...(ids.length ? { 'aria-describedby': ids.join(' ') } : {}),
    };
  };
  const fieldError = (f: FieldKey) => (errors[f] === undefined ? null : <FieldError id={`${f}-error`}>{errors[f]}</FieldError>);
  /** The note under a setting the worker could not read (there from the start: a note, not an alert), and the way to enter it again. */
  const unreadable = (f: FieldName, label: string) =>
    live(f) ? null : (
      <>
        <Alert variant="destructive" role="note">
          {unreadableText(f)}
        </Alert>
        <div className="flex flex-wrap gap-2">
          <Button type="button" variant="outline" size="sm" aria-label={`Enter a new value: ${label}`} onClick={() => enter(f)}>
            Enter a new value
          </Button>
        </div>
      </>
    );
  const errorCount = fromSave ? Object.values(errors).filter((e) => e !== undefined).length : 0;
  /** A failed setting entered again is a change to save, even left empty. */
  const anyEntered = entered.size > 0;
  /** After a save or Cancel: nothing entered again, nothing marked. */
  const clear = () => {
    setEntered(new Set());
    setErrors({});
  };

  return { failed, live, enter, anyEntered, focusAfter, markInvalid, edited, invalid, fieldError, unreadable, errorCount, setErrors, clear };
}
