/** @jest-environment node */
/**
 * The worker-only settings store: per-field containers in the extension's
 * own IndexedDB (an in-memory adapter here), read through `guarded()`, which
 * never answers a default for a field it could not read. Install seeding,
 * and the stored-value caps.
 */
import { createMemoryStorageAdapter } from '@exo/testing';
import { persisted } from '@exo/storage';
import type { StorageAdapter } from '@exo/types';
import { SETTINGS_DEFAULTS, SETTING_FIELDS, type StoredSettings } from '../models/settings';
import {
  SETTINGS_DATABASE,
  LEGACY_REDACT_KEY,
  STANCE_STYLE_KEY,
  allReadable,
  createSettingsStores,
  guarded,
  migrateSettings,
  seedSettings,
  storedSettingSchema,
} from './settings-store';
import { controllableAdapter } from './testing/storage';

const DEFAULTS: StoredSettings = {
  ...SETTINGS_DEFAULTS,
  domainAllow: [],
  domainDeny: [],
  redactCustom: [],
  instanceName: 'default',
  serverUrl: 'https://ctxt.example.test',
};

/** A sentinel only a hostile stored value carries. */
const SENTINEL = 'SENTINEL-redact-7f3a';

function textSchema() {
  return storedSettingSchema('defaultProfile');
}

