/**
 * The side panel is built on the shared UI layer: one stylesheet,
 * src/ui's, and controls from its primitives and composites.
 */
declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync, readdirSync } = require('node:fs') as {
  readFileSync(p: string, e: 'utf8'): string;
  readdirSync(p: string): string[];
};
const { join } = require('node:path') as { join(...p: string[]): string };

export {};
const source = (f: string) => readFileSync(join(__dirname, f), 'utf8');
const pages = [
  'Sidebar.tsx',
  'SidebarHeader.tsx',
  ...readdirSync(join(__dirname, 'capture'))
    .filter((f) => f.endsWith('.tsx') && !f.endsWith('.test.tsx'))
    .map((f) => `capture/${f}`),
];

describe('side panel page', () => {
  it('loads the shared stylesheet only', () => {
    const main = source('main.tsx');
    expect(main.match(/import '[^']+\.css';/g)).toEqual(["import '../../ui/styles.css';"]);
    expect(readdirSync(__dirname).filter((f) => f.endsWith('.css'))).toEqual([]);
  });

  it('draws every stance picker in the saved stance style, read again after each settings write', () => {
    const main = source('main.tsx');
    expect(main).toMatch(/<LiveStanceStyle settings=\{settingsService\.get\(\)\} watch=\{watchSettingsChanged\}>/);
  });

  it('the Capture home carries no search box: search stays on Recent and the page view', () => {
    const main = source('main.tsx');
    const home = main.slice(main.indexOf('home={'), main.indexOf('events={events}'));
    expect(home).toContain('<CaptureForm');
    expect(home).not.toMatch(/Search/);
    expect(main).not.toMatch(/import \{[^}]*PageSearch/);
  });

  it.each(pages)('%s writes no raw control, heading, listbox or legacy class', (f) => {
    const page = source(f);
    expect(page).not.toMatch(/<(button|h[1-6]|input|textarea|ul)\b/);
    expect(page).not.toMatch(/role="listbox"/);
    expect(page).not.toMatch(/className="(field|check|badge|wide|warn|title|url|ghost-[a-z]+)"/);
  });

  it.each(pages)('%s reads no data except through src/data and worker services (no fetch, no API client)', (f) => {
    const page = source(f);
    expect(page).not.toMatch(/\bfetch\(|createApiClient|api\/client/);
  });
});
