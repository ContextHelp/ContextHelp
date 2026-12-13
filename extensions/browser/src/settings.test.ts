/**
 * @jest-environment node
 */
// Where each setting persists: the local storage area, never sync, and
// never the token (it stays in the worker's session store).
const mockPersisted = jest.fn((key: string, initial: unknown, opts: { adapter: { area: string } }) => ({
  key,
  initial,
  area: opts.adapter.area,
}));

jest.mock('@exo/storage', () => ({
  createChromeStorageAdapter: (area: string) => ({ area }),
  persisted: (key: string, initial: unknown, opts: { adapter: { area: string } }) => mockPersisted(key, initial, opts),
}));

jest.mock('./env/build.ts', () => ({
  BUILD: { mode: 'production', badge: '', serverUrl: 'https://ctxt.example.test' },
}));

beforeAll(() => {
  // After the mocks are set up: an import would be hoisted above them.
  jest.requireActual<object>('./settings');
});

const saved = () => mockPersisted.mock.results.map((r) => r.value as { key: string; initial: unknown; area: string });

describe('settings storage', () => {
  it('keeps every setting in the local area', () => {
    expect(saved().length).toBeGreaterThan(0);
    for (const s of saved()) expect(s.area).toBe('local');
  });

  it('persists each FR-13 field with its default', () => {
    expect(Object.fromEntries(saved().map((s) => [s.key, s.initial]))).toEqual({
      instanceName: 'default',
      serverUrl: 'https://ctxt.example.test',
      defaultProfile: '',
      defaultPipeline: '',
      domainAllow: [],
      domainDeny: [],
      lookupsEnabled: false,
      redactEnabled: true,
      redactCustom: [],
      defaultHighlightStance: 'neutral',
      defaultStance: null,
    });
  });

  it('holds no token', () => {
    expect(saved().some((s) => /token/i.test(s.key))).toBe(false);
  });
});
