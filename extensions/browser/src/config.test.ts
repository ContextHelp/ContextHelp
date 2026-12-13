import type { ExoConfig, ExoConfigFn } from '@exo/cli';
import configFn from '../exo.config.ts';
import { MENUS } from './menus';

async function resolve(mode: string, vars: Record<string, string>): Promise<ExoConfig> {
  return (configFn as ExoConfigFn)({ mode, env: vars, publicEnv: vars as never });
}

const DEV = { EXO_PUBLIC_CTXT_SERVER_URL: 'http://127.0.0.1:8080' };
const STAGING = { EXO_PUBLIC_CTXT_SERVER_URL: 'https://staging.example.test' };
const PROD = { EXO_PUBLIC_CTXT_SERVER_URL: 'https://ctxt.example.test' };

describe('exo.config', () => {
  it('targets Chrome and Firefox, diverging only in the per-target overlays', async () => {
    const c = await resolve('production', PROD);
    expect(c.browsers).toEqual(['chrome', 'firefox']);
    expect(c.browser).toBeUndefined();
    expect(Object.keys(c.targets ?? {}).sort()).toEqual(['chrome', 'firefox']);
    expect(Object.keys(c.targets?.chrome ?? {})).toEqual(['manifest']);
    expect(Object.keys(c.targets?.chrome?.manifest ?? {})).toEqual(['key']);
    // Typed gecko settings, no raw hatch: a raw value would shadow them.
    // Firefox drops the hatch's sidePanel: it has no such permission.
    expect(c.targets?.firefox).toEqual({
      permissions: { exclude: ['sidePanel'] },
      extensionId: 'ctxt-browser@ideacrafters.com',
      strictMinVersion: '140.0',
      dataCollection: {
        required: ['authenticationInfo', 'browsingActivity', 'websiteContent'],
        optional: ['technicalAndInteraction'],
      },
    });
  });

  it('pins the full install-time set in the raw hatch', async () => {
    const c = await resolve('production', PROD);
    expect(c.permissions).toBeUndefined();
    expect(c.manifest?.permissions).toEqual(['activeTab', 'alarms', 'contextMenus', 'sidePanel', 'storage']);
  });

  it('declares tabs and scripting as optional grants', async () => {
    const c = await resolve('production', PROD);
    expect(c.manifest?.optional_permissions).toEqual(['scripting', 'tabs']);
  });

  it('waives permission-count only, naming the test that pins the set', async () => {
    const c = await resolve('production', PROD);
    const { waive, ...overrides } = c.compliance ?? {};
    expect(overrides).toEqual({});
    expect(waive).toHaveLength(1);
    const [w] = waive ?? [];
    expect(w.rule).toBe('permission-count');
    expect(w.file).toBe('exo.config.ts');
    expect(w.because).toMatch(/src\/manifest\.build\.test\.ts/);
    for (const p of ['storage', 'alarms', 'contextMenus', 'sidePanel', 'activeTab']) {
      expect(w.because).toContain(p);
    }
  });

  it('the contextMenus store text and waiver name every menu item', async () => {
    const c = await resolve('production', PROD);
    const texts = [c.justifications?.contextMenus ?? '', c.compliance?.waive?.[0]?.because ?? ''];
    const items = MENUS.map((m) => m.title.toLowerCase().replace(/ to ctxt$/, ''));
    expect(items).toHaveLength(5);
    for (const text of texts) {
      expect(items.filter((i) => !text.toLowerCase().includes(i))).toEqual([]);
    }
  });

  it('defers tabs, scripting and page host access to runtime grants', async () => {
    const c = await resolve('production', PROD);
    expect(c.permissionPolicy).toEqual({ tabs: 'runtime', scripting: 'runtime', hostAccess: 'runtime' });
  });

  it('justifies every permission and host pattern it may hold', async () => {
    const c = await resolve('development', DEV);
    const j = c.justifications ?? {};
    expect(j.tabs).toBe(
      'reads the active tab URL to show what the knowledge base already knows about the page',
    );
    const grants = [
      ...(c.manifest?.permissions as string[]),
      ...(c.manifest?.optional_permissions as string[]),
      ...(c.optionalHostPermissions ?? []),
    ];
    for (const p of grants) {
      expect(j[p]).toEqual(expect.any(String));
    }
  });

  it('declares the clip and switch-profile commands with their shortcuts', async () => {
    const c = await resolve('production', PROD);
    expect(c.commands).toBeUndefined();
    expect(c.manifest?.commands).toEqual({
      'clip-page': {
        description: expect.any(String),
        suggested_key: { default: 'Alt+Shift+C' },
      },
      'clip-selection': {
        description: expect.any(String),
        suggested_key: { default: 'Alt+Shift+S' },
      },
      'switch-profile': {
        description: 'Switch profile',
        suggested_key: { default: 'Alt+Shift+P' },
      },
    });
  });

  it('titles the toolbar action and never declares a popup', async () => {
    for (const [mode, vars] of [
      ['development', DEV],
      ['production', PROD],
    ] as const) {
      const c = await resolve(mode, vars);
      const action = (c.manifest?.action ?? {}) as Record<string, unknown>;
      expect(action.default_title).toBe('ctxt');
      expect(action).not.toHaveProperty('default_popup');
    }
  });

  it('asks for no host at install; <all_urls> is the only optional host, in every mode', async () => {
    for (const [mode, vars] of [
      ['development', DEV],
      ['staging', STAGING],
      ['production', PROD],
    ] as const) {
      const c = await resolve(mode, vars);
      expect(c.hostPermissions ?? []).toEqual([]);
      expect(c.manifest?.host_permissions).toBeUndefined();
      expect(c.optionalHostPermissions).toEqual(['<all_urls>']);
      expect(c.manifest?.optional_host_permissions).toBeUndefined();
    }
  });

  it('justifies <all_urls> for both page capture and the configured server', async () => {
    const j = (await resolve('production', PROD)).justifications ?? {};
    expect(j['<all_urls>']).toMatch(/page/);
    expect(j['<all_urls>']).toMatch(/server/);
    expect(Object.keys(j).filter((k) => k.includes('://'))).toEqual([]);
  });
});