describe('guarded()', () => {
  let warn: jest.SpyInstance;
  beforeEach(() => {
    warn = jest.spyOn(console, 'warn').mockImplementation(() => undefined);
  });
  afterEach(() => warn.mockRestore());

  it('a: invalid -> a set() repairs it in the same worker life, while ready stays rejected', async () => {
    const adapter = createMemoryStorageAdapter();
    await adapter.set('state:defaultProfile', 42);
    let container: ReturnType<typeof persisted<string>> | undefined;
    const g = guarded((onEvent) => (container = persisted('defaultProfile', '', { adapter, schema: textSchema(), onEvent })),
      { field: 'defaultProfile' },
    );
    expect(await g.read()).toEqual({ ok: false, field: 'defaultProfile', cause: 'invalid' });
    await g.set('acme');
    expect(await g.read()).toEqual({ ok: true, value: 'acme' });
    await expect(container!.ready).rejects.toBeDefined();
  });

  it('b: unreadable and the write fails too -> stays unreadable', async () => {
    const { adapter, ctl } = controllableAdapter();
    ctl.failGet = true;
    ctl.failSet = true;
    const g = guarded((onEvent) => persisted('serverUrl', '', { adapter, schema: storedSettingSchema('serverUrl'), onEvent }), {
      field: 'serverUrl',
    });
    expect(await g.read()).toEqual({ ok: false, field: 'serverUrl', cause: 'unreadable' });
    await expect(g.set('https://a.example')).rejects.toThrow();
    expect(await g.read()).toEqual({ ok: false, field: 'serverUrl', cause: 'unreadable' });
  });

  it('c: transient unreadable recovers through a fresh container after retryMs, disposing the old one', async () => {
    const inner = createMemoryStorageAdapter();
    await inner.set('state:serverUrl', 'https://a.example');
    const { adapter, ctl } = controllableAdapter(inner);
    ctl.failNextGets = 1;
    let t = 1_000;
    const opened: Array<{ dispose: jest.Mock; pending: number }> = [];
    const g = guarded((onEvent) => {
        const c = persisted('serverUrl', '', { adapter, schema: storedSettingSchema('serverUrl'), onEvent });
        const dispose = jest.fn(() => c.dispose());
        const wrapped = Object.assign(Object.create(c) as typeof c, { dispose });
        opened.push(wrapped as unknown as { dispose: jest.Mock; pending: number });
        return wrapped;
      },
      { field: 'serverUrl', retryMs: 30_000, now: () => t },
    );
    expect(await g.read()).toEqual({ ok: false, field: 'serverUrl', cause: 'unreadable' });
    t += 10_000;
    expect(await g.read()).toMatchObject({ ok: false, cause: 'unreadable' });
    expect(opened).toHaveLength(1);
    t += 30_000;
    expect(await g.read()).toEqual({ ok: true, value: 'https://a.example' });
    expect(opened).toHaveLength(2);
    expect(opened[0].dispose).toHaveBeenCalledTimes(1);
  });

  it('c: no swap while a write is pending on the old container', async () => {
    const { adapter, ctl } = controllableAdapter();
    ctl.failGet = true;
    let t = 0;
    let opens = 0;
    let pendingWrites = 0;
    const g = guarded((onEvent) => {
        opens++;
        const c = persisted('serverUrl', '', { adapter, schema: storedSettingSchema('serverUrl'), onEvent });
        const view = Object.create(c) as typeof c;
        Object.defineProperty(view, 'pending', { get: () => pendingWrites });
        return view;
      },
      { field: 'serverUrl', retryMs: 1, now: () => t },
    );
    expect(await g.read()).toMatchObject({ ok: false, cause: 'unreadable' });
    pendingWrites = 1;
    t += 100;
    ctl.failGet = false;
    expect(await g.read()).toMatchObject({ ok: false, cause: 'unreadable' });
    expect(opens).toBe(1);
    pendingWrites = 0;
    t += 100;
    expect(await g.read()).toMatchObject({ ok: false, cause: 'lost' });
    expect(opens).toBe(2);
  });

  it('d: invalid is never re-hydrated', async () => {
    const adapter = createMemoryStorageAdapter();
    await adapter.set('state:defaultProfile', 42);
    let t = 0;
    let opens = 0;
    const g = guarded((onEvent) => {
        opens++;
        return persisted('defaultProfile', '', { adapter, schema: textSchema(), onEvent });
      },
      { field: 'defaultProfile', retryMs: 1, now: () => t },
    );
    for (let i = 0; i < 3; i++) {
      t += 1_000;
      expect(await g.read()).toMatchObject({ ok: false, cause: 'invalid' });
    }
    expect(opens).toBe(1);
  });

  it('e: an absent key reads lost; after set() ok', async () => {
    const adapter = createMemoryStorageAdapter();
    const g = guarded((onEvent) => persisted('defaultProfile', '', { adapter, schema: textSchema(), onEvent }), {
      field: 'defaultProfile',
    });
    expect(await g.read()).toEqual({ ok: false, field: 'defaultProfile', cause: 'lost' });
    await g.set('');
    expect(await g.read()).toEqual({ ok: true, value: '' });
  });

  it('f: logs field and cause only, once per container, never the stored value or the error', async () => {
    const adapter = createMemoryStorageAdapter();
    await adapter.set('state:redactCustom', [SENTINEL, 7]);
    const g = guarded((onEvent) => persisted('redactCustom', [], { adapter, schema: storedSettingSchema('redactCustom'), onEvent }), {
      field: 'redactCustom',
    });
    await g.read();
    await g.read();
    expect(warn).toHaveBeenCalledTimes(1);
    for (const args of warn.mock.calls) {
      for (const a of args) {
        expect(a).not.toBeInstanceOf(Error);
        expect(typeof a).toBe('string');
        expect(String(a)).not.toContain(SENTINEL);
        expect(String(a)).not.toMatch(/invalid \w|issue|path/i);
      }
      expect(args.join(' ')).toContain('redactCustom');
      expect(args.join(' ')).toContain('invalid');
    }
  });
});

describe('createSettingsStores', () => {
  it('names its database ctxt-settings', () => {
    expect(SETTINGS_DATABASE).toBe('ctxt-settings');
  });

  it('holds the 12 settings, each reading lost on a new database', async () => {
    const { stores } = createSettingsStores({ adapter: createMemoryStorageAdapter() });
    expect(Object.keys(stores).sort()).toEqual(Object.keys(DEFAULTS).sort());
    for (const s of Object.values(stores)) expect(await s.read()).toMatchObject({ ok: false, cause: 'lost' });
  });

  it('3: values saved survive a fresh worker on the same database', async () => {
    const adapter = createMemoryStorageAdapter();
    const first = createSettingsStores({ adapter });
    await first.stores.serverUrl.set('https://a.example');
    await first.stores.domainDeny.set(['bad.example']);
    const second = createSettingsStores({ adapter });
    expect(await second.stores.serverUrl.read()).toEqual({ ok: true, value: 'https://a.example' });
    expect(await second.stores.domainDeny.read()).toEqual({ ok: true, value: ['bad.example'] });
  });
});

