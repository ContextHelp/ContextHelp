import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { fakeSource, object, type FakeData } from '../../data/testing/fake-source';
import { installDomShims } from '../../ui/testing/dom';
import { memoryRouteStore, memorySwitcherStore } from '../../worker/testing/navigator';
import { Sidebar } from './Sidebar';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
installDomShims();

jest.mock('../../settings', () => ({
  BUILD: { mode: 'production', badge: '', serverUrl: 'https://ctxt.example.test' },
}));

const PROFILES = [
  { slug: 'personal', description: '', tags: [], default: true },
  { slug: 'work', description: '', tags: [], default: false },
  { slug: 'research', description: '', tags: [], default: false },
];

const flush = () => new Promise((r) => setTimeout(r, 0));

function setup(data: FakeData = {}, opts: { windowId?: number; shortcut?: string } = {}) {
  const source = fakeSource({ profiles: PROFILES, connection: 'connected', activeProfile: 'personal', server: 'ctxt.example.test', ...data });
  const routes = memoryRouteStore();
  const switcher = memorySwitcherStore();
  const view = (s = source) => (
    <Sidebar
      source={s}
      routes={routes}
      switcher={switcher}
      windowId={opts.windowId ?? 3}
      shortcut={opts.shortcut}
      options={(close) => (
        <>
          <button type="button" onClick={close}>
            Back
          </button>
          <p>options view</p>
        </>
      )}
      home={<p>capture form</p>}
    />
  );
  const r = render(view());
  return { source, routes, switcher, ...r, view };
}

const trigger = () => screen.getByRole('button', { name: /^Saving to / });
/** What the footer's target reads: "server › profile". */
const label = () => trigger().querySelectorAll('[data-slot="saving-to-line"]')[1]?.textContent ?? '';
const pill = () => within(screen.getByRole('banner')).getByRole('status');
/** The pill as seen: the hidden words for screen readers left out. */
const shown = () => Array.from(pill().querySelectorAll(':scope > span:not(.sr-only)')).map((e) => e.textContent).join('');

async function ready() {
  await waitFor(() => expect(label()).toBe('ctxt.example.test › personal'));
}

/** jsdom has no PointerEvent: Radix opens the menu from the trigger's keyboard path, as a click on it does. */
function openByClick() {
  fireEvent.keyDown(trigger(), { key: 'Enter' });
  return screen.getByRole('menu');
}

