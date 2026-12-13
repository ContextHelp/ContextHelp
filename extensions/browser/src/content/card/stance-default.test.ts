/**
 * The card's stance default comes from the setting options writes, through
 * the local storage area, and follows a change made in options.
 */
import { createChromeStorageAdapter, persisted } from '@exo/storage';
import { HIGHLIGHT_STANCE_KEY } from '../../models/settings';
import type { Stance } from '../../models/captures';
import { fakeChrome } from '../../worker/testing/fake-chrome';

let fake: ReturnType<typeof fakeChrome>;
let read: () => Promise<Stance | null>;

beforeEach(() => {
  fake = fakeChrome();
  (globalThis as { chrome?: unknown }).chrome = fake.chrome;
  jest.isolateModules(() => {
    read = (require('./stance-default') as typeof import('./stance-default')).highlightStanceDefault;
  });
});
afterEach(() => {
  delete (globalThis as { chrome?: unknown }).chrome;
});

/** Options' side: the same setting, written through Exo storage. */
const optionsSetting = () =>
  persisted<Stance | null>(HIGHLIGHT_STANCE_KEY, 'neutral', { adapter: createChromeStorageAdapter('local') });

it('neutral while options never set it', async () => {
  await expect(read()).resolves.toBe('neutral');
});

it('reads what options saved, and a later change', async () => {
  const setting = optionsSetting();
  await setting.ready;
  await setting.set('lean-disagree');
  await expect(read()).resolves.toBe('lean-disagree');
  await setting.set(null);
  await expect(read()).resolves.toBeNull();
  await setting.set('agree');
  await expect(read()).resolves.toBe('agree');
});

it('a stored value outside the five reads as the default', async () => {
  const setting = optionsSetting();
  await setting.ready;
  await setting.set('maybe' as Stance);
  await expect(read()).resolves.toBe('neutral');
});

it('reads the local area only, never the session area that holds the token', async () => {
  const session = jest.spyOn(fake.storage.session, 'get');
  const local = jest.spyOn(fake.storage.local, 'get');
  await read();
  expect(session).not.toHaveBeenCalled();
  expect(local).toHaveBeenCalled();
});
