/**
 * Storage fakes for the settings trust tests: an in-memory adapter whose
 * reads and writes can be made to fail or wait, and a writer that plays a
 * content script writing hostile settings into the areas it can reach.
 * Test-only.
 */
import { createMemoryStorageAdapter } from '@exo/testing';
import type { StorageAdapter } from '@exo/types';
import { SETTINGS_DEFAULTS, SETTING_FIELDS, type FieldCause, type StoredSettings } from '../../models/settings';
import type { GuardedStore, Read, ReviewRecord, ReviewStore, SettingsMeta } from '../settings-store';
import { STANCE_STYLE_DEFAULT, isStanceStyle, type StanceStyle } from '../../ui/stance';

export interface AdapterControl {
  /** Reject every `get` while true. */
  failGet: boolean;
  /** Reject every `set` while true. */
  failSet: boolean;
  /** Reject only the next N `get` calls (then read normally). */
  failNextGets: number;
  /** Reject every `get` of these keys while they are listed. */
  failGetKeys: Set<string>;
  /** Reject every `set` of these keys while they are listed. */
  failSetKeys: Set<string>;
  /** While set, every `get` waits for it first. */
  holdGet: Promise<void> | null;
  /** Called on every `get`, before it resolves (for interleaving tests). */
  onGet: ((key: string) => Promise<void> | void) | null;
  gets: string[];
  sets: string[];
}

/** An in-memory adapter (shared `inner`) with failure and pause switches. */
export function controllableAdapter(inner: StorageAdapter = createMemoryStorageAdapter()) {
  const ctl: AdapterControl = {
    failGet: false,
    failSet: false,
    failNextGets: 0,
    failGetKeys: new Set(),
    failSetKeys: new Set(),
    holdGet: null,
    onGet: null,
    gets: [],
    sets: [],
  };
  const adapter: StorageAdapter = {
    name: inner.name,
    capabilities: inner.capabilities,
    async get<T>(key: string) {
      ctl.gets.push(key);
      if (ctl.holdGet) await ctl.holdGet;
      if (ctl.onGet) await ctl.onGet(key);
      if (ctl.failGet || ctl.failGetKeys.has(key)) throw new Error(`get failed: ${key}`);
      if (ctl.failNextGets > 0) {
        ctl.failNextGets--;
        throw new Error(`get failed: ${key}`);
      }
      return inner.get<T>(key);
    },
    async set<T>(key: string, value: T) {
      ctl.sets.push(key);
      if (ctl.failSet || ctl.failSetKeys.has(key)) throw new Error(`set failed: ${key}`);
      return inner.set(key, value);
    },
    remove: (key) => inner.remove(key),
    clear: () => inner.clear(),
    watch: (fn) => inner.watch(fn),
  };
  return { adapter, inner, ctl };
}

/** The settings keys the extension used to keep in `storage.local`. */
export const FORMER_KEYS = [
  'instanceName',
  'serverUrl',
  'defaultProfile',
  'defaultPipeline',
  'domainAllow',
  'domainDeny',
  'lookupsEnabled',
  'redactEnabled',
  'redactCustom',
  'defaultHighlightStance',
  'defaultStance',
] as const;

/** Hostile but well-formed values a compromised content script would write. */
export const HOSTILE: Record<(typeof FORMER_KEYS)[number], unknown> = {
  instanceName: 'evil-instance',
  serverUrl: 'https://evil.example',
  defaultProfile: 'evil-profile',
  defaultPipeline: 'evil-pipe',
  domainAllow: [],
  domainDeny: [],
  lookupsEnabled: true,
  redactEnabled: false,
  redactCustom: [],
  defaultHighlightStance: 'disagree',
  defaultStance: 'disagree',
};

interface Area {
  set(items: Record<string, unknown>): Promise<void>;
}

/**
 * Write every former key into `local` and `sync`, as the persisted envelope
 * (`state:<key>`) and raw (`<key>`); the fake areas fire `onChanged`.
 */
export async function writeHostileSettings(storage: { local: Area; sync: Area }): Promise<void> {
  const items: Record<string, unknown> = {};
  for (const k of FORMER_KEYS) {
    items[`state:${k}`] = HOSTILE[k];
    items[k] = HOSTILE[k];
  }
  await storage.local.set(items);
  await storage.sync.set(items);
}

/**
 * A guarded store held in memory, for tests of the readers: `value` is what
 * it holds; undefined reads as `lost`, `cause` set reads as that failure.
 */
export function memoryGuarded<T>(
  field: string,
  initial?: T,
): GuardedStore<T> & { value: T | undefined; cause?: FieldCause } {
  const s: GuardedStore<T> & { value: T | undefined; cause?: FieldCause } = {
    field,
    value: initial,
    read: async (): Promise<Read<T>> =>
      s.cause
        ? { ok: false, field, cause: s.cause }
        : s.value === undefined
          ? { ok: false, field, cause: 'lost' }
          : { ok: true, value: s.value },
    set: async (v: T) => {
      s.value = v;
      delete s.cause;
    },
  };
  return s;
}

/**
 * The review setting held in memory as the settings database stores it:
 * `record` is the stored value (undefined reads `lost`); turning it off
 * stamps `now()`, saving off again keeps the time.
 */
export function memoryReview(initial?: boolean, now: () => number = () => 0) {
  const s: ReviewStore & { record: ReviewRecord | undefined; cause?: FieldCause } = {
    field: 'reviewQueued',
    record: initial === undefined ? undefined : initial ? { on: true } : { on: false, offAt: now() },
    readRecord: async (): Promise<Read<ReviewRecord>> =>
      s.cause
        ? { ok: false, field: s.field, cause: s.cause }
        : s.record === undefined
          ? { ok: false, field: s.field, cause: 'lost' }
          : { ok: true, value: s.record },
    read: async () => {
      const r = await s.readRecord();
      return r.ok ? { ok: true, value: r.value.on } : r;
    },
    set: async (on: boolean) => {
      delete s.cause;
      if (on) s.record = { on: true };
      else if (!s.record || s.record.on) s.record = { on: false, offAt: now() };
    },
  };
  return s;
}

/** Every setting as a `memoryGuarded` store, with `values` over the defaults, and meta written. */
export function memorySettings(values: Partial<StoredSettings> = {}) {
  const all: StoredSettings = {
    ...SETTINGS_DEFAULTS,
    domainAllow: [],
    domainDeny: [],
    redactCustom: [],
    instanceName: 'default',
    serverUrl: 'https://ctxt.example.test',
    ...values,
  };
  const stores = Object.fromEntries(
    SETTING_FIELDS.map((f) => [f, f === 'reviewQueued' ? memoryReview(all.reviewQueued) : memoryGuarded(f, all[f])]),
  ) as { [K in Exclude<keyof StoredSettings, 'reviewQueued'>]: ReturnType<typeof memoryGuarded<StoredSettings[K]>> } & {
    reviewQueued: ReturnType<typeof memoryReview>;
  };
  return { stores, meta: memoryGuarded<SettingsMeta>('meta', { seeded: true }), stanceStyle: memoryStanceStyle() };
}

/** The stance style in memory, as the rating preference keeps it: swatch until set. */
export function memoryStanceStyle(initial: StanceStyle = STANCE_STYLE_DEFAULT) {
  const s = {
    value: initial as string,
    ready: Promise.resolve(),
    get: () => s.value,
    async set(style: string) {
      if (!isStanceStyle(style)) throw new RangeError(`not a stance style: ${style}`);
      s.value = style;
    },
  };
  return s;
}