describe('sidebar header: on every screen', () => {
  it('shows the mark, the server pill and the settings gear over the start view', async () => {
    setup();
    await ready();
    expect(screen.getByText('capture form')).toBeTruthy();
    const header = screen.getByRole('banner');
    expect(within(header).getByRole('img', { name: 'ctxt' }).textContent).toBe('c');
    await waitFor(() => expect(shown()).toBe('ctxt.example.testonline'));
    expect(pill().querySelector('[data-health="ok"]')).toBeTruthy();
    // Read out whole on each change: the server with its state.
    expect(pill().getAttribute('aria-atomic')).toBe('true');
    expect(pill().getAttribute('aria-label')).toBeNull();
    expect(pill().textContent).toBe('Server ctxt.example.test, online');
    // The full server name on hover: a long one is cut with an ellipsis.
    expect(within(pill()).getByText('ctxt.example.test').getAttribute('title')).toBe('ctxt.example.test');
    expect(within(pill()).getByText('ctxt.example.test').className).toContain('truncate');
    expect(within(header).getByRole('button', { name: 'Settings' })).toBeTruthy();
    // Nothing about the target up here: the footer carries it.
    expect(within(header).queryByRole('button', { name: /^Saving to/ })).toBeNull();
  });

  it('the gear: a 28px face with the 1px line and no fill at rest', async () => {
    setup();
    await ready();
    const gear = within(screen.getByRole('banner')).getByRole('button', { name: 'Settings' });
    expect(gear.getAttribute('data-variant')).toBe('hollow');
    const face = gear.querySelector('[data-slot="icon-button-face"]')!.className.split(/\s+/);
    expect(face).toEqual(expect.arrayContaining(['size-7', 'border', 'border-border', 'bg-transparent']));
  });

  it("the gear's glyph: the design's circle with eight rays", async () => {
    setup();
    await ready();
    const svg = within(screen.getByRole('banner')).getByRole('button', { name: 'Settings' }).querySelector('svg')!;
    const circle = svg.querySelector('circle')!;
    expect([circle.getAttribute('cx'), circle.getAttribute('cy'), circle.getAttribute('r')]).toEqual(['12', '12', '3']);
    expect(Array.from(svg.querySelectorAll('path'), (p) => p.getAttribute('d'))).toEqual([
      'M12 2v3M12 19v3M2 12h3M19 12h3M4.9 4.9l2.1 2.1M17 17l2.1 2.1M19.1 4.9L17 7M7 17l-2.1 2.1',
    ]);
    expect(svg.getAttribute('stroke-width')).toBe('2');
    expect(svg.getAttribute('class')).toContain('size-[15px]');
  });

  it('the gear opens settings in place of the view', async () => {
    setup();
    await ready();
    fireEvent.click(screen.getByRole('button', { name: 'Settings' }));
    expect(screen.getByText('options view')).toBeTruthy();
    expect(screen.queryByText('capture form')).toBeNull();
  });

  it('stays over a route view', async () => {
    const w = setup({ objects: [object('o1', { summaries: ['First object'] })] });
    await ready();
    await act(async () => {
      await flush();
      await w.routes.set({ path: '/objects/o1', windowId: 3 });
    });
    expect(await screen.findByRole('heading', { name: 'First object' })).toBeTruthy();
    expect(shown()).toBe('ctxt.example.testonline');
  });

  it('while the test runs, connecting', async () => {
    let answer: (s: 'connected') => void = () => {};
    const source = fakeSource({ profiles: PROFILES, activeProfile: 'personal', server: 'ctxt.example.test' });
    source.connection = { test: () => new Promise((r) => (answer = r)) };
    render(<Sidebar source={source} routes={memoryRouteStore()} switcher={memorySwitcherStore()} windowId={3} options={() => null} home={<p>capture form</p>} />);
    await waitFor(() => expect(shown()).toBe('ctxt.example.testconnecting…'));
    expect(pill().querySelector('[data-health="pending"]')).toBeTruthy();
    await act(async () => answer('connected'));
    await waitFor(() => expect(shown()).toBe('ctxt.example.testonline'));
  });

  it('with no server saved, says so', async () => {
    setup({ server: null, connection: undefined });
    await waitFor(() => expect(shown()).toBe('No server'));
  });

  it('a server saved but not named: connection unknown, never "No server"', async () => {
    setup({ server: null, serverUnknown: true });
    await waitFor(() => expect(shown()).toBe('connection unknown'));
    expect(pill().querySelector('[data-health="unknown"]')).toBeTruthy();
    expect(pill().getAttribute('data-tone')).toBe('neutral');
    expect(pill().textContent).toBe('Server connection unknown');
  });

  it('the session cannot be read: connection unknown, never "No server"', async () => {
    setup({ failing: { 'session.get': new Error('worker gone') } });
    await waitFor(() => expect(shown()).toBe('connection unknown'), { timeout: 3000 });
    expect(pill().querySelector('[data-health="unknown"]')).toBeTruthy();
  });

  it('with no connection test, the server alone, its health unknown', async () => {
    setup({ connection: undefined });
    await waitFor(() => expect(shown()).toBe('ctxt.example.test'));
    expect(pill().querySelector('[data-health="unknown"]')).toBeTruthy();
    expect(pill().textContent).toBe('Server ctxt.example.test, connection unknown');
  });

  it.each([
    ['unreachable', 'unreachable', 'Cannot reach the server.'],
    ['unauthorized', 'token rejected', 'The server rejected the API token.'],
    ['no-access', 'no access', 'This extension is not allowed to access the server.'],
    ['error', 'server error', 'The server answered with an error.'],
  ] as const)('%s: the pill says so in the error colours, with a way to options', async (connection, state, fix) => {
    setup({ connection });
    await waitFor(() => expect(shown()).toBe(`ctxt.example.test${state}`));
    expect(pill().getAttribute('data-tone')).toBe('error');
    expect(pill().querySelector('[data-health="error"]')).toBeTruthy();
    expect(within(pill()).getByText(state).className).toContain('text-destructive');
    expect(screen.getByText(fix)).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Open settings' }));
    expect(screen.getByText('options view')).toBeTruthy();
  });
});

