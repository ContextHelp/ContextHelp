import { submitLabel } from './submit-label';

describe('submitLabel', () => {
  it.each([
    [{ staged: 0, picking: false }, 'Capture 0 elements', true],
    [{ staged: 1, picking: false }, 'Capture element', false],
    [{ staged: 3, picking: false }, 'Capture 3 elements', false],
    [{ staged: 2, picking: true }, 'Finish picking first', true],
    [{ staged: 0, picking: true }, 'Finish picking first', true],
  ])('element %j: %s', (element, text, disabled) => {
    expect(submitLabel('element', element)).toEqual({ text, disabled });
  });

  it.each([
    ['page', 'Capture page'],
    ['selection', 'Capture selection'],
  ] as const)('%s keeps its own label; the element state does not apply', (kind, text) => {
    expect(submitLabel(kind, { staged: 0, picking: true })).toEqual({ text, disabled: false });
  });
});
