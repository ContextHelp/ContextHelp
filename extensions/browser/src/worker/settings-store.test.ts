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
  STANCE_STYLE_KEY,
  allReadable,
  createSettingsStores,
  guarded,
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

describe('review setting', () => {
  async function review(now = () => 1_000) {
    const set = createSettingsStores({ adapter: createMemoryStorageAdapter(), now });
    await seedSettings(set, DEFAULTS);
    return set.stores.reviewQueued;
  }

  it('off, then on issued before off is written: on; the on is never lost', async () => {
    const r = await review();
    await r.set(true);
    const off = r.set(false);
    const on = r.set(true);
    await Promise.all([off, on]);
    expect(await r.readRecord()).toEqual({ ok: true, value: { on: true } });
  });

  it('on, then off issued before on is written: off, at the time it was turned off', async () => {
    const r = await review(() => 5_000);
    await r.set(false);
    const was = await r.readRecord();
    await Promise.all([r.set(true), r.set(false)]);
    expect(await r.readRecord()).toEqual({ ok: true, value: { on: false, offAt: 5_000 } });
    expect(was).toEqual({ ok: true, value: { on: false, offAt: 5_000 } });
  });

  it('off while already off keeps the time it was first turned off', async () => {
    let t = 1_000;
    const r = await review(() => t);
    await r.set(false);
    t = 9_000;
    await r.set(false);
    expect(await r.readRecord()).toEqual({ ok: true, value: { on: false, offAt: 1_000 } });
  });
});

describe('stance style', () => {
  it('starts as thumbs and faces on a new database and writes nothing until one is picked', async () => {
    const { adapter, ctl } = controllableAdapter();
    const { stanceStyle } = createSettingsStores({ adapter });
    await stanceStyle.ready;
    expect(stanceStyle.get()).toBe('thumbs');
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
    // Swatch: a choice stored before thumbs and faces became the default stays as stored.
    await createSettingsStores({ adapter }).stanceStyle.set('swatch');
    const second = createSettingsStores({ adapter }).stanceStyle;
    await second.ready;
    expect(second.get()).toBe('swatch');
  });

  it.each(['sparkles', 42, null, { appearance: 'emoji' }])('a stored %p reads as thumbs and faces', async (raw) => {
    const adapter = createMemoryStorageAdapter();
    await adapter.set(`state:${STANCE_STYLE_KEY}`, raw);
    const { stanceStyle } = createSettingsStores({ adapter });
    await stanceStyle.ready;
    expect(stanceStyle.get()).toBe('thumbs');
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
    ['defaultStance', null, true],
    ['defaultStance', 'maybe', false],
    ['defaultHighlightStance', 'agree', true],
  ])('%s %#', (field, v, ok) => {
    expect(valid(field, v)).toBe(ok);
  });
});
