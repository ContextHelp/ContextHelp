import { registerForGrantedOrigins, type ContentScriptsLike, type RegistrarSeam } from '@exo/cli';
import { hostPattern } from '../env/definitions';
import { CONTENT_SCRIPT, ContentScriptRegistration, NOWHERE, type Registrar } from './register';

const SERVER = 'http://localhost:8080';
const SERVER_CH = 'http://localhost:8080/*';
const SITE = 'https://example.com/*';

type Registered = { id: string; js?: string[]; matches?: string[]; excludeMatches?: string[] };

/** Chrome (and Firefox MV3): chrome.scripting, with updateContentScripts. */
function scriptingSeam(granted: string[], tabs: Array<{ id: number; url: string }> = []) {
  const registered: Registered[] = [];
  const injected: number[] = [];
  const s: RegistrarSeam = {
    scripting: {
      getRegisteredContentScripts: jest.fn(async (f?: { ids?: string[] }) =>
        registered.filter((r) => !f?.ids || f.ids.includes(r.id)).map((r) => ({ ...r })),
      ),
      registerContentScripts: jest.fn(async (scripts: Registered[]) => {
        registered.push(...scripts.map((r) => ({ ...r })));
      }),
      updateContentScripts: jest.fn(async (scripts: Registered[]) => {
        for (const u of scripts) {
          const i = registered.findIndex((r) => r.id === u.id);
          registered[i] = { ...registered[i], ...u };
        }
      }),
      unregisterContentScripts: jest.fn(async (f?: { ids?: string[] }) => {
        for (let i = registered.length - 1; i >= 0; i--) {
          if (!f?.ids || f.ids.includes(registered[i].id)) registered.splice(i, 1);
        }
      }),
      executeScript: jest.fn(async ({ target }: { target: { tabId: number } }) => {
        injected.push(target.tabId);
      }),
    },
    tabs: { query: jest.fn(async () => tabs) },
    permissions: {
      contains: jest.fn(async ({ origins = [] }: { origins?: string[] }) => origins.every((o) => granted.includes(o))),
      getAll: jest.fn(async () => ({ origins: [...granted] })),
    },
  };
  return { s, registered, injected, granted };
}

/** Firefox MV2: browser.contentScripts, anonymous handles, tabs.executeScript. */
function contentScriptsSeam(granted: string[], tabs: Array<{ id: number; url: string }> = []) {
  const live: Array<{ matches: string[]; excludeMatches?: string[]; js?: Array<{ file: string }> }> = [];
  const injected: number[] = [];
  const contentScripts: ContentScriptsLike = {
    register: jest.fn(async (details) => {
      const entry = { ...details };
      live.push(entry);
      return {
        unregister: async () => {
          live.splice(live.indexOf(entry), 1);
        },
      };
    }),
  };
  const s: RegistrarSeam = {
    contentScripts,
    tabs: {
      query: jest.fn(async () => tabs),
      executeScript: jest.fn(async (tabId: number) => {
        injected.push(tabId);
      }),
    },
    permissions: {
      contains: jest.fn(async ({ origins = [] }: { origins?: string[] }) => origins.every((o) => granted.includes(o))),
      getAll: jest.fn(async () => ({ origins: [...granted] })),
    },
  };
  return { s, live, injected, granted };
}

/** Exo's real registrar over a fake browser seam. */
const viaExo =
  (s: RegistrarSeam): Registrar =>
  (specs, options) =>
    registerForGrantedOrigins(specs, s, options);

function registration(
  s: RegistrarSeam,
  over: { server?: () => Promise<string | null>; available?: () => boolean; target?: 'chrome' | 'firefox' } = {},
) {
  const config = { server: SERVER as string | null };
  const errors: string[] = [];
  const target = over.target ?? 'chrome';
  const r = new ContentScriptRegistration({
    registrar: viaExo(s),
    available: over.available ?? (() => true),
    serverUrl: over.server ?? (async () => config.server),
    pattern: (url) => {
      try {
        return hostPattern(url, target);
      } catch {
        return null;
      }
    },
    granted: async (pattern) => (await s.permissions!.contains({ origins: [pattern] })) === true,
    onError: (id) => errors.push(id),
  });
  return { r, config, errors };
}

