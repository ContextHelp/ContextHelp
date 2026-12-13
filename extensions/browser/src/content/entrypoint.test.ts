// Lives here, not beside the entrypoint: every file under src/entrypoints/
// is built as an entrypoint.
declare const require: (id: string) => unknown;
declare const __dirname: string;

const mockServeContent = jest.fn(() => () => {});
const mockDefineMessages = jest.fn((opts: unknown) => ({ opts }));
const mockSetLevel = jest.fn();

jest.mock('@exo/cli', () => ({ defineContentScript: (def: unknown) => def }));
jest.mock('@exo/messaging', () => ({ defineMessages: (o: unknown) => mockDefineMessages(o) }));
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

  it('content-script code imports nothing that reaches the server or the token', () => {
    const files = [
      'entrypoints/content.ts',
      'content/protocol.ts',
      'content/extract.ts',
      'content/picker.ts',
      'content/selection.ts',
      'models/readable-page.ts',
      'models/markdown.ts',
    ];
    for (const f of files) {
      const src = readFileSync(join(__dirname, '..', f), 'utf8');
      expect(src).not.toMatch(/from '\.\.?\/(?:\.\.\/)?(api|settings|env)\//);
      expect(src).not.toMatch(/from '\.\.?\/(?:\.\.\/)?settings'/);
      expect(src).not.toMatch(/\bfetch\(|chrome\.storage|XMLHttpRequest/);
    }
  });
});

export {};
