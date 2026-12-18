/**
 * The sidebar's toggle: an icon button named "Toggle Sidebar", the name
 * shown as a tooltip on focus, and a click that opens and closes the
 * sidebar.
 */
import { act, fireEvent, render, screen } from '@testing-library/react';
import { installDomShims } from '../testing/dom';
import { Sidebar, SidebarProvider, SidebarTrigger } from './sidebar';

installDomShims();

function Harness() {
  return (
    <SidebarProvider>
      <Sidebar collapsible="icon">nav</Sidebar>
      <SidebarTrigger />
    </SidebarProvider>
  );
}

const sidebarState = (container: HTMLElement) => container.querySelector('[data-slot="sidebar"][data-state]')?.getAttribute('data-state');

describe('SidebarTrigger', () => {
  it('is an icon button: named, nothing written, its name shown as a tooltip on focus', async () => {
    render(<Harness />);
    const button = screen.getByRole('button', { name: 'Toggle Sidebar' });
    expect(button.textContent).toBe('');
    act(() => button.focus());
    expect((await screen.findByRole('tooltip')).textContent).toBe('Toggle Sidebar');
  });

  it('opens and closes the sidebar', () => {
    const { container } = render(<Harness />);
    const button = screen.getByRole('button', { name: 'Toggle Sidebar' });
    expect(sidebarState(container)).toBe('expanded');
    fireEvent.click(button);
    expect(sidebarState(container)).toBe('collapsed');
    fireEvent.click(button);
    expect(sidebarState(container)).toBe('expanded');
  });
});
