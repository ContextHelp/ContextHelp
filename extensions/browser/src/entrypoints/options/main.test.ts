/**
 * The options page is built on the shared UI layer: its stylesheet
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

  it.each(['Options.tsx', 'OptionsForm.tsx'])('%s writes no raw button, heading or ui.css class', (f) => {
    const page = source(f);
    expect(page).not.toMatch(/<(button|h1|input|textarea)\b/);
    expect(page).not.toMatch(/className="(field|check|badge|wide|warn)"/);
  });

  it('the page and the side panel mount the same options view; its width comes from the container', () => {
    expect(source('Options.tsx')).toContain('<OptionsForm />');
    expect(source('../sidepanel/main.tsx')).toMatch(/options=\{<OptionsForm \/>\}/);
    expect(source('OptionsForm.tsx')).not.toMatch(/(?<![\w-])(max-)?w-(\[|lg|md|sm|xl|\d)/);
  });
});
