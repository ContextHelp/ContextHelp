import type { ExoConfig, ExoConfigFn } from '@exo/cli';
import configFn from '../exo.config.ts';

async function resolve(mode: string, vars: Record<string, string>): Promise<ExoConfig> {
  return (configFn as ExoConfigFn)({ mode, env: vars, publicEnv: vars as never });
}

const DEV = { EXO_PUBLIC_CTXT_SERVER_URL: 'http://127.0.0.1:8080' };
const PROD = { EXO_PUBLIC_CTXT_SERVER_URL: 'https://ctxt.example.test' };

describe('exo.config', () => {
  it('targets Chrome only', async () => {
    const c = await resolve('production', PROD);
    expect(c.browsers).toEqual(['chrome']);
    expect(c.browser).toBeUndefined();
    expect(c.targets).toBeUndefined();
  });

  it('declares no grant the code does not prove; pins activeTab and sidePanel', async () => {
    const c = await resolve('production', PROD);
    expect(c.permissions).toBeUndefined();
    expect(c.manifest?.permissions).toEqual(['activeTab', 'sidePanel']);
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
      'storage',
      'scripting',
      ...(c.hostPermissions ?? []),
      ...(c.optionalHostPermissions ?? []),
      '<all_urls>',
    ];
    for (const p of grants) {
      expect(j[p]).toEqual(expect.any(String));
    }
  });

  it('declares the clip commands with their shortcuts', async () => {
    const c = await resolve('production', PROD);
    expect(c.commands).toBeUndefined();
    expect(c.manifest?.commands).toEqual({
      'clip-page': {
        description: expect.any(String),
        suggested_key: { default: 'Ctrl+Shift+C', mac: 'Command+Shift+C' },
      },
      'clip-selection': {
        description: expect.any(String),
        suggested_key: { default: 'Ctrl+Shift+S' },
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

  it('requires only its own server; production has no optional hosts', async () => {
    const prod = await resolve('production', PROD);
    expect(prod.hostPermissions).toEqual(['https://ctxt.example.test/*']);
    expect(prod.optionalHostPermissions).toBeUndefined();
    const dev = await resolve('development', DEV);
    expect(dev.hostPermissions).toEqual(['http://127.0.0.1:8080/*']);
    expect(dev.optionalHostPermissions).toEqual(['https://*/*', 'http://*/*']);
  });
});
