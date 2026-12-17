/**
 * @jest-environment node
 */
import { OPEN_IN_VALUES, isOpenIn } from './open-in';

describe('Open ctxt in', () => {
  it('is the side panel or a window, nothing else', () => {
    expect(OPEN_IN_VALUES).toEqual(['panel', 'window']);
    expect(isOpenIn('panel')).toBe(true);
    expect(isOpenIn('window')).toBe(true);
    for (const v of ['auto', 'tab', '', null, undefined, 1]) expect(isOpenIn(v)).toBe(false);
  });
});
