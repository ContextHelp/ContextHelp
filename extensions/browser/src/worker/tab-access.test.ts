/** @jest-environment node */
/**
 * TabAccess.ensure, real: host access for the tab's site (with
 * `scripting`) checked, never asked for (the side panel asks in its click
 * handler, before the request reaches the worker), then the content script
 * registered there. A tab whose site is unknown, private or not http(s) is
 * not even checked.
 */
import { hostPattern } from '../env/definitions';
import { CaptureRefused } from '../models/outbound';
import { NotImplemented } from '../services/contracts';
import { GrantDenied } from './capture';
import { TabAccessWorker } from './tab-access';

const PAGE = 'https://example.com/post';
const SITE = 'https://example.com/*';

function world(tab: { url?: string; incognito: boolean } = { url: PAGE, incognito: false }) {
  const held = new Set<string>();
  const contains = jest.fn(async (p: { permissions?: string[]; origins?: string[] }) =>
    [...(p.permissions ?? []), ...(p.origins ?? [])].every((x) => held.has(x)),
  );
  // chrome.permissions as the worker gets it: request is there, never to be called.
  const request = jest.fn(async (_p: { permissions?: string[]; origins?: string[] }) => true);
  const registration = {
    refresh: jest.fn(async () => undefined),
    runsOn: jest.fn(async (url: string) => held.has('scripting') && held.has(hostPattern(url, 'chrome'))),
  };
  const access = new TabAccessWorker({
    tabs: { get: async () => tab },
    pattern: (url) => {
      try {
        return hostPattern(url, 'chrome');
      } catch {
        return null;
      }
    },
    permissions: Object.assign({ contains }, { request }),
    registration,
  });
  return { held, contains, request, registration, access };
}

describe('TabAccess.ensure', () => {
  it('a site granted (scripting and the site): checked, never asked for, then the content script registered there', async () => {
    const w = world();
    w.held.add('scripting');
    w.held.add(SITE);
    await w.access.ensure(1);
    expect(w.contains).toHaveBeenCalledWith({ permissions: ['scripting'], origins: [SITE] });
    expect(w.request).not.toHaveBeenCalled();
    expect(w.registration.refresh).toHaveBeenCalledTimes(1);
  });

  it.each<[string, string[]]>([
    ['nothing granted', []],
    ['the site without scripting', [SITE]],
    ['scripting without the site', ['scripting']],
  ])('%s: GrantDenied, the worker never prompts, nothing registered', async (_, held) => {
    const w = world();
    for (const x of held) w.held.add(x);
    await expect(w.access.ensure(1)).rejects.toBeInstanceOf(GrantDenied);
    expect(w.request).not.toHaveBeenCalled();
    expect(w.registration.refresh).not.toHaveBeenCalled();
  });

  it.each<[string, { url?: string; incognito: boolean }, string]>([
    ['a private window', { url: PAGE, incognito: true }, 'incognito'],
    ['a URL the browser withholds (no site to ask for)', { url: undefined, incognito: false }, 'scheme'],
    ['a page that is not http(s)', { url: 'chrome://settings/', incognito: false }, 'scheme'],
  ])('%s: refused, never asked for', async (_, tab, reason) => {
    const w = world(tab);
    const err = await w.access.ensure(1).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(CaptureRefused);
    expect((err as CaptureRefused).reason).toBe(reason);
    expect(w.contains).not.toHaveBeenCalled();
    expect(w.request).not.toHaveBeenCalled();
  });

  it('granted, but the content script does not run there (the server, a failed registration): no capture', async () => {
    const w = world();
    w.held.add('scripting');
    w.held.add(SITE);
    w.registration.runsOn.mockResolvedValue(false);
    await expect(w.access.ensure(1)).rejects.toBeInstanceOf(NotImplemented);
  });
});
