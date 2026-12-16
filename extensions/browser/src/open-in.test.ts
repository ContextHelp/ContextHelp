/**
 * @jest-environment node
 */
import { detectBrave, hasBraveApi, preferFor, reportBrave, type BraveNavigator } from './open-in';

describe('preferFor', () => {
  it('automatic: a window in Brave, the side panel elsewhere', () => {
    expect(preferFor('auto', true)).toBe('window');
    expect(preferFor('auto', false)).toBe('panel');
  });

  it.each([true, false])('an explicit choice wins whatever the browser (brave: %s)', (brave) => {
    expect(preferFor('panel', brave)).toBe('panel');
    expect(preferFor('window', brave)).toBe('window');
  });
});

describe('Brave detection', () => {
  it('answers what navigator.brave.isBrave() resolves', async () => {
    await expect(detectBrave({ brave: { isBrave: () => Promise.resolve(true) } })).resolves.toBe(true);
    await expect(detectBrave({ brave: { isBrave: () => Promise.resolve(false) } })).resolves.toBe(false);
  });

  it('is not Brave without the API, or when the call fails', async () => {
    await expect(detectBrave({})).resolves.toBe(false);
    await expect(detectBrave(undefined)).resolves.toBe(false);
    await expect(detectBrave({ brave: {} })).resolves.toBe(false);
    await expect(detectBrave({ brave: { isBrave: () => Promise.reject(new Error('no')) } })).resolves.toBe(false);
    await expect(
      detectBrave({
        brave: {
          isBrave: () => {
            throw new Error('no');
          },
        },
      }),
    ).resolves.toBe(false);
  });

  it('reads nothing but the documented API: a Brave user agent alone is not Brave', async () => {
    const nav = { userAgent: 'Mozilla/5.0 Brave Chrome/140', userAgentData: { brands: [{ brand: 'Brave' }] } };
    expect(hasBraveApi(nav as BraveNavigator)).toBe(false);
    await expect(detectBrave(nav as BraveNavigator)).resolves.toBe(false);
  });

  it('knows whether the API is there at all', () => {
    expect(hasBraveApi({ brave: { isBrave: () => Promise.resolve(true) } })).toBe(true);
    expect(hasBraveApi({ brave: {} })).toBe(false);
    expect(hasBraveApi(undefined)).toBe(false);
  });
});

describe('reportBrave', () => {
  it("hands this page's answer to the worker", async () => {
    const note = jest.fn(async (_: boolean) => {});
    await reportBrave({ brave: { isBrave: () => Promise.resolve(true) } }, note);
    await reportBrave({}, note);
    expect(note.mock.calls).toEqual([[true], [false]]);
  });

  it('a worker that cannot take it is logged, never thrown', async () => {
    const warn = jest.spyOn(console, 'warn').mockImplementation(() => {});
    await expect(reportBrave({}, () => Promise.reject(new Error('gone')))).resolves.toBeUndefined();
    expect(warn).toHaveBeenCalledWith('panel: report the browser:', 'gone');
    warn.mockRestore();
  });
});
