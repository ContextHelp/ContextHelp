import { PersistedValidationError, persisted, type PersistedEvent, type PersistedState } from '@exo/storage';
import { PREFERENCE_KEY_PREFIX, ratingPreference } from '@exo/rating/preference';
import type { StorageAdapter } from '@exo/types';
import { SETTING_FIELDS, checkStoredSetting, type FieldCause, type StoredSettings } from '../models/settings';
import { valueSchema } from '../models/schema';
import { STANCE_STYLES, STANCE_STYLE_DEFAULT } from '../ui/stance';

/**
 * The extension's own database for settings. Only the worker opens it: a
 * content script's `indexedDB` is the page's, and pages read and change
 * settings through the worker's settings service. Settings are never kept
 * in `storage.local` or `storage.sync`, which content scripts can read and
 * write (ADR-092 rule 10).
 */
export const SETTINGS_DATABASE = 'ctxt-settings';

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

/** A guarded store whose write can depend on what it holds. */
export interface UpdatableStore<T> extends GuardedStore<T> {
  /** Read, then write `next(read)`, as one step: no other read or write of the field runs between. */
  update(next: (current: Read<T>) => T): Promise<void>;
}

export interface GuardedOptions {
  field: string;
  retryMs?: number;
  now?: () => number;
  /** Where a failed read is reported, once per container: field and cause only. */
  log?: (line: string) => void;
  /** What the store holds, first in the logged line. */
  label?: string;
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
export function guarded<T>(open: (onEvent: (e: PersistedEvent) => void) => PersistedState<T>, opts: GuardedOptions): UpdatableStore<T> {
  const { field, retryMs = RETRY_MS, now = Date.now, log = (line: string) => console.warn(line), label = 'settings' } = opts;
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
      log(`${label}: ${field}: ${cause}`);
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
    update: (next: (current: Read<T>) => T) =>
      serial(async () => {
        await c.set(next(await classify()));
        written = true;
      }),
  };
}

/** Written once every field holds a seeded or user-set value. */
export interface SettingsMeta {
  seeded: true;
}

/**
 * How "Review queued captures after a server change" is stored: on, or off
 * since `offAt` (ms since the epoch). The time is written in the same value
 * as the setting, so the two never disagree: a capture held before `offAt`
 * was held under review.
 */
export type ReviewRecord = { on: true } | { on: false; offAt: number };

/** The review setting: a boolean to pages, with the time it was turned off for the worker. */
export interface ReviewStore extends GuardedStore<boolean> {
  /** The setting and, when off, the time it was turned off: one stored value. */
  readRecord(): Promise<Read<ReviewRecord>>;
}

export type SettingsStores = { [K in Exclude<keyof StoredSettings, 'reviewQueued'>]: GuardedStore<StoredSettings[K]> } & {
  reviewQueued: ReviewStore;
};

/**
 * The stance style as the worker keeps it: the rating control's preference.
 * Reads never fail: a database that does not answer, or a stored style no
 * longer offered, reads as the default (swatch). `set` refuses a style not
 * offered.
 */
export interface StanceStyleStore {
  /** Settles once the stored style has been read (never rejects). */
  readonly ready: Promise<void>;
  get(): string;
  set(style: string): Promise<void>;
}

/** The rating preference's id for the stance style: one per extension. */
export const STANCE_STYLE_ID = 'stance';
/** Where the preference keeps the stance style in the settings database. */
export const STANCE_STYLE_KEY = `${PREFERENCE_KEY_PREFIX}${STANCE_STYLE_ID}`;

/** The settings and their `meta`, sharing one database, and the stance style kept there too. */
export interface SettingsStoreSet {
  stores: SettingsStores;
  meta: GuardedStore<SettingsMeta>;
  stanceStyle: StanceStyleStore;
}

/** The stores under a set's gates: seeding alone reads and writes them. */
interface Ungated {
  stores: SettingsStores;
  meta: GuardedStore<SettingsMeta>;
  /** Settles when the running seeding does; reads and writes wait for it. */
  seeding: Promise<unknown>;
}

const ungated = new WeakMap<SettingsStoreSet, Ungated>();

/** `s`, whose reads and writes first wait for the set's seeding to settle. */
function gated<T>(s: GuardedStore<T>, u: Pick<Ungated, 'seeding'>): GuardedStore<T> {
  return {
    field: s.field,
    read: () => u.seeding.then(() => s.read()),
    set: (value: T) => u.seeding.then(() => s.set(value)),
  };
}

