// Lives here, not beside the entrypoint: every file under src/entrypoints/
// is built as an entrypoint.
declare const require: (id: string) => unknown;
declare const __dirname: string;

const mockServeContent = jest.fn(() => () => {});
const mockDefineMessages = jest.fn((opts: unknown) => ({ opts }));
const mockSetLevel = jest.fn();
const mockStartCard = jest.fn();
const mockGetService = jest.fn();

jest.mock('@exo/cli', () => ({ defineContentScript: (def: unknown) => def }));
jest.mock('@exo/messaging', () => ({
  defineMessages: (o: unknown) => mockDefineMessages(o),
  defineService: (key: string) => ({ key, get: (o: unknown) => mockGetService(o) }),
}));
jest.mock('./card/mount', () => ({ startCard: (d: unknown) => mockStartCard(d) }));
jest.mock('./card/stance-default', () => ({ highlightStanceDefault: async () => 'neutral' }));
jest.mock('../ui/styles.css?inline', () => ({ __esModule: true, default: '.shipped{}' }), { virtual: true });
jest.mock('@exo/splice', () => ({ Logger: { setLevel: (l: number) => mockSetLevel(l) }, LogLevel: { ERROR: 3 } }));
jest.mock('./protocol', () => ({
  CONTENT_NAMESPACE: 'ctxt.content',
  serveContent: (bus: unknown) => (mockServeContent as jest.Mock)(bus),
}));

const { readFileSync } = require('node:fs') as { readFileSync(p: string, enc: 'utf8'): string };
const { join } = require('node:path') as { join(...parts: string[]): string };

describe('content entrypoint', () => {
  it('serves the content protocol on a content-script bus', () => {
    const def = (require('../entrypoints/content') as { default: { matches: string[]; main(): void } }).default;
    expect(def.matches).toEqual(['<all_urls>']);
    def.main();
    const opts = { context: 'content-script', namespace: 'ctxt.content' };
    expect(mockDefineMessages).toHaveBeenCalledWith(opts);
    expect(mockServeContent).toHaveBeenCalledWith({ opts });
    expect(mockSetLevel).toHaveBeenCalledWith(3);
  });

  it('mounts the in-page card with the shipped stylesheet; its service bus opens on first use, with no event port', async () => {
    const def = (require('../entrypoints/content') as { default: { main(): void } }).default;
    mockDefineMessages.mockClear();
    def.main();
    expect(mockStartCard).toHaveBeenCalledWith(expect.objectContaining({ css: '.shipped{}' }));
    const deps = mockStartCard.mock.calls.at(-1)![0] as {
      service: { stageSelection(d: unknown): Promise<unknown> };
      stanceDefault(): Promise<unknown>;
    };
    await expect(deps.stanceDefault()).resolves.toBe('neutral');
    expect(mockGetService).not.toHaveBeenCalled();
    const stageSelection = jest.fn(async () => ({ captureId: 'c1' }));
    mockGetService.mockReturnValue({ stageSelection });
    await expect(deps.service.stageSelection({ selection: 'a' })).resolves.toEqual({ captureId: 'c1' });
    await deps.service.stageSelection({ selection: 'b' });
    expect(mockGetService).toHaveBeenCalledTimes(1);
    expect(mockDefineMessages).toHaveBeenLastCalledWith({ context: 'content-script', streams: false });
    expect(stageSelection).toHaveBeenCalledTimes(2);
  });

  it('content-script code imports nothing that reaches the server or the token', () => {
    const files = [
      'entrypoints/content.ts',
      'content/protocol.ts',
      'content/extract.ts',
      'content/picker.ts',
      'content/selection.ts',
      'models/readable-page.ts',
      'models/markdown.ts',
      'content/card/Card.tsx',
      'content/card/mount.ts',
      'content/card/place.ts',
      'content/card/stance-default.ts',
      'services/page-capture.ts',
    ];
    for (const f of files) {
      const src = readFileSync(join(__dirname, '..', f), 'utf8');
      expect(src).not.toMatch(/from '\.\.?\/(?:\.\.\/)?(api|settings|env)\//);
      expect(src).not.toMatch(/from '\.\.?\/(?:\.\.\/)?settings'/);
      expect(src).not.toMatch(/\bfetch\(|chrome\.storage|XMLHttpRequest/);
      // Worker code reaches the content script as types only.
      expect(src).not.toMatch(/^import (?!type )[^;]*from '\.\.?\/(?:\.\.\/)?worker\//m);
    }
  });

  it('the card reads one setting, read-only, from the local area; nothing else in the content script touches storage', () => {
    const src = (f: string) => readFileSync(join(__dirname, '..', f), 'utf8');
    const reader = src('content/card/stance-default.ts');
    expect(reader).toMatch(/persisted<Stance \| null>\(HIGHLIGHT_STANCE_KEY,/);
    expect(reader).toMatch(/createChromeStorageAdapter\('local'\)/);
    expect(reader).not.toMatch(/\.set\(|'session'|'sync'/);
    for (const f of ['entrypoints/content.ts', 'content/card/Card.tsx', 'content/card/mount.ts', 'content/protocol.ts']) {
      expect(src(f)).not.toMatch(/@exo\/storage|persisted\(|createChromeStorageAdapter/);
    }
  });
});

export {};
