/**
 * The options page is built on the shared UI layer (DR-1): its stylesheet
 * and controls come from src/ui, not a page sheet of its own.
 */
declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, e: 'utf8'): string };
const { join } = require('node:path') as { join(...p: string[]): string };

export {};
const source = (f: string) => readFileSync(join(__dirname, f), 'utf8');

describe('options page', () => {
  it('loads the shared stylesheet, not ui.css', () => {
    const main = source('main.tsx');
    expect(main).toContain("import '../../ui/styles.css';");
    expect(main).not.toMatch(/ui\.css/);
  });

  it('writes no raw button, heading or ui.css class', () => {
    const page = source('Options.tsx');
    expect(page).not.toMatch(/<(button|h1|input|textarea)\b/);
    expect(page).not.toMatch(/className="(field|check|badge|wide|warn)"/);
  });
});
