import { render, screen } from '@testing-library/react';
import { EmptyState } from './EmptyState';

describe('EmptyState', () => {
  it('is a region named by its title, with the body and note inside; the icon is hidden', () => {
    render(
      <EmptyState icon={(props) => <svg data-testid="icon" {...props} />} title="Nothing yet" note="A quieter line.">
        What goes here.
      </EmptyState>,
    );
    const region = screen.getByRole('region', { name: 'Nothing yet' });
    expect(region.textContent).toContain('What goes here.');
    expect(region.textContent).toContain('A quieter line.');
    expect(screen.getByRole('heading', { name: 'Nothing yet' })).toBeTruthy();
    expect(screen.getByTestId('icon').getAttribute('aria-hidden')).toBe('true');
  });

  it('no note, no icon: nothing extra drawn', () => {
    const { container } = render(<EmptyState title="Empty">Body</EmptyState>);
    expect(container.querySelectorAll('[aria-hidden]')).toHaveLength(0);
    expect(screen.getByRole('region', { name: 'Empty' }).children).toHaveLength(2);
  });

  it('framed: a 1.5px dashed frame in the dashed-frame colour; unframed: none', () => {
    const { unmount } = render(<EmptyState title="Framed">Body</EmptyState>);
    const framed = screen.getByRole('region', { name: 'Framed' }).className.split(/\s+/);
    expect(framed).toEqual(expect.arrayContaining(['border-[1.5px]', 'border-dashed', 'border-border-dashed']));
    unmount();
    render(
      <EmptyState title="Plain" framed={false}>
        Body
      </EmptyState>,
    );
    expect(screen.getByRole('region', { name: 'Plain' }).className).not.toMatch(/border-dashed/);
  });

  it('framed: the title 15/18 semibold, the design\'s prompt title; unframed: 14px', () => {
    const { unmount } = render(<EmptyState title="Framed">Body</EmptyState>);
    expect(screen.getByRole('heading', { name: 'Framed' }).className.split(/\s+/)).toEqual(expect.arrayContaining(['text-heading', 'font-semibold']));
    unmount();
    render(<EmptyState title="Plain" framed={false}>Body</EmptyState>);
    expect(screen.getByRole('heading', { name: 'Plain' }).className.split(/\s+/)).toContain('text-body');
  });
});
