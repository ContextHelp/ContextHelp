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
const { createHash } = require('node:crypto') as {
  createHash(alg: 'sha256'): { update(data: Uint8Array): { digest(enc: 'hex'): string } };
};
const { Buffer } = require('node:buffer') as { Buffer: { from(s: string, enc: 'base64'): Uint8Array } };
const { join, resolve } = require('node:path') as {
  join(...parts: string[]): string;
  resolve(...parts: string[]): string;
};

const ROOT = resolve(__dirname, '..');
const DIST = {
  chrome: join(ROOT, '.exo', 'dist-chrome-mv3'),
  firefox: join(ROOT, '.exo', 'dist-firefox-mv3'),
};

/**
 * The exact install-time set per target. The permission-count waiver in
 * exo.config.ts applies to every target and relies on both sets staying
 * exact. Firefox has no sidePanel permission (the panel is sidebar_action).
 */
const INSTALL_SET = {
  chrome: ['activeTab', 'alarms', 'contextMenus', 'sidePanel', 'storage'],
  firefox: ['activeTab', 'alarms', 'contextMenus', 'storage'],
};

/** Must equal GECKO_ID in exo.config.ts. */
const GECKO_ID = 'ctxt-browser@ideacrafters.com';

/** Must equal FIREFOX_MIN_VERSION in exo.config.ts. */
const FIREFOX_MIN = '140.0';

/** Firefox data collection declaration; must equal DATA_COLLECTION in exo.config.ts. */
const DATA_COLLECTION = {
  required: ['authenticationInfo', 'browsingActivity', 'websiteContent'],
  optional: ['technicalAndInteraction'],
};

const CHROME_ID = 'mibindpgfialdklihhfhnmhgagckgeeg';

/**
 * Chrome's extension id for a manifest `key`: SHA-256 of the DER bytes,
 * first 32 hex digits, each mapped 0-f to a-p.
 */
function chromeExtensionId(key: string): string {
  const hex = createHash('sha256').update(Buffer.from(key, 'base64')).digest('hex').slice(0, 32);
  return [...hex].map((c) => String.fromCharCode(97 + parseInt(c, 16))).join('');
}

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

  it('installs exactly the agreed permission set', () => {
    expect(manifest.permissions).toEqual(INSTALL_SET[browser]);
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
    expect(Object.keys(manifest.commands as object).sort()).toEqual(['clip-page', 'clip-selection', 'switch-profile']);
    expect((manifest.commands as Record<string, unknown>)['switch-profile']).toEqual({
      description: 'Switch profile',
      suggested_key: { default: 'Alt+Shift+P' },
    });
  });

  // Embedded options (open_in_tab false) render inside chrome://extensions,
  // which Brave and other Chromium derivatives do not show: the Options
  // entry lands on the extension details page. In a tab, every browser
  // shows the page.
  it('opens the options page in its own tab', () => {
    expect((manifest.options_ui as { open_in_tab?: unknown }).open_in_tab).toBe(true);
  });

  // The address bar keyword. It needs no permission and adds no
  // install warning: the install set above stays exact.
  it('registers the ctxt omnibox keyword', () => {
    expect(manifest.omnibox).toEqual({ keyword: 'ctxt' });
  });

  // The worker's extension-pages sender guard (ADR-092 rule 7) holds only
  // while no web page can reach an extension page: a page listed in
  // web_accessible_resources can be framed by any site and still passes as
  // an extension page, and externally_connectable lets sites and other
  // extensions message the worker. Adding either needs a narrower guard first.
  it('exposes no extension page to web pages or other extensions', () => {
    expect(manifest).not.toHaveProperty('externally_connectable');
    expect(manifest).not.toHaveProperty('web_accessible_resources');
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

  it('carries the public key that pins the extension id', () => {
    // The id is a hash of the key, so pinning the derived id pins the key itself.
    expect(typeof manifests.chrome.key).toBe('string');
    expect(chromeExtensionId(manifests.chrome.key as string)).toBe(CHROME_ID);
  });
});

describe('chromeExtensionId', () => {
  // Known answer: sha256 of empty input, first 32 hex digits mapped 0-f to a-p.
  it('maps the sha256 prefix to the a-p alphabet', () => {
    expect(chromeExtensionId('')).toBe('odlameecjipmbmbejkplpemijjgpljce');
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

  it('carries the gecko id, minimum Firefox version and data collection declaration', () => {
    expect(manifests.firefox.browser_specific_settings).toEqual({
      gecko: {
        id: GECKO_ID,
        strict_min_version: FIREFOX_MIN,
        data_collection_permissions: DATA_COLLECTION,
      },
    });
  });

  it('is desktop only: no gecko_android', () => {
    expect(manifests.firefox.browser_specific_settings).not.toHaveProperty('gecko_android');
  });

  it('carries no chrome key', () => {
    expect(manifests.firefox).not.toHaveProperty('key');
  });

  // Firefox knows no sidePanel permission and warns about it on load.
  it('asks for no sidePanel permission', () => {
    expect(manifests.firefox.permissions).not.toContain('sidePanel');
  });
});

export {};