describe('content script registration', () => {
  it('is the built content script, on http and https pages only', () => {
    expect(CONTENT_SCRIPT).toEqual({ id: 'ctxt-content', js: ['content-scripts/content.js'], matches: ['*://*/*'] });
  });

  describe('Chrome: scripting registration', () => {
    it('registers for the granted sites, the configured server origin left out', async () => {
      const w = scriptingSeam([SITE, SERVER_CH]);
      const { r } = registration(w.s);
      await r.refresh();
      expect(w.registered).toEqual([
        { id: 'ctxt-content', js: ['content-scripts/content.js'], matches: [SITE], excludeMatches: [SERVER_CH] },
      ]);
    });

    it('a grant covering every site still excludes the server origin', async () => {
      const w = scriptingSeam(['*://*/*']);
      const { r } = registration(w.s);
      await r.refresh();
      expect(w.registered).toEqual([
        { id: 'ctxt-content', js: ['content-scripts/content.js'], matches: ['*://*/*'], excludeMatches: [SERVER_CH] },
      ]);
    });

    it('injects into open tabs of a granted site, never into the server tab', async () => {
      const w = scriptingSeam(['*://*/*'], [
        { id: 1, url: 'https://example.com/a' },
        { id: 2, url: 'http://localhost:8080/ui' },
        { id: 3, url: 'chrome://settings' },
      ]);
      const { r } = registration(w.s);
      await r.refresh();
      expect(w.injected).toEqual([1]);
    });

    it('re-registers on server change: the new server excluded, the old one no longer', async () => {
      const w = scriptingSeam(['*://*/*']);
      const { r, config } = registration(w.s);
      await r.refresh();
      config.server = 'https://kb.example.org';
      await r.refresh();
      expect(w.registered).toEqual([
        {
          id: 'ctxt-content',
          js: ['content-scripts/content.js'],
          matches: ['*://*/*'],
          excludeMatches: ['https://kb.example.org/*'],
        },
      ]);
    });

    it('the old server origin, granted as a site, is registered once it is no longer the server', async () => {
      const w = scriptingSeam([SITE, SERVER_CH]);
      const { r, config } = registration(w.s);
      await r.refresh();
      config.server = 'https://kb.example.org';
      await r.refresh();
      expect(w.registered[0].matches).toEqual([SERVER_CH, SITE].sort());
      expect(w.registered[0].excludeMatches).toEqual(['https://kb.example.org/*']);
    });

    it('nothing is registered while no host access is granted, or only the server origin', async () => {
      for (const granted of [[], [SERVER_CH]]) {
        const w = scriptingSeam(granted);
        const { r } = registration(w.s);
        await r.refresh();
        expect(w.registered).toEqual([]);
      }
    });

    it.each<[string, () => Promise<string | null>]>([
      ['no server', async () => null],
      ['an unreadable server', () => Promise.reject(new Error('settings: serverUrl'))],
      ['a server URL that is not http(s)', async () => 'file:///tmp/x'],
    ])('nothing is registered with %s, and a live registration is removed', async (_, server) => {
      const w = scriptingSeam(['*://*/*']);
      let read: () => Promise<string | null> = async () => SERVER;
      const { r } = registration(w.s, { server: () => read() });
      await r.refresh();
      expect(w.registered).toHaveLength(1);
      read = server;
      await r.refresh();
      expect(w.registered).toEqual([]);
    });

    it('a grant added later registers through the registrar on its own', async () => {
      const added: Array<() => Promise<void>> = [];
      const w = scriptingSeam([]);
      w.s.permissions = {
        ...w.s.permissions!,
        onAdded: { addListener: (fn) => void added.push(fn as () => Promise<void>) },
      };
      const { r } = registration(w.s);
      await r.refresh();
      expect(w.registered).toEqual([]);
      w.granted.push(SITE);
      await Promise.all(added.map((fn) => fn()));
      expect(w.registered[0]).toMatchObject({ matches: [SITE], excludeMatches: [SERVER_CH] });
    });

    it('nothing is registered, and the registrar never started, while scripting is not granted', async () => {
      const w = scriptingSeam([SITE]);
      const available = { yes: false };
      const { r } = registration(w.s, { available: () => available.yes });
      await r.refresh();
      expect(w.s.scripting!.registerContentScripts).not.toHaveBeenCalled();
      expect(w.s.scripting!.getRegisteredContentScripts).not.toHaveBeenCalled();
      available.yes = true;
      await r.start();
      expect(w.registered[0]).toMatchObject({ matches: [SITE], excludeMatches: [SERVER_CH] });
    });

    it('starts once: a second start or refresh reuses the registrar', async () => {
      const w = scriptingSeam([SITE]);
      const registrar = jest.fn(viaExo(w.s));
      const r = new ContentScriptRegistration({
        registrar,
        available: () => true,
        serverUrl: async () => SERVER,
        pattern: (url) => hostPattern(url, 'chrome'),
        granted: async () => true,
      });
      await Promise.all([r.start(), r.start(), r.refresh()]);
      await r.refresh();
      expect(registrar).toHaveBeenCalledTimes(1);
      expect(w.registered).toHaveLength(1);
    });
  });

  describe('Firefox: the server grant has no port, so neither has the exclusion', () => {
    it('MV3 (scripting): every port on the server host is left out', async () => {
      const w = scriptingSeam(['*://*/*']);
      const { r } = registration(w.s, { target: 'firefox' });
      await r.refresh();
      expect(w.registered[0].excludeMatches).toEqual(['http://localhost/*']);
    });

    it('MV2 (contentScripts backend): registers the granted sites with the server excluded', async () => {
      const w = contentScriptsSeam([SITE, 'http://localhost/*'], [
        { id: 1, url: 'https://example.com/a' },
        { id: 2, url: 'http://localhost:8080/ui' },
      ]);
      const { r } = registration(w.s, { target: 'firefox' });
      await r.refresh();
      expect(w.live).toEqual([
        { matches: [SITE], excludeMatches: ['http://localhost/*'], js: [{ file: '/content-scripts/content.js' }] },
      ]);
      expect(w.injected).toEqual([1]);
    });

    it('MV2: re-registers on server change, the old registration dropped', async () => {
      const w = contentScriptsSeam(['*://*/*']);
      const { r, config } = registration(w.s, { target: 'firefox' });
      await r.refresh();
      config.server = 'https://kb.example.org';
      await r.refresh();
      expect(w.live).toEqual([
        { matches: ['*://*/*'], excludeMatches: ['https://kb.example.org/*'], js: [{ file: '/content-scripts/content.js' }] },
      ]);
    });

    it('MV2: no server, nothing registered', async () => {
      const w = contentScriptsSeam(['*://*/*']);
      const { r } = registration(w.s, { target: 'firefox', server: async () => null });
      await r.refresh();
      expect(w.live).toEqual([]);
    });
  });

  describe('runsOn: where the content script runs (what lets a tab paint)', () => {
    it('a granted page that is not the server: yes, once registered', async () => {
      const w = scriptingSeam([SITE, SERVER_CH]);
      const { r } = registration(w.s);
      await expect(r.runsOn('https://example.com/a')).resolves.toBe(false);
      await r.refresh();
      await expect(r.runsOn('https://example.com/a')).resolves.toBe(true);
    });

    it.each([
      ['the server', 'http://localhost:8080/ui'],
      ['a page not granted', 'https://other.example/a'],
      ['not http(s)', 'chrome://settings'],
      ['an unparsable URL', 'not a url'],
    ])('%s: no', async (_, url) => {
      const w = scriptingSeam([SITE, SERVER_CH]);
      const { r } = registration(w.s);
      await r.refresh();
      await expect(r.runsOn(url)).resolves.toBe(false);
    });

    it('no server: nowhere', async () => {
      const w = scriptingSeam([SITE]);
      const { r } = registration(w.s, { server: async () => null });
      await r.refresh();
      await expect(r.runsOn('https://example.com/a')).resolves.toBe(false);
    });

    it('a round the browser refused: nowhere until a round succeeds', async () => {
      const w = scriptingSeam([SITE]);
      const { r, errors } = registration(w.s);
      (w.s.scripting!.registerContentScripts as jest.Mock).mockRejectedValueOnce(new Error('invalid pattern'));
      await r.refresh();
      expect(errors).toEqual(['ctxt-content']);
      await expect(r.runsOn('https://example.com/a')).resolves.toBe(false);
      await r.refresh();
      await expect(r.runsOn('https://example.com/a')).resolves.toBe(true);
    });
  });

  it('NOWHERE excludes every page the script could match', () => {
    expect(NOWHERE).toEqual(['<all_urls>']);
  });
});
