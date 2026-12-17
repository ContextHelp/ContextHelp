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
  const source = fakeSource({ profiles: PROFILES, connection: 'connected', activeProfile: 'personal', ...data });
  const routes = memoryRouteStore();
  const switcher = memorySwitcherStore();
  const view = (s = source) => (
    <Sidebar
      source={s}
      routes={routes}
      switcher={switcher}
      windowId={opts.windowId ?? 3}
      shortcut={opts.shortcut}
      options={<p>options view</p>}
      home={<p>capture form</p>}
    />
  );
  const r = render(view());
  return { source, routes, switcher, ...r, view };
}

const trigger = () => screen.getByRole('button', { name: /^Profile:/ });
const label = () => trigger().getAttribute('aria-label') ?? '';

async function ready() {
  await waitFor(() => expect(label()).toMatch(/^Profile: personal\. Connected$/));
}

/** jsdom has no PointerEvent: Radix opens the menu from the trigger's keyboard path, as a click on it does. */
function openByClick() {
  fireEvent.keyDown(trigger(), { key: 'Enter' });
  return screen.getByRole('menu');
}

describe('sidebar header: on every screen', () => {
  it('shows initial, name, chevron, the shortcut hint and the health dot over the start view', async () => {
    setup({}, { shortcut: '⌥⇧P' });
    await ready();
    expect(screen.getByText('capture form')).toBeTruthy();
    const t = trigger();
    expect(within(t).getByText('P')).toBeTruthy();
    expect(within(t).getByText('personal')).toBeTruthy();
    expect(within(t).getByText('⌥⇧P')).toBeTruthy();
    expect(t.querySelector('[data-health="ok"]')).toBeTruthy();
    expect(t.querySelector('svg.lucide-chevron-down')).toBeTruthy();
  });

  it('shows no shortcut hint when the browser has none assigned', async () => {
    setup({}, { shortcut: '' });
    await ready();
    expect(within(trigger()).queryByText('⌥⇧P')).toBeNull();
  });

  it('stays over a route view', async () => {
    const w = setup({ objects: [object('o1', { summaries: ['First object'] })] });
    await ready();
    await act(async () => {
      await flush();
      await w.routes.set({ path: '/objects/o1', windowId: 3 });
    });
    expect(await screen.findByRole('heading', { name: 'First object' })).toBeTruthy();
    expect(label()).toMatch(/^Profile: personal\./);
  });

  it.each([
    ['unreachable', 'Server unreachable', 'Cannot reach the server.'],
    ['unauthorized', 'Not authorized', 'The server rejected the API token.'],
    ['no-access', 'No access to the server', 'This extension is not allowed to access the server.'],
    ['error', 'Server error', 'The server answered with an error.'],
  ] as const)('%s: says so, with a way to options', async (connection, health, fix) => {
    setup({ connection });
    await waitFor(() => expect(label()).toContain(health));
    expect(screen.getByText(fix)).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Open options' }));
    expect(screen.getByText('options view')).toBeTruthy();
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
    await waitFor(() => expect(label()).toMatch(/^Profile: work\./));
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
    await waitFor(() => expect(label()).toMatch(/^Profile: research\./));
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
        options={null}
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
    await waitFor(() => expect(label()).toMatch(/^Profile: work\./));
    w.unmount();
    render(w.view());
    await waitFor(() => expect(label()).toMatch(/^Profile: work\./));
  });

  it('marks the default; "Make default" saves the active one as the options default', async () => {
    const w = setup({ activeProfile: 'work', defaultProfile: 'personal' });
    await waitFor(() => expect(label()).toMatch(/^Profile: work\./));
    const menu = openByClick();
    expect(within(menu).getByRole('menuitem', { name: /personal/ }).textContent).toContain('default');
    fireEvent.click(within(menu).getByRole('menuitem', { name: 'Make default' }));
    await waitFor(() => expect(w.source.calls).toContain('session.makeDefault work'));
    // Now the default: no offer to make it so again.
    await waitFor(() => expect(screen.queryByRole('menu')).toBeNull());
    expect(within(openByClick()).queryByRole('menuitem', { name: 'Make default' })).toBeNull();
  });

  it('no "Make default" when the source cannot save one', async () => {
    setup({ activeProfile: 'work', defaultProfile: 'personal', unsupported: ['session.makeDefault'] });
    await waitFor(() => expect(label()).toMatch(/^Profile: work\./));
    expect(within(openByClick()).queryByRole('menuitem', { name: 'Make default' })).toBeNull();
  });
});

describe('sidebar header: refetch with the profile', () => {
  it('search and this page are read again with the new profile', async () => {
    const w = setup({
      results: { personal: [object('a')], work: [object('b', { summaries: ['From work'] })] },
      page: { title: 'P', total: 1, object: object('p1') },
    });
    await ready();
    await act(async () => {
      await flush();
      await w.routes.set({ path: '/browse?q=ml', windowId: 3 });
    });
    await waitFor(() => expect(w.source.calls).toContain('search ml profile=personal cursor='));
    fireEvent.keyDown(openByClick(), { key: '2' });
    await waitFor(() => expect(w.source.calls).toContain('search ml profile=work cursor='));
    expect(await screen.findByText('From work')).toBeTruthy();

    await act(async () => {
      await w.routes.set({ path: '/page', windowId: 3 });
    });
    await waitFor(() => expect(w.source.calls).toContain('thisPage.view profile=work'));
    fireEvent.keyDown(openByClick(), { key: '3' });
    await waitFor(() => expect(w.source.calls).toContain('thisPage.view profile=research'));
  });
});
