import { act, render, screen } from '@testing-library/react';
import { fakeSource } from '../../data/testing/fake-source';
import { memoryRouteStore, memorySwitcherStore } from '../../worker/testing/navigator';
import { RenderErrorBoundary, renderErrorText } from './RenderError';
import { Sidebar } from './Sidebar';

jest.mock('../../settings', () => ({
  BUILD: { mode: 'production', badge: '', serverUrl: 'https://ctxt.example.test' },
}));

function Throws({ error }: { error: unknown }): never {
  throw error;
}

// React reports a caught render error on console.error too; keep the run quiet
// and look at the boundary's own line.
let consoleError: jest.SpyInstance;
beforeEach(() => {
  consoleError = jest.spyOn(console, 'error').mockImplementation(() => undefined);
});
afterEach(() => consoleError.mockRestore());

const ownLogs = () => consoleError.mock.calls.filter(([first]) => first === 'panel: render:');

describe('render error boundary', () => {
  it('shows the error view with the message and a reload control instead of a blank panel', () => {
    const reload = jest.fn();
    render(
      <RenderErrorBoundary reload={reload}>
        <Throws error={new TypeError('e.startsWith is not a function')} />
      </RenderErrorBoundary>,
    );
    const alert = screen.getByRole('alert');
    expect(alert.textContent).toContain('The panel could not show this view.');
    expect(alert.textContent).toContain('e.startsWith is not a function');
    act(() => screen.getByRole('button', { name: 'Reload' }).click());
    expect(reload).toHaveBeenCalledTimes(1);
  });

  it('logs the error once through the console, with the shown text', () => {
    render(
      <RenderErrorBoundary reload={() => undefined}>
        <Throws error={new Error('boom')} />
      </RenderErrorBoundary>,
    );
    expect(ownLogs()).toHaveLength(1);
    expect(ownLogs()[0][1]).toBe('Error: boom');
  });

  it('renders its children while nothing throws', () => {
    render(
      <RenderErrorBoundary reload={() => undefined}>
        <p>fine</p>
      </RenderErrorBoundary>,
    );
    expect(screen.getByText('fine')).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
  });
});

describe('render error text', () => {
  it('drops credentials, query and fragment from URLs and redacts tokens', () => {
    const text = renderErrorText(
      new Error('fetch https://ada:s3cret@ctxt.example.test/api/v1/objects/o1?token=abc#x failed, Bearer abcdefghijklmnopqrstuvwxyz0123'),
    );
    expect(text).toContain('https://ctxt.example.test/api/v1/objects/o1');
    expect(text).not.toMatch(/s3cret|ada:|token=abc|#x|abcdefghijklmnopqrstuvwxyz0123/);
  });

  it('says something went wrong for a throw without a message, and cuts a long one', () => {
    expect(renderErrorText(undefined)).toBe('Something went wrong. Reload to try again.');
    expect(renderErrorText('plain')).toBe('plain');
    expect(renderErrorText(new Error('x'.repeat(1000))).length).toBeLessThanOrEqual(301);
  });
});

describe('sidebar', () => {
  it('a view that throws shows the error view, never a blank panel', () => {
    render(
      <Sidebar
        source={fakeSource()}
        routes={memoryRouteStore()}
        switcher={memorySwitcherStore()}
        openOptions={() => undefined}
        windowId={3}
        home={<Throws error={new TypeError('e.startsWith is not a function')} />}
      />,
    );
    expect(screen.getByRole('alert').textContent).toContain('e.startsWith is not a function');
    expect(screen.getByRole('button', { name: 'Reload' })).toBeTruthy();
  });
});