/** Whether `v` is a stored review value: `{ on: true }`, or `{ on: false, offAt }` with a time. */
export function isReviewRecord(v: unknown): v is ReviewRecord {
  if (typeof v !== 'object' || v === null || Array.isArray(v)) return false;
  const r = v as Record<string, unknown>;
  const keys = Object.keys(r).sort().join(',');
  if (r.on === true) return keys === 'on';
  return r.on === false && keys === 'offAt,on' && typeof r.offAt === 'number' && Number.isFinite(r.offAt) && r.offAt >= 0;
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

/**
 * The review setting over one stored `ReviewRecord`. Turning it off writes
 * the time with it; saving off while already off keeps the time it was
 * turned off. Turning it on drops the time in that same write.
 */
function reviewStore(o: SettingsStoreOptions): ReviewStore {
  const { now = Date.now } = o;
  const field = 'reviewQueued';
  const inner = guarded<ReviewRecord>(
    (onEvent) =>
      persisted<ReviewRecord>(field, undefined as unknown as ReviewRecord, {
        adapter: o.adapter,
        schema: valueSchema<ReviewRecord>(isReviewRecord),
        onEvent,
      }),
    { field, retryMs: o.retryMs, now: o.now },
  );
  return {
    field,
    readRecord: () => inner.read(),
    read: async () => {
      const r = await inner.read();
      return r.ok ? { ok: true, value: r.value.on } : r;
    },
    // One step on the field's chain: a set issued meanwhile runs before or after it, never between.
    set: (on: boolean) =>
      on ? inner.set({ on: true }) : inner.update((was) => (was.ok && !was.value.on ? was.value : { on: false, offAt: now() })),
  };
}

/** Every setting, read through `guarded`, on the settings database. Worker only. */
export function createSettingsStores(o: SettingsStoreOptions): SettingsStoreSet {
  const rawStores = Object.fromEntries(
    SETTING_FIELDS.map((f) => [f, f === 'reviewQueued' ? reviewStore(o) : store(f, o)]),
  ) as unknown as SettingsStores;
  const rawMeta = guarded(
    (onEvent) =>
      persisted<SettingsMeta>('meta', undefined as unknown as SettingsMeta, { adapter: o.adapter, schema: metaSchema, onEvent }),
    { field: 'meta', retryMs: o.retryMs, now: o.now, log: () => undefined },
  );
  // The settings database, never the storage.sync default: content scripts
  // can read and write storage.sync. Not seeded: absent reads as the default.
  const stanceStyle = ratingPreference({
    id: STANCE_STYLE_ID,
    appearances: STANCE_STYLES,
    default: STANCE_STYLE_DEFAULT,
    adapter: o.adapter,
  });
  // A read while install seeding writes would answer `lost` for a field
  // not written yet, and a page would show it as failed: every read and
  // write of the set waits for a running seeding.
  const u: Ungated = { stores: rawStores, meta: rawMeta, seeding: Promise.resolve() };
  const stores = Object.fromEntries(
    SETTING_FIELDS.map((f) => [f, gated(rawStores[f] as GuardedStore<unknown>, u)]),
  ) as unknown as SettingsStores;
  stores.reviewQueued = {
    ...(stores.reviewQueued as GuardedStore<boolean>),
    readRecord: () => u.seeding.then(() => rawStores.reviewQueued.readRecord()),
  };
  const set: SettingsStoreSet = { stores, meta: gated(rawMeta, u), stanceStyle };
  ungated.set(set, u);
  return set;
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
 * Until it settles, every read and write of `set` waits for it.
 */
export function seedSettings(set: SettingsStoreSet, defaults: StoredSettings): Promise<boolean> {
  const u = ungated.get(set);
  if (!u) return Promise.reject(new Error('settings: seeding: not a settings store set'));
  const run = u.seeding.then(() => seed(u, defaults));
  u.seeding = run.catch(() => undefined);
  return run;
}

async function seed({ stores, meta }: Ungated, defaults: StoredSettings): Promise<boolean> {
  if ((await meta.read()).ok) return false;
  for (const f of SETTING_FIELDS) {
    const r = await stores[f].read();
    if (!r.ok && r.cause === 'lost') await (stores[f] as GuardedStore<unknown>).set(defaults[f]);
  }
  if (!(await allReadable(stores))) return false;
  await meta.set({ seeded: true });
  return true;
}