describe('stance style', () => {
  it('starts as face on a new database and writes nothing until one is picked', async () => {
    const { adapter, ctl } = controllableAdapter();
    const { stanceStyle } = createSettingsStores({ adapter });
    await stanceStyle.ready;
    expect(stanceStyle.get()).toBe('face');
    expect(ctl.sets).toEqual([]);
  });

  it('is kept in the settings database, under the rating preference key', async () => {
    const adapter = createMemoryStorageAdapter();
    const { stanceStyle } = createSettingsStores({ adapter });
    await stanceStyle.set('emoji');
    expect(STANCE_STYLE_KEY).toBe('exo.rating.appearance.stance');
    expect(await adapter.get(`state:${STANCE_STYLE_KEY}`)).toBe('emoji');
  });

  it('a picked style survives a fresh worker on the same database (reload, restart)', async () => {
    const adapter = createMemoryStorageAdapter();
    // Swatch: a choice stored before face became the default stays as stored.
    await createSettingsStores({ adapter }).stanceStyle.set('swatch');
    const second = createSettingsStores({ adapter }).stanceStyle;
    await second.ready;
    expect(second.get()).toBe('swatch');
  });

  it.each(['sparkles', 42, null, { appearance: 'emoji' }])('a stored %p reads as face', async (raw) => {
    const adapter = createMemoryStorageAdapter();
    await adapter.set(`state:${STANCE_STYLE_KEY}`, raw);
    const { stanceStyle } = createSettingsStores({ adapter });
    await stanceStyle.ready;
    expect(stanceStyle.get()).toBe('face');
  });

  it('refuses a style it does not offer, writing nothing', async () => {
    const { adapter, ctl } = controllableAdapter();
    const { stanceStyle } = createSettingsStores({ adapter });
    await expect(stanceStyle.set('sparkles')).rejects.toThrow();
    expect(ctl.sets).toEqual([]);
  });
});

describe('9: install seeding', () => {
  it('writes every lost field and then meta', async () => {
    const adapter = createMemoryStorageAdapter();
    const set = createSettingsStores({ adapter });
    expect(await seedSettings(set, DEFAULTS)).toBe(true);
    for (const [k, s] of Object.entries(set.stores)) {
      expect(await s.read()).toEqual({ ok: true, value: DEFAULTS[k as keyof StoredSettings] });
    }
    expect(await set.meta.read()).toMatchObject({ ok: true });
  });

  it('with meta present writes nothing', async () => {
    const { adapter, ctl } = controllableAdapter();
    const set = createSettingsStores({ adapter });
    await set.meta.set({ seeded: true });
    ctl.sets.length = 0;
    expect(await seedSettings(createSettingsStores({ adapter }), DEFAULTS)).toBe(false);
    expect(ctl.sets).toEqual([]);
  });

  it('keeps a valid key already present', async () => {
    const adapter = createMemoryStorageAdapter();
    await createSettingsStores({ adapter }).stores.serverUrl.set('https://kept.example');
    const set = createSettingsStores({ adapter });
    await seedSettings(set, DEFAULTS);
    expect(await set.stores.serverUrl.read()).toEqual({ ok: true, value: 'https://kept.example' });
  });

  it('a read or write while seeding runs waits for it: never lost, never overwritten', async () => {
    const adapter = createMemoryStorageAdapter();
    const set = createSettingsStores({ adapter });
    const seeding = seedSettings(set, DEFAULTS);
    const reads = Object.values(set.stores).map((s) => s.read());
    const meta = set.meta.read();
    const written = set.stores.defaultProfile.set('picked');
    expect(await seeding).toBe(true);
    for (const r of await Promise.all(reads)) expect(r).toMatchObject({ ok: true });
    expect(await meta).toMatchObject({ ok: true });
    await written;
    expect(await set.stores.defaultProfile.read()).toEqual({ ok: true, value: 'picked' });
  });

  it('a failed seeding still lets reads through', async () => {
    const { adapter, ctl } = controllableAdapter();
    const set = createSettingsStores({ adapter });
    ctl.failSet = true;
    await expect(seedSettings(set, DEFAULTS)).rejects.toThrow();
    ctl.failSet = false;
    expect(await set.stores.serverUrl.read()).toMatchObject({ ok: false });
  });

  it('leaves an invalid key invalid and does not write meta', async () => {
    const adapter = createMemoryStorageAdapter();
    await adapter.set('state:domainDeny', 'not a list');
    const set = createSettingsStores({ adapter });
    expect(await seedSettings(set, DEFAULTS)).toBe(false);
    expect(await set.stores.domainDeny.read()).toMatchObject({ ok: false, cause: 'invalid' });
    expect(await set.meta.read()).toMatchObject({ ok: false, cause: 'lost' });
    expect(await set.stores.serverUrl.read()).toEqual({ ok: true, value: DEFAULTS.serverUrl });
  });
});

