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
  it("neither the options tab nor the side panel paints a ground: the browser's shows, light and dark", () => {
    const body = (html: string) => /<body([^>]*)>/.exec(html)![1];
    expect(body(source('index.html'))).not.toMatch(/\bbg-/);
    expect(body(source('../sidepanel/index.html'))).not.toMatch(/\bbg-/);
  });

  it('loads the shared stylesheet, not ui.css', () => {
    const main = source('main.tsx');
    expect(main).toContain("import '../../ui/styles.css';");
    expect(main).not.toMatch(/ui\.css/);
  });

  it.each(['Options.tsx', 'Settings.tsx', 'SettingsPage.tsx', 'ServerPage.tsx', 'DefaultsPage.tsx', 'OpenInPage.tsx', 'PrivacyPage.tsx'])('%s writes no raw button, heading or ui.css class', (f) => {
    const page = source(f);
    expect(page).not.toMatch(/<(button|h1|input|textarea)\b/);
    expect(page).not.toMatch(/className="(field|check|badge|wide|warn)"/);
  });

  it('the page and the side panel mount the same settings; their width comes from the container', () => {
    expect(source('Options.tsx')).toContain('<Settings />');
    expect(source('../sidepanel/main.tsx')).toMatch(/options=\{\(close, page\) => <Settings onClose=\{close\} page=\{page\} \/>\}/);
    for (const f of ['Settings.tsx', 'ServerPage.tsx', 'DefaultsPage.tsx', 'OpenInPage.tsx', 'PrivacyPage.tsx']) {
      expect(source(f)).not.toMatch(/(?<![\w-])(max-)?w-(\[|lg|md|sm|xl|\d)/);
    }
  });
});
