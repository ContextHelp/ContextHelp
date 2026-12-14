/** @jest-environment node */
import type { PermissionsLike } from '@exo/types';

// A Chrome build: the site pattern keeps the port (origin.test.ts covers both browsers).
jest.mock('./env/build', () => ({ BROWSER: 'chrome' }));

import { requestClipAccess } from './access';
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