describe('10: stored-value caps', () => {
  const valid = (field: keyof StoredSettings, v: unknown) =>
    !('issues' in (storedSettingSchema(field)['~standard'].validate(v) as object) &&
      (storedSettingSchema(field)['~standard'].validate(v) as { issues?: unknown }).issues);

  it.each<[keyof StoredSettings, unknown, boolean]>([
    ['serverUrl', 'https://a.example', true],
    ['serverUrl', `https://a.example/${'x'.repeat(2048)}`, false],
    ['serverUrl', 'http://evil.example', false],
    ['instanceName', 'work', true],
    ['instanceName', '', false],
    ['instanceName', 'x'.repeat(65), false],
    ['instanceName', 'a\u0007b', false],
    ['defaultProfile', '', true],
    ['defaultProfile', 'x'.repeat(129), false],
    ['defaultPipeline', 'a\nb', false],
    ['domainAllow', Array.from({ length: 500 }, (_, i) => `d${i}.example`), true],
    ['domainAllow', Array.from({ length: 501 }, (_, i) => `d${i}.example`), false],
    ['domainDeny', [`${'a'.repeat(250)}.example`], false],
    ['domainDeny', ['not a domain'], false],
    ['redactCustom', Array.from({ length: 101 }, (_, i) => `t${i}`), false],
    ['redactCustom', ['x'.repeat(257)], false],
    ['redactCustom', [''], false],
    ['redactCustom', Array.from({ length: 70 }, () => 'y'.repeat(250)), false],
    ['lookupsEnabled', 'yes', false],
    ['redactPreset', 'strict', true],
    ['redactPreset', true, false],
    ['redactPreset', 'on', false],
    ['reviewQueued', false, true],
    ['reviewQueued', 'no', false],
    ['defaultStance', null, true],
    ['defaultStance', 'maybe', false],
    ['defaultHighlightStance', 'agree', true],
  ])('%s %#', (field, v, ok) => {
    expect(valid(field, v)).toBe(ok);
  });
});


