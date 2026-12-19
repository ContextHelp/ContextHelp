import { render } from '@testing-library/react';
import { Field, LABEL } from './field';

describe('capture field labels', () => {
  it('12/16 semibold, as the design draws them', () => {
    expect(LABEL).toBe('text-label font-semibold');
  });
});

describe('capture Field', () => {
  it('stacks its parts 6px apart, as the design draws the Hints and Note groups', () => {
    const { container } = render(
      <Field>
        <span>control</span>
        <span>chips</span>
      </Field>,
    );
    const classes = (container.firstElementChild as HTMLElement).className.split(/\s+/);
    expect(classes).toContain('gap-1.5');
    expect(classes).not.toContain('gap-2');
  });
});
