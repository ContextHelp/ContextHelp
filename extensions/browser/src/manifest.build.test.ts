/**
 * @jest-environment node
 */
// Builds the production extension and checks the manifest exo actually
// emits, not the config that feeds it. Hermetic: fixture server URL, a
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
const DIST = join(ROOT, '.exo', 'dist-chrome-mv3');

/** The exact install-time set; the permission-count waiver relies on it. */
const INSTALL_SET = ['activeTab', 'alarms', 'contextMenus', 'sidePanel', 'storage'];

type Manifest = Record<string, unknown>;
let manifest: Manifest;

beforeAll(() => {
  rmSync(DIST, { recursive: true, force: true });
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
  manifest = JSON.parse(readFileSync(join(DIST, 'manifest.json'), 'utf8')) as Manifest;
}, 120_000);

describe('emitted production manifest', () => {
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

  it('opens the side panel, not a popup; options page and commands present', () => {
    expect(manifest.action).not.toHaveProperty('default_popup');
    expect(manifest.side_panel).toEqual({ default_path: expect.any(String) });
    expect(manifest.options_ui).toEqual(expect.objectContaining({ page: expect.any(String) }));
    expect(Object.keys(manifest.commands as object).sort()).toEqual(['clip-page', 'clip-selection']);
  });

  it('accepts no messages from web pages or other extensions', () => {
    expect(manifest).not.toHaveProperty('externally_connectable');
  });
});

export {};
