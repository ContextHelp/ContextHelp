import { PersistedValidationError, persisted, type PersistedEvent, type PersistedState } from '@exo/storage';
import type { StorageAdapter } from '@exo/types';
import { SETTING_FIELDS, checkStoredSetting, type FieldCause, type StoredSettings } from '../models/settings';
import { valueSchema } from '../models/schema';

/**
 * The extension's own database for settings. Only the worker opens it: a
 * content script's `indexedDB` is the page's, and pages read and change
 * settings through the worker's settings service. Settings are never kept
 * in `storage.local` or `storage.sync`, which content scripts can read and
 * write (ADR-092 rule 10).
 */
export const SETTINGS_DATABASE = 'ctxt-settings';

/** The keys the settings were kept under in `storage.local`, removed once. */
export const LEGACY_SETTINGS_KEYS: readonly string[] = SETTING_FIELDS.map((f) => `state:${f}`);

/** How long a field the database did not answer waits before it is read again. */
export const RETRY_MS = 30_000;

/** A read: the value, or which field failed and why. Never a default. */
export type Read<T> = { ok: true; value: T } | { ok: false; field: string; cause: FieldCause };

/** A setting as the worker uses it: reads never throw and never invent a value. */
export interface GuardedStore<T> {
  readonly field: string;
  read(): Promise<Read<T>>;
  /** Checks, writes and repairs the field in place; rejects when the write fails. */
  set(value: T): Promise<void>;
}

export interface GuardedOptions {
  field: string;
  retryMs?: number;
  now?: () => number;
  /** Where a failed read is reported, once per container: field and cause only. */
  log?: (line: string) => void;
}

/**
 * A setting over Exo `persisted` containers. A read waits for hydration,
 * then answers the cached value, or why there is none:
 *
 * - `invalid`: the stored value fails the check. Only a `set()` repairs it.
 * - `unreadable`: the database did not answer. Hydration never re-runs in
 *   Exo, so after `retryMs` (and with no write pending) the container is
 *   disposed and a fresh one opened.
 * - `lost`: the key is absent. Install seeding writes every key, so absent
 *   means the store was dropped (or seeding has not run yet).
 *
 * Swaps and writes run on one chain, so a swap never drops a queued write.
 */
export function guarded<T>(open: (onEvent: (e: PersistedEvent) => void) => PersistedState<T>, opts: GuardedOptions): GuardedStore<T> {
  const { field, retryMs = RETRY_MS, now = Date.now, log = (line: string) => console.warn(line) } = opts;
  let initialHydration = false;
  let written = false;
  let logged = false;
  const onEvent = (e: PersistedEvent) => {
    if (e.type === 'state:hydrated') initialHydration = e.source === 'initial';
  };
  let c = open(onEvent);
  let openedAt = now();
  let chain: Promise<unknown> = Promise.resolve();

  const serial = <R>(fn: () => Promise<R>): Promise<R> => {
    const run = chain.then(fn);
    chain = run.catch(() => undefined);
    return run;
  };

  const fail = (cause: FieldCause): Read<T> => {
    if (!logged) {
      logged = true;
      log(`settings: ${field}: ${cause}`);
    }
    return { ok: false, field, cause };
  };

  /** One look at the current container, after its hydration settled. */
  const look = async (): Promise<Read<T>> => {
    await c.ready.catch(() => undefined);
    let value: T;
    try {
      value = c.get();
    } catch (e) {
      return fail(e instanceof PersistedValidationError ? 'invalid' : 'unreadable');
    }
    // Absent key: hydrated from the initial value, and not written since.
    if ((initialHydration || value === undefined) && !written) return fail('lost');
    return { ok: true, value };
  };

  const classify = async (): Promise<Read<T>> => {
    const r = await look();
    if (r.ok || r.cause !== 'unreadable' || c.pending > 0 || now() - openedAt < retryMs) return r;
    // Exo never hydrates a container twice: open a fresh one.
    c.dispose();
    initialHydration = false;
    written = false;
    logged = false;
    c = open(onEvent);
    openedAt = now();
    return look();
  };

  return {
    field,
    read: () => serial(classify),
    set: (value: T) =>
      serial(async () => {
        await c.set(value);
        written = true;
      }),
  };
}