describe('sidebar header: the connection alert button', () => {
  it.each(['unreachable', 'unauthorized'] as const)(
    '%s: Open settings is the red notice button, outlined in red with red text on the alert fill, never neutral or white',
    async (connection) => {
      setup({ connection });
      const open = await screen.findByRole('button', { name: 'Open settings' });
      expect(open.textContent).toBe('Open settings');
      expect(open.getAttribute('data-variant')).toBe('error');
      const classes = open.className.split(/\s+/);
      expect(classes).toEqual(expect.arrayContaining(['border', 'border-destructive', 'bg-transparent', 'text-destructive']));
      expect(classes).not.toContain('bg-secondary');
      expect(classes).not.toContain('text-secondary-foreground');
      expect(classes).not.toContain('border-border');
    },
  );
});

describe('sidebar header: the connection is tested again', () => {
  it('when options close: a token fixed there clears "token rejected" on Back', async () => {
    const w = setup({ connection: 'unauthorized' });
    await waitFor(() => expect(shown()).toBe('ctxt.example.testtoken rejected'));
    fireEvent.click(screen.getByRole('button', { name: 'Open settings' }));
    w.source.connection = { test: async () => 'connected' };
    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    await waitFor(() => expect(shown()).toBe('ctxt.example.testonline'));
    expect(screen.queryByText('The server rejected the API token.')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Open settings' })).toBeNull();
  });

  it('when settings change elsewhere: a token fixed on the options page clears "token rejected"', async () => {
    const w = setup({ connection: 'unauthorized' });
    await waitFor(() => expect(shown()).toBe('ctxt.example.testtoken rejected'));
    w.source.connection = { test: async () => 'connected' };
    act(() => w.source.emit({ kind: 'session' }));
    await waitFor(() => expect(shown()).toBe('ctxt.example.testonline'));
  });

  it("when the saved server changes: the new host with the new server's state", async () => {
    const w = setup({ connection: 'connected' });
    await waitFor(() => expect(shown()).toBe('ctxt.example.testonline'));
    const get = w.source.session.get;
    w.source.session.get = async () => ({ ...(await get()), server: 'other.example.test' });
    let answer: (s: 'unreachable') => void = () => {};
    w.source.connection = { test: () => new Promise((r) => (answer = r)) };
    act(() => w.source.emit({ kind: 'session' }));
    // Never the new host with the old server's answer: the new one is tested first.
    await waitFor(() => expect(shown()).toBe('other.example.testconnecting…'));
    await act(async () => answer('unreachable'));
    await waitFor(() => expect(shown()).toBe('other.example.testunreachable'));
    expect(screen.getByText('Cannot reach the server.')).toBeTruthy();
  });
});

describe('sidebar header: switching', () => {
  it('a click opens the list from the profiles read; a number key picks; focus returns to the trigger', async () => {
    const w = setup();
    await ready();
    const menu = openByClick();
    expect(within(menu).getAllByRole('menuitem').map((i) => i.textContent)).toEqual([
      'personal1',
      'work2',
      'research3',
      // No default saved yet: the active one can be made the default.
      'Make default',
    ]);
    expect(w.source.calls).toContain('profiles');
    fireEvent.keyDown(menu, { key: '2' });
    await waitFor(() => expect(label()).toBe('ctxt.example.test › work'));
    expect(w.source.calls).toContain('session.setActiveProfile work');
    expect(screen.queryByRole('menu')).toBeNull();
    await waitFor(() => expect(document.activeElement).toBe(trigger()));
  });

  it('Esc closes the list without switching; focus returns to the trigger', async () => {
    const w = setup();
    await ready();
    const menu = openByClick();
    fireEvent.keyDown(menu, { key: 'Escape' });
    await waitFor(() => expect(screen.queryByRole('menu')).toBeNull());
    expect(document.activeElement).toBe(trigger());
    expect(w.source.calls.filter((c) => c.startsWith('session.setActiveProfile'))).toEqual([]);
  });

  it("the command (worker's request for this window) opens the list; the request is taken", async () => {
    const w = setup({}, { windowId: 3 });
    await ready();
    await act(async () => {
      await w.switcher.set({ windowId: 3, at: 1 });
    });
    expect(await screen.findByRole('menu')).toBeTruthy();
    expect(w.switcher.get()).toBeNull();
    fireEvent.keyDown(screen.getByRole('menu'), { key: '3' });
    await waitFor(() => expect(label()).toBe('ctxt.example.test › research'));
  });

  it('a request left before the panel loaded opens the list on load', async () => {
    const source = fakeSource({ profiles: PROFILES, connection: 'connected', activeProfile: 'personal' });
    const switcher = memorySwitcherStore();
    await switcher.set({ windowId: 3, at: 1 });
    render(
      <Sidebar
        source={source}
        routes={memoryRouteStore()}
        switcher={switcher}
        windowId={3}
        options={() => null}
        home={<p>capture form</p>}
      />,
    );
    expect(await screen.findByRole('menu')).toBeTruthy();
  });

  it("another window's request is left for it", async () => {
    const w = setup({}, { windowId: 3 });
    await ready();
    await act(async () => {
      await w.switcher.set({ windowId: 9, at: 1 });
    });
    expect(screen.queryByRole('menu')).toBeNull();
    expect(w.switcher.get()).toEqual({ windowId: 9, at: 1 });
  });

  it('the session keeps the choice: a reopened sidebar shows it', async () => {
    const w = setup();
    await ready();
    fireEvent.keyDown(openByClick(), { key: '2' });
    await waitFor(() => expect(label()).toBe('ctxt.example.test › work'));
    w.unmount();
    render(w.view());
    await waitFor(() => expect(label()).toBe('ctxt.example.test › work'));
  });

  it('marks the default; "Make default" saves the active one as the options default', async () => {
    const w = setup({ activeProfile: 'work', defaultProfile: 'personal' });
    await waitFor(() => expect(label()).toBe('ctxt.example.test › work'));
    const menu = openByClick();
    expect(within(menu).getByRole('menuitem', { name: /personal/ }).textContent).toContain('default');
    fireEvent.click(within(menu).getByRole('menuitem', { name: 'Make default' }));
    await waitFor(() => expect(w.source.calls).toContain('session.makeDefault work'));
    // Now the default: no offer to make it so again.
    await waitFor(() => expect(screen.queryByRole('menu')).toBeNull());
    expect(within(openByClick()).queryByRole('menuitem', { name: 'Make default' })).toBeNull();
  });

  it('the profiles cannot be read: the list says so, never "No profiles"; the target stays', async () => {
    setup({ failing: { profiles: new Error('server down') } });
    await waitFor(() => expect(label()).toBe('ctxt.example.test › personal'), { timeout: 3000 });
    const menu = openByClick();
    const item = within(menu).getByRole('menuitem', { name: "Could not load the server's profiles" });
    expect(item.getAttribute('aria-disabled')).toBe('true');
    expect(within(menu).queryByText('No profiles on this server')).toBeNull();
  });

  it('no "Make default" when the source cannot save one', async () => {
    setup({ activeProfile: 'work', defaultProfile: 'personal', unsupported: ['session.makeDefault'] });
    await waitFor(() => expect(label()).toBe('ctxt.example.test › work'));
    expect(within(openByClick()).queryByRole('menuitem', { name: 'Make default' })).toBeNull();
  });
});

describe('sidebar header: refetch with the profile', () => {
  it('search and this page are read again with the new profile', async () => {
    const w = setup({
      results: { personal: [object('a')], work: [object('b', { summaries: ['From work'] })] },
      page: { url: 'https://example.com/post', title: 'P', total: 1, object: object('p1') },
    });
    await ready();
    await act(async () => {
      await flush();
      await w.routes.set({ path: '/browse?q=ml', windowId: 3 });
    });
    await waitFor(() => expect(w.source.calls).toContain('search ml profile=personal cursor='));
    // The switcher lives in Capture's footer: the command brings it up from any view.
    await act(async () => {
      await w.switcher.set({ windowId: 3, at: 1 });
    });
    fireEvent.keyDown(await screen.findByRole('menu'), { key: '2' });
    await waitFor(() => expect(label()).toBe('ctxt.example.test › work'));
    await act(async () => {
      await w.routes.set({ path: '/browse?q=ml', windowId: 3 });
    });
    await waitFor(() => expect(w.source.calls).toContain('search ml profile=work cursor='));
    expect(await screen.findByText('From work')).toBeTruthy();

    await act(async () => {
      await w.routes.set({ path: '/page', windowId: 3 });
    });
    await waitFor(() => expect(w.source.calls).toContain('thisPage.view profile=work'));
  });
});