describe('11: settings an update brings', () => {
  /** A database an earlier build wrote: every field it knew, its redaction switch, and meta. */
  async function earlierBuild(adapter: StorageAdapter, redactEnabled?: unknown) {
    for (const f of SETTING_FIELDS) {
      if (f === 'redactPreset' || f === 'reviewQueued') continue;
      await adapter.set(`state:${f}`, f === 'redactCustom' ? ['ACME-7', 'Project Nightjar'] : DEFAULTS[f]);
    }
    if (redactEnabled !== undefined) await adapter.set(LEGACY_REDACT_KEY, redactEnabled);
    await adapter.set('state:meta', { seeded: true });
  }

  it.each<[string, unknown]>([
    ['on', true],
    ['off', false],
    ['absent', undefined],
    ['not on or off', 'yes'],
  ])('the redaction switch %s: the Default preset, never Off', async (_, legacy) => {
    const adapter = createMemoryStorageAdapter();
    await earlierBuild(adapter, legacy);
    const set = createSettingsStores({ adapter });
    expect(await migrateSettings(set, adapter)).toEqual(['redactPreset', 'reviewQueued']);
    expect(await set.stores.redactPreset.read()).toEqual({ ok: true, value: 'default' });
    expect(await adapter.get(LEGACY_REDACT_KEY)).toBeUndefined();
  });

  it('the redaction switch unreadable: the Default preset, never Off', async () => {
    const { adapter, ctl } = controllableAdapter();
    await earlierBuild(adapter, false);
    ctl.failGetKeys.add(LEGACY_REDACT_KEY);
    const set = createSettingsStores({ adapter });
    expect(await migrateSettings(set, adapter)).toEqual(['redactPreset', 'reviewQueued']);
    expect(await set.stores.redactPreset.read()).toEqual({ ok: true, value: 'default' });
  });

  it('keeps the exact text entries, and turns review of queued captures on', async () => {
    const adapter = createMemoryStorageAdapter();
    await earlierBuild(adapter, true);
    const set = createSettingsStores({ adapter });
    await migrateSettings(set, adapter);
    expect(await set.stores.redactCustom.read()).toEqual({ ok: true, value: ['ACME-7', 'Project Nightjar'] });
    expect(await set.stores.reviewQueued.read()).toEqual({ ok: true, value: true });
    expect(await allReadable(set.stores)).toBe(true);
  });

  it('a preset already saved is kept; the old switch is dropped', async () => {
    const adapter = createMemoryStorageAdapter();
    await earlierBuild(adapter, false);
    await adapter.set('state:redactPreset', 'strict');
    await adapter.set('state:reviewQueued', false);
    const set = createSettingsStores({ adapter });
    expect(await migrateSettings(set, adapter)).toEqual([]);
    expect(await set.stores.redactPreset.read()).toEqual({ ok: true, value: 'strict' });
    expect(await set.stores.reviewQueued.read()).toEqual({ ok: true, value: false });
    expect(await adapter.get(LEGACY_REDACT_KEY)).toBeUndefined();
  });

  it('a second run writes nothing', async () => {
    const { adapter, ctl } = controllableAdapter();
    await earlierBuild(adapter, true);
    await migrateSettings(createSettingsStores({ adapter }), adapter);
    ctl.sets.length = 0;
    expect(await migrateSettings(createSettingsStores({ adapter }), adapter)).toEqual([]);
    expect(ctl.sets).toEqual([]);
  });

  it('a fresh install (nothing stored) is left to install seeding', async () => {
    const { adapter, ctl } = controllableAdapter();
    expect(await migrateSettings(createSettingsStores({ adapter }), adapter)).toEqual([]);
    expect(ctl.sets).toEqual([]);
  });

  it.each([true, false])('without meta, the old switch (%s) brings the Default preset and review on', async (legacy) => {
    const adapter = createMemoryStorageAdapter();
    await earlierBuild(adapter, legacy);
    await adapter.remove('state:meta');
    const set = createSettingsStores({ adapter });
    expect(await migrateSettings(set, adapter)).toEqual(['redactPreset', 'reviewQueued']);
    expect(await set.stores.redactPreset.read()).toEqual({ ok: true, value: 'default' });
    expect(await set.stores.reviewQueued.read()).toEqual({ ok: true, value: true });
    expect(await adapter.get(LEGACY_REDACT_KEY)).toBeUndefined();
  });

  it('a failed write keeps the old switch for the next run', async () => {
    const { adapter, ctl } = controllableAdapter();
    await earlierBuild(adapter, false);
    ctl.failSetKeys.add('state:redactPreset');
    const set = createSettingsStores({ adapter });
    await expect(migrateSettings(set, adapter)).rejects.toThrow();
    expect(await adapter.get(LEGACY_REDACT_KEY)).toBe(false);
    ctl.failSetKeys.clear();
    expect(await migrateSettings(createSettingsStores({ adapter }), adapter)).toEqual(['redactPreset', 'reviewQueued']);
    expect(await adapter.get(LEGACY_REDACT_KEY)).toBeUndefined();
  });

  it('a read while it runs waits for it: never lost', async () => {
    const adapter = createMemoryStorageAdapter();
    await earlierBuild(adapter, false);
    const set = createSettingsStores({ adapter });
    const running = migrateSettings(set, adapter);
    const read = set.stores.redactPreset.read();
    await running;
    expect(await read).toEqual({ ok: true, value: 'default' });
  });
});
