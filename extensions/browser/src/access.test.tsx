/** @jest-environment node */
import type { PermissionsLike } from '@exo/types';

// A Chrome build: the site pattern keeps the port (origin.test.ts covers both browsers).
jest.mock('./env/build', () => ({ BROWSER: 'chrome' }));

import { requestClipAccess, turnOnLookups } from './access';
import { serverPattern } from './origin';

function seam(answer: boolean | Error = true) {
  const request = jest.fn(async (_q: { permissions?: string[]; origins?: string[] }) => {
    if (answer instanceof Error) throw answer;
    return answer;
  });
  const contains = jest.fn(async () => false);
  return { request, contains, seam: { request, contains } as unknown as PermissionsLike };
}

describe('requestClipAccess', () => {
  it('asks for scripting and the page site in one request, made before it returns (no await first)', async () => {
    const s = seam();
    const answered = requestClipAccess('https://example.com/post?a=1', s.seam);
    expect(s.request).toHaveBeenCalledWith({ permissions: ['scripting'], origins: ['https://example.com/*'] });
    expect(serverPattern('https://example.com/post')).toBe('https://example.com/*');
    // Nothing is checked first: a contains() await would lose the user action.
    expect(s.contains).not.toHaveBeenCalled();
    await expect(answered).resolves.toBe(true);
  });

  it.each([false, new Error('permissions.request needs a user action')])('passes the answer through: %p', async (answer) => {
    const s = seam(answer);
    const answered = requestClipAccess('https://example.com/post', s.seam);
    if (answer instanceof Error) await expect(answered).rejects.toBe(answer);
    else await expect(answered).resolves.toBe(false);
  });

  it('a URL with no host pattern: false, nothing asked', async () => {
    const s = seam();
    await expect(requestClipAccess('chrome://settings/', s.seam)).resolves.toBe(false);
    expect(s.request).not.toHaveBeenCalled();
  });
});

describe('turnOnLookups', () => {
  it('asks for the grant first, then saves lookups on', async () => {
    const calls: string[] = [];
    const ok = await turnOnLookups(
      async () => (calls.push('ask'), true),
      async (patch) => void calls.push(`save ${JSON.stringify(patch)}`),
    );
    expect(ok).toBe(true);
    expect(calls).toEqual(['ask', 'save {"lookupsEnabled":true}']);
  });

  it('a refused grant saves nothing', async () => {
    const save = jest.fn(async () => undefined);
    expect(await turnOnLookups(async () => false, save)).toBe(false);
    expect(save).not.toHaveBeenCalled();
  });

  it('gives back a grant the click gave when the save fails, then rethrows', async () => {
    const revoke = jest.fn(async () => undefined);
    const failure = new Error('storage full');
    await expect(
      turnOnLookups(
        async () => true,
        async () => Promise.reject(failure),
        { held: async () => false, revoke },
      ),
    ).rejects.toBe(failure);
    expect(revoke).toHaveBeenCalledTimes(1);
  });

  it('keeps a grant held before the click when the save fails', async () => {
    const revoke = jest.fn(async () => undefined);
    await expect(
      turnOnLookups(
        async () => true,
        async () => Promise.reject(new Error('storage full')),
        { held: async () => true, revoke },
      ),
    ).rejects.toThrow('storage full');
    expect(revoke).not.toHaveBeenCalled();
  });

  it('checks what was held before asking, without awaiting first', async () => {
    const calls: string[] = [];
    await turnOnLookups(
      async () => (calls.push('ask'), true),
      async () => undefined,
      { held: async () => (calls.push('held'), false), revoke: async () => undefined },
    );
    expect(calls).toEqual(['held', 'ask']);
  });

  it('rethrows the save failure when giving the grant back fails too', async () => {
    const failure = new Error('storage full');
    await expect(
      turnOnLookups(
        async () => true,
        async () => Promise.reject(failure),
        { held: async () => false, revoke: async () => Promise.reject(new Error('gone')) },
      ),
    ).rejects.toBe(failure);
  });
});
