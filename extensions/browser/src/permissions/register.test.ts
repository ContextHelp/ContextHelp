import { registerForGrantedOrigins, type RegistrarSeam } from '@exo/cli';
import { CONTENT_SCRIPT, registerContentScript } from './register';

function seam(granted: string[]) {
  const registered: Array<{ id: string; js?: string[]; matches?: string[] }> = [];
  const s: RegistrarSeam = {
    scripting: {
      getRegisteredContentScripts: jest.fn(async (f?: { ids?: string[] }) =>
        registered.filter((r) => !f?.ids || f.ids.includes(r.id)),
      ),
      registerContentScripts: jest.fn(async (scripts) => {
        registered.push(...scripts);
      }),
      unregisterContentScripts: jest.fn(async () => {
        registered.length = 0;
      }),
      executeScript: jest.fn(async () => undefined),
    },
    tabs: { query: jest.fn(async () => []) },
    permissions: {
      contains: jest.fn(async ({ origins = [] }) => origins.every((o) => granted.includes(o))),
      getAll: jest.fn(async () => ({ origins: granted })),
    },
  };
  return { s, registered };
}

// Through Exo's real registrar, over a fake browser seam. Exo resolves with
// a refresh handle the registration does not use yet; the first round is
// what these tests wait for.
const viaExo =
  (s: RegistrarSeam) =>
  (specs: Parameters<typeof registerForGrantedOrigins>[0]): Promise<void> =>
    registerForGrantedOrigins(specs, s).then(() => undefined);

describe('content script registration', () => {
  it('is the built content script, for any page the user grants', () => {
    expect(CONTENT_SCRIPT).toEqual({ id: 'ctxt-content', js: ['content-scripts/content.js'], matches: ['<all_urls>'] });
  });

  it('registers the content script for the granted origins only', async () => {
    const { s, registered } = seam(['https://example.com/*']);
    await registerContentScript(viaExo(s));
    expect(registered).toEqual([
      { id: 'ctxt-content', js: ['content-scripts/content.js'], matches: ['https://example.com/*'] },
    ]);
  });

  it('registers nothing while no origin is granted', async () => {
    const { s, registered } = seam([]);
    await registerContentScript(viaExo(s));
    expect(registered).toEqual([]);
  });
});
