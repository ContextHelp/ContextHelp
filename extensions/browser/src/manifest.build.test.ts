/**
 * @jest-environment node
 */
// Builds the production extension for every target in the browser matrix
// and checks the manifests exo actually emits, not the config that feeds
// them. Hermetic: fixture server URL, a
// throwaway HOME, no network; the stale dist is removed first so only this
// build is inspected.

// Jest runs this on Node; the project types target the extension runtime
// (no Node typings), so the Node calls used here are typed locally.
declare const require: (id: string) => unknown;
declare const __dirname: string;
declare const process: { env: Record<string, string | undefined> };
const { execFileSync } = require('node:child_process') as {
  execFileSync(file: string, args: string[], opts: { cwd: string; stdio: 'pipe'; env: Record<string, string | undefined> }): unknown;
};
const { mkdtempSync, readFileSync, rmSync } = require('node:fs') as {
  mkdtempSync(prefix: string): string;
  readFileSync(p: string, enc: 'utf8'): string;
  rmSync(p: string, opts: { recursive: boolean; force: boolean }): void;
};
const { tmpdir } = require('node:os') as { tmpdir(): string };
const { join, resolve } = require('node:path') as {
  join(...parts: string[]): string;
  resolve(...parts: string[]): string;
};

const ROOT = resolve(__dirname, '..');
const DIST = {
  chrome: join(ROOT, '.exo', 'dist-chrome-mv3'),
  firefox: join(ROOT, '.exo', 'dist-firefox-mv3'),
};

/** The exact install-time set; the permission-count waiver relies on it. */
const INSTALL_SET = ['activeTab', 'alarms', 'contextMenus', 'sidePanel', 'storage'];

/** Must equal GECKO_ID in exo.config.ts. */
const GECKO_ID = 'ctxt-browser@ideacrafters.com';

type Manifest = Record<string, unknown>;
const manifests = {} as Record<keyof typeof DIST, Manifest>;

beforeAll(() => {
  for (const dir of Object.values(DIST)) rmSync(dir, { recursive: true, force: true });
  const home = mkdtempSync(join(tmpdir(), 'exo-build-'));
  try {
    execFileSync(join(ROOT, 'node_modules', '.bin', 'exo'), ['build', '--mode', 'production', '--quiet', '--no-color'], {
      cwd: ROOT,
      stdio: 'pipe',
      env: {
        PATH: process.env.PATH,
        HOME: home,
        CI: '1',
        EXO_PUBLIC_CTXT_SERVER_URL: 'https://ctxt.example.test',
      },
    });
  } finally {
    rmSync(home, { recursive: true, force: true });
  }
  for (const [browser, dir] of Object.entries(DIST)) {
    manifests[browser as keyof typeof DIST] = JSON.parse(
      readFileSync(join(dir, 'manifest.json'), 'utf8'),
    ) as Manifest;
  }
}, 180_000);

describe.each(Object.keys(DIST) as (keyof typeof DIST)[])('emitted production manifest (%s)', (browser) => {
  let manifest: Manifest;
  beforeAll(() => {
    manifest = manifests[browser];
  });

  // Firefox gets the same set, sidePanel included: the shared code calls
  // chrome.sidePanel unguarded, so exo refuses a per-target exclude. When
  // exo gains a cross-browser panel API the firefox set drops sidePanel.
  it('installs exactly the agreed permission set', () => {
    expect(manifest.permissions).toEqual(INSTALL_SET);
  });

  it('asks for no host at install', () => {
    expect(manifest).not.toHaveProperty('host_permissions');
  });

  it('declares no static content script', () => {
    expect(manifest.content_scripts ?? []).toEqual([]);
  });

  it('offers exactly tabs and scripting as runtime grants', () => {
    expect(manifest.optional_permissions).toEqual(['scripting', 'tabs']);
  });

  it('offers <all_urls> as the only optional host', () => {
    expect(manifest.optional_host_permissions).toEqual(['<all_urls>']);
  });

  it('has no popup; options page and commands present', () => {
    expect(manifest.action).not.toHaveProperty('default_popup');
    expect(manifest.options_ui).toEqual(expect.objectContaining({ page: expect.any(String) }));
    expect(Object.keys(manifest.commands as object).sort()).toEqual(['clip-page', 'clip-selection']);
  });

  it('accepts no messages from web pages or other extensions', () => {
    expect(manifest).not.toHaveProperty('externally_connectable');
  });
});

describe('chrome manifest', () => {
  it('opens a side panel from a service worker', () => {
    const m = manifests.chrome;
    expect(m.side_panel).toEqual({ default_path: expect.any(String) });
    expect(m).not.toHaveProperty('sidebar_action');
    expect(m.background).toEqual({ service_worker: expect.any(String) });
  });

  it('carries no gecko id', () => {
    expect(manifests.chrome).not.toHaveProperty('browser_specific_settings');
  });
});

describe('firefox manifest', () => {
  it('maps the side panel to a sidebar and the worker to background scripts', () => {
    const m = manifests.firefox;
    const panel = (manifests.chrome.side_panel as { default_path: string }).default_path;
    expect(m.sidebar_action).toEqual(expect.objectContaining({ default_panel: panel }));
    expect(m).not.toHaveProperty('side_panel');
    expect(m.background).toEqual({ scripts: [expect.any(String)] });
  });

  it('carries the gecko id', () => {
    expect(manifests.firefox.browser_specific_settings).toEqual({ gecko: { id: GECKO_ID } });
  });
});

export {};