/** Written once every field holds a seeded or user-set value. */
export interface SettingsMeta {
  seeded: true;
}

export type SettingsStores = { [K in keyof StoredSettings]: GuardedStore<StoredSettings[K]> };

/** The settings and their `meta`, sharing one database. */
export interface SettingsStoreSet {
  stores: SettingsStores;
  meta: GuardedStore<SettingsMeta>;
}

/** The stored-value check for `field`: the same rules and caps as a page's patch. */
export function storedSettingSchema<K extends keyof StoredSettings>(field: K) {
  return valueSchema<StoredSettings[K]>((v) => checkStoredSetting(field, v));
}

const metaSchema = valueSchema<SettingsMeta>(
  (v) => typeof v === 'object' && v !== null && (v as { seeded?: unknown }).seeded === true,
);

export interface SettingsStoreOptions {
  adapter: StorageAdapter;
  retryMs?: number;
  now?: () => number;
}

function store<K extends keyof StoredSettings>(field: K, o: SettingsStoreOptions): GuardedStore<StoredSettings[K]> {
  const schema = storedSettingSchema(field);
  return guarded(
    (onEvent) =>
      // The initial value is never answered: an absent key reads `lost`.
      persisted<StoredSettings[K]>(field, undefined as unknown as StoredSettings[K], { adapter: o.adapter, schema, onEvent }),
    { field, retryMs: o.retryMs, now: o.now },
  );
}

/** Every setting, read through `guarded`, on the settings database. Worker only. */
export function createSettingsStores(o: SettingsStoreOptions): SettingsStoreSet {
  const stores = Object.fromEntries(SETTING_FIELDS.map((f) => [f, store(f, o)])) as unknown as SettingsStores;
  const meta = guarded(
    (onEvent) =>
      persisted<SettingsMeta>('meta', undefined as unknown as SettingsMeta, { adapter: o.adapter, schema: metaSchema, onEvent }),
    { field: 'meta', retryMs: o.retryMs, now: o.now, log: () => undefined },
  );
  return { stores, meta };
}

/** Whether every setting reads `ok`. */
export async function allReadable(stores: SettingsStores): Promise<boolean> {
  for (const f of SETTING_FIELDS) if (!(await stores[f].read()).ok) return false;
  return true;
}

/** Write `meta` when it is absent and every field reads `ok`. Answers whether it is written now. */
export async function stampMeta({ stores, meta }: SettingsStoreSet): Promise<boolean> {
  if ((await meta.read()).ok) return true;
  if (!(await allReadable(stores))) return false;
  await meta.set({ seeded: true });
  return true;
}

/**
 * Install seeding: with `meta` absent, write `defaults` into every field
 * that reads `lost` (a present field, valid or not, is kept), then `meta`
 * once every field reads `ok`. Answers whether `meta` was written now.
 */
export async function seedSettings(set: SettingsStoreSet, defaults: StoredSettings): Promise<boolean> {
  if ((await set.meta.read()).ok) return false;
  for (const f of SETTING_FIELDS) {
    const r = await set.stores[f].read();
    if (!r.ok && r.cause === 'lost') await (set.stores[f] as GuardedStore<unknown>).set(defaults[f]);
  }
  if (!(await allReadable(set.stores))) return false;
  await set.meta.set({ seeded: true });
  return true;
}

interface LocalArea {
  local: { remove(keys: readonly string[]): Promise<void> };
}

declare const browser: { storage?: LocalArea };
declare const chrome: { storage?: LocalArea };

/** The extension storage namespace: `browser` where it exists (Firefox), else `chrome`. */
function extensionStorage(): LocalArea | undefined {
  try {
    const area = browser.storage;
    if (area) return area;
  } catch {
    // No `browser` global (Chrome).
  }
  try {
    return chrome.storage;
  } catch {
    return undefined;
  }
}

/**
 * Before `meta` exists, delete the settings an earlier build kept in
 * `storage.local`. They are not carried over: a content script could have
 * written them. The day counter's key is not among them.
 */
export async function removeLegacySettings(set: SettingsStoreSet, storage = extensionStorage()): Promise<void> {
  if ((await set.meta.read()).ok || !storage) return;
  await storage.local.remove(LEGACY_SETTINGS_KEYS);
}
