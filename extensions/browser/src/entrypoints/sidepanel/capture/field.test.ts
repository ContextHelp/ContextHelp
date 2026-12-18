import { LABEL } from './field';

describe('capture field labels', () => {
  it('12/16 semibold, as the design draws them', () => {
    expect(LABEL).toBe('text-label font-semibold');
  });
});
