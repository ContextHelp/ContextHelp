/**
 * @jest-environment node
 */
// The page-safe settings module holds build constants only: the settings
// themselves live in the worker's database (src/worker/settings-store.ts),
// the token in the worker's session store.
const mockPersisted = jest.fn();
const mockAdapter = jest.fn();

jest.mock('@exo/storage', () => ({
  createChromeStorageAdapter: (area: string) => mockAdapter(area),
  persisted: (...args: unknown[]) => mockPersisted(...args),
}));

jest.mock('./env/build.ts', () => ({
  BUILD: { mode: 'production', badge: '', serverUrl: 'https://ctxt.example.test' },
}));

let mod: Record<string, unknown>;
beforeAll(() => {
  // After the mocks are set up: an import would be hoisted above them.
  mod = jest.requireActual<Record<string, unknown>>('./settings');
});

describe('settings module', () => {
  it('opens no storage area and makes no persisted store', () => {
    expect(mockAdapter).not.toHaveBeenCalled();
    expect(mockPersisted).not.toHaveBeenCalled();
  });

  it('exports the build constants only', () => {
    expect(Object.keys(mod).sort()).toEqual(['BUILD', 'DEFAULT_INSTANCE_NAME', 'DEFAULT_SERVER_URL']);
    expect(mod.DEFAULT_SERVER_URL).toBe('https://ctxt.example.test');
    expect(mod.DEFAULT_INSTANCE_NAME).toBe('default');
  });
});
