/** @jest-environment node */
/**
 * TabAccess.ensure, real: host access for the tab's site (with
 * `scripting`) asked for once, then the content script registered there.
 * A tab whose site is unknown, private or not http(s) is never asked for.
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
  const answer = { grant: true };
  const contains = jest.fn(async (p: { permissions?: string[]; origins?: string[] }) =>
    [...(p.permissions ?? []), ...(p.origins ?? [])].every((x) => held.has(x)),
  );
  const request = jest.fn(async (p: { permissions?: string[]; origins?: string[] }) => {
    if (!answer.grant) return false;
    for (const x of [...(p.permissions ?? []), ...(p.origins ?? [])]) held.add(x);
    return true;
  });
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
    permissions: { contains, request },
    registration,
  });
  return { held, answer, contains, request, registration, access };
}

describe('TabAccess.ensure', () => {
  it('first clip on a site: asks once for scripting and that site, then registers the content script there', async () => {
    const w = world();
    await w.access.ensure(1);
    expect(w.request).toHaveBeenCalledTimes(1);
    expect(w.request).toHaveBeenCalledWith({ permissions: ['scripting'], origins: [SITE] });
    expect(w.registration.refresh).toHaveBeenCalledTimes(1);
    expect(w.registration.refresh.mock.invocationCallOrder[0]).toBeGreaterThan(w.request.mock.invocationCallOrder[0]);
  });

  it('a site already granted: no prompt', async () => {
    const w = world();
    w.held.add('scripting');
    w.held.add(SITE);
    await w.access.ensure(1);
    expect(w.request).not.toHaveBeenCalled();
    expect(w.registration.refresh).toHaveBeenCalledTimes(1);
  });

  it('the user refuses: GrantDenied, nothing registered', async () => {
    const w = world();
    w.answer.grant = false;
    await expect(w.access.ensure(1)).rejects.toBeInstanceOf(GrantDenied);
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

  it('a prompt the browser cannot show (no user gesture) passes through, not as a refusal', async () => {
    const w = world();
    const err = new Error('permissions.request may only be called from a user input handler');
    w.request.mockRejectedValueOnce(err);
    await expect(w.access.ensure(1)).rejects.toBe(err);
    expect(w.registration.refresh).not.toHaveBeenCalled();
  });
});
