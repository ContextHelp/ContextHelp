/**
 * The sidebar's pending captures: the page's pending captures with ×
 * and Discard all, carry-over chips applied to all, and the footer naming
 * the target profile beside "Capture N". Reads and writes go through the
 * data layer's source (the worker's pending service in the extension).
 */
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { useSession } from '../../../data/hooks';
import { DataProvider } from '../../../data/provider';
import { fakeSource, type FakeData } from '../../../data/testing/fake-source';
import type { PrefixRequest, SuggestAnswer } from '../../../assist/suggest';
import type { PendingView } from '../../../services/pending';
import { installDomShims } from '../../../ui/testing/dom';
import { ActivePending, Pending } from './Pending';

installDomShims();

const view = (extra: Partial<PendingView> = {}): PendingView => ({
  sittingId: 'sit-1',
  profile: 'work',
  carry: { hints: [], mentions: [] },
  captures: [
    { id: 'c1', kind: 'selection', title: 'A post', quote: 'first quote', stance: 'agree' },
    { id: 'c2', kind: 'selection', title: 'A post', quote: 'second quote' },
    { id: 'c3', kind: 'selection', title: 'A post', quote: 'third quote', stance: 'disagree', note: 'why' },
  ],
  embedding: null,
  ...extra,
});

function mount(data: FakeData, suggest?: { prefix(r: PrefixRequest): Promise<SuggestAnswer | null> }) {
  const source = fakeSource(data);
  const r = render(
    <DataProvider source={source}>
      <Pending tabId={4} suggest={suggest} />
    </DataProvider>,
  );
  return { source, ...r };
}

const list = () => screen.findByRole('list', { name: 'Pending captures' });
const footer = () => screen.getByText(/pending$/).closest('[data-slot="card-footer"]') as HTMLElement;

describe('pending captures in the sidebar', () => {
  it('lists the page pending captures, not sent yet, with stance and note, and the footer target', async () => {
    const { source } = mount({ pending: view() });
    expect(await screen.findByRole('heading', { name: 'Pending · not sent yet' })).toBeTruthy();
    const items = within(await list()).getAllByRole('listitem');
    expect(items.map((li) => li.textContent)).toEqual([
      expect.stringContaining('first quote'),
      expect.stringContaining('second quote'),
      expect.stringContaining('third quote'),
    ]);
    expect(within(items[0]).getByText('Agree')).toBeTruthy();
    expect(within(items[2]).getByText('why')).toBeTruthy();
    expect(footer().textContent).toContain('into work · 3 pending');
    expect(within(footer()).getByRole('button', { name: 'Capture 3' })).toBeTruthy();
    expect(source.calls).toContain('pending.forTab 4');
    expect(source.calls.filter((c) => /capture |discard/.test(c))).toEqual([]);
  });

  it('the footer names the default profile when no target profile is set', async () => {
    mount({ pending: view({ profile: '' }) });
    await list();
    expect(footer().textContent).toContain('into default profile · 3 pending');
  });

  it('× removes that one capture; the count follows', async () => {
    const { source } = mount({ pending: view() });
    await act(async () => {
      fireEvent.click(within(await list()).getByRole('button', { name: 'Remove "second quote"' }));
    });
    await waitFor(() => expect(within(screen.getByRole('list', { name: 'Pending captures' })).getAllByRole('listitem')).toHaveLength(2));
    // Through the pending service, so the worker also clears its mark on the page.
    expect(source.calls).toContain('pending.remove sit-1 c2');
    expect(source.calls.filter((c) => c.startsWith('captures.discard'))).toEqual([]);
    expect(within(footer()).getByRole('button', { name: 'Capture 2' })).toBeTruthy();
  });

  it('× is a neutral icon button whose tooltip says what it removes', async () => {
    mount({ pending: view() });
    const remove = within(await list()).getByRole('button', { name: 'Remove "second quote"' });
    // Removing a staged capture is not a destroy: no red.
    expect(remove.getAttribute('data-variant')).toBe('neutral');
    act(() => remove.focus());
    expect((await screen.findByRole('tooltip')).textContent).toBe('Remove "second quote"');
  });

  it('the footer names the profile the session switched to', async () => {
    const source = fakeSource({ pending: view(), activeProfile: 'work' });
    function Switch() {
      const s = useSession();
      return (
        <button type="button" onClick={() => void s.setActiveProfile('client-b')}>
          switch
        </button>
      );
    }
    render(
      <DataProvider source={source}>
        <Switch />
        <Pending tabId={4} />
      </DataProvider>,
    );
    await list();
    expect(footer().textContent).toContain('into work · 3 pending');
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'switch' }));
    });
    await waitFor(() => expect(footer().textContent).toContain('into client-b · 3 pending'));
  });

  it('Discard all leaves none, and the list goes', async () => {
    const { source } = mount({ pending: view() });
    await list();
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Discard all' }));
    });
    await waitFor(() => expect(screen.queryByRole('list', { name: 'Pending captures' })).toBeNull());
    expect(source.calls).toContain('pending.discardAll sit-1');
  });

  it('Capture 3 sends the sitting as one batch, and the list goes', async () => {
    const { source } = mount({ pending: view() });
    await list();
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Capture 3' }));
    });
    await waitFor(() => expect(screen.queryByRole('list', { name: 'Pending captures' })).toBeNull());
    expect(source.calls.filter((c) => c.startsWith('pending.capture'))).toEqual(['pending.capture sit-1']);
  });

  it('a batch past the daily limit says so and keeps the list', async () => {
    const refusal = Object.assign(new Error('Daily capture limit reached for http://kb.test: 1 of 500 left today. Nothing was sent.'), {
      name: 'LimitReached',
    });
    mount({ pending: view(), failing: { 'pending.capture': refusal } });
    await list();
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Capture 3' }));
    });
    expect((await screen.findByRole('alert')).textContent).toContain('1 of 500 left today. Nothing was sent.');
    expect(within(await list()).getAllByRole('listitem')).toHaveLength(3);
  });

  it('carry chips: added hints and mentions apply to all; a chip can be removed', async () => {
    const { source } = mount({ pending: view() });
    await list();
    const input = screen.getByRole('combobox', { name: 'Carry over' });
    await act(async () => {
      fireEvent.change(input, { target: { value: '#go @acme.widgets' } });
    });
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Add' }));
    });
    const chips = await screen.findByRole('list', { name: 'Applied to every pending capture' });
    expect(within(chips).getAllByRole('listitem').map((li) => li.textContent)).toEqual(['#go', '@acme.widgets']);
    expect(source.calls).toContain('pending.carry sit-1 #go @acme.widgets');
    await act(async () => {
      fireEvent.click(within(chips).getByRole('button', { name: 'Remove #go' }));
    });
    await waitFor(() => expect(source.calls).toContain('pending.carry sit-1 @acme.widgets'));
  });

  it('carry field completes #/@ tokens through the worker prefix lookup, for the tab (the worker reads the profile)', async () => {
    const asked: PrefixRequest[] = [];
    mount({ pending: view() }, {
      prefix: async (r) => {
        asked.push(r);
        return { rows: [{ value: '#golang', kind: 'tag', existing: true, count: 2 }], backends: { model: null, embedding: null } };
      },
    });
    await list();
    const input = screen.getByRole('combobox', { name: 'Carry over' }) as HTMLInputElement;
    fireEvent.focus(input);
    fireEvent.change(input, { target: { value: '#go', selectionStart: 3, selectionEnd: 3 } });
    input.setSelectionRange(3, 3);
    fireEvent.keyUp(input);
    await waitFor(() => expect(asked).toEqual([{ tabId: 4, sigil: '#', query: 'go' }]));
    await waitFor(() =>
      expect(screen.queryAllByRole('option').filter((o) => !o.closest('[hidden]')).map((o) => o.textContent)).toContain('#golang2'),
    );
  });

  it('closing and reopening the sidebar shows the same pending captures', async () => {
    const data: FakeData = { pending: view() };
    const first = mount(data);
    await list();
    first.unmount();
    mount(data);
    expect(within(await list()).getAllByRole('listitem')).toHaveLength(3);
  });

  it('nothing pending: nothing shown', async () => {
    const { source, container } = mount({ pending: null });
    await waitFor(() => expect(source.calls).toContain('pending.forTab 4'));
    expect(container.textContent).toBe('');
  });

  it('follows the tab the sidebar shows', async () => {
    const source = fakeSource({ pending: view() });
    const services = { activePage: async () => ({ tabId: 9, title: 'A post', url: 'https://example.com/post' }), watchActivePage: () => () => {} };
    render(
      <DataProvider source={source}>
        <ActivePending services={services} />
      </DataProvider>,
    );
    await list();
    expect(source.calls).toContain('pending.forTab 9');
  });
});

describe('the Scope block', () => {
  const items = (extra: Partial<PendingView> = {}) =>
    view({
      captures: [
        { id: 'i1', kind: 'item', title: 'Tool use in sea otters' },
        { id: 'i2', kind: 'item', title: 'Otter dens' },
      ],
      scope: { selected: 2, onPage: 12 },
      ...extra,
    });
  const scope = () => screen.findByRole('region', { name: 'Scope' });

  it('no Scope block while no list item is pending', async () => {
    mount({ pending: view() });
    await list();
    expect(screen.queryByRole('region', { name: 'Scope' })).toBeNull();
  });

  it('N selected · All M on this page; All across pages shown, not available; items listed by title', async () => {
    mount({ pending: items() });
    const s = await scope();
    expect(within(s).getByText('2 selected')).toBeTruthy();
    expect(within(s).getByRole('button', { name: 'All 12 on this page' })).toHaveProperty('disabled', false);
    expect(within(s).getByRole('button', { name: 'All across pages' })).toHaveProperty('disabled', true);
    expect(within(await list()).getAllByRole('listitem').map((li) => li.textContent)).toEqual([
      expect.stringContaining('Tool use in sea otters'),
      expect.stringContaining('Otter dens'),
    ]);
  });

  it('All M on this page asks the worker for the sitting, nothing is sent', async () => {
    const { source } = mount({ pending: items() });
    const s = await scope();
    await act(async () => {
      fireEvent.click(within(s).getByRole('button', { name: 'All 12 on this page' }));
    });
    await waitFor(() => expect(source.calls).toContain('pending.selectAllItems sit-1'));
    expect(source.calls.filter((c) => /pending\.capture /.test(c))).toEqual([]);
  });

  it('every item selected, or no count from the page: All on this page is off', async () => {
    mount({ pending: items({ scope: { selected: 12, onPage: 12 } }) });
    expect(within(await scope()).getByRole('button', { name: 'All 12 on this page' })).toHaveProperty('disabled', true);
  });

  it('no count from the page: the selected count alone, all off', async () => {
    mount({ pending: items({ scope: { selected: 2 } }) });
    const s = await scope();
    expect(within(s).getByText('2 selected')).toBeTruthy();
    expect(within(s).getByRole('button', { name: 'All on this page' })).toHaveProperty('disabled', true);
  });

  describe('more than 50 items at once ask first (spend bound)', () => {
    const many = (n: number, extra: Partial<PendingView> = {}) =>
      view({
        captures: Array.from({ length: n }, (_, i) => ({ id: `i${i}`, kind: 'item' as const, title: `Paper ${i}` })),
        embedding: 'local',
        ...extra,
      });
    const question = async () => (await screen.findByText(/items\? Each is its own ingest run/)).closest('[data-slot="alert"]') as HTMLElement;
    const asked = () => screen.queryByText(/items\? Each is its own ingest run/);

    it('Capture 50 with 50 items sends at once', async () => {
      const { source } = mount({ pending: many(50) });
      await list();
      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: 'Capture 50' }));
      });
      await waitFor(() => expect(source.calls).toContain('pending.capture sit-1'));
      expect(asked()).toBeNull();
    });

    it('Capture 51 asks with the count and the embedder; Cancel sends nothing', async () => {
      const { source } = mount({ pending: many(51) });
      await list();
      await act(async () => {
        fireEvent.click(within(footer()).getByRole('button', { name: 'Capture 51' }));
      });
      const q = await question();
      expect(q.textContent).toContain('Capture 51 items? Each is its own ingest run on the server (embedder: local).');
      expect(source.calls.filter((c) => c.startsWith('pending.capture'))).toEqual([]);
      // While asked: focus on the question, the triggers off.
      expect(document.activeElement).toBe(within(q).getByRole('button', { name: 'Cancel' }));
      expect(within(footer()).getByRole('button', { name: 'Capture 51' })).toHaveProperty('disabled', true);
      await act(async () => {
        fireEvent.click(within(q).getByRole('button', { name: 'Cancel' }));
      });
      expect(asked()).toBeNull();
      expect(source.calls.filter((c) => c.startsWith('pending.capture'))).toEqual([]);
    });

    it('Capture 51, then yes: sent with the yes', async () => {
      const { source } = mount({ pending: many(51) });
      await list();
      await act(async () => {
        fireEvent.click(within(footer()).getByRole('button', { name: 'Capture 51' }));
      });
      await act(async () => {
        fireEvent.click(within(await question()).getByRole('button', { name: 'Capture 51' }));
      });
      await waitFor(() => expect(source.calls).toContain('pending.capture sit-1 confirmed'));
    });

    it('only items count: 50 items and other captures send at once', async () => {
      const pending = many(50);
      pending.captures.push({ id: 'c1', kind: 'selection', title: 'A post', quote: 'a quote' });
      const { source } = mount({ pending });
      await list();
      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: 'Capture 51' }));
      });
      await waitFor(() => expect(source.calls).toContain('pending.capture sit-1'));
    });

    it('an embedder the worker has not learnt is shown as not known', async () => {
      mount({ pending: many(51, { embedding: null }) });
      await list();
      await act(async () => {
        fireEvent.click(within(footer()).getByRole('button', { name: 'Capture 51' }));
      });
      expect((await question()).textContent).toContain('(embedder: not known)');
    });

    it('All 50 on this page asks the worker at once', async () => {
      const { source } = mount({ pending: many(1, { scope: { selected: 1, onPage: 50 } }) });
      await act(async () => {
        fireEvent.click(within(await scope()).getByRole('button', { name: 'All 50 on this page' }));
      });
      await waitFor(() => expect(source.calls).toContain('pending.selectAllItems sit-1'));
      expect(asked()).toBeNull();
    });

    it('All 51 on this page asks first with the count and the embedder; yes tells the worker', async () => {
      const { source } = mount({ pending: many(1, { scope: { selected: 1, onPage: 51 } }) });
      await act(async () => {
        fireEvent.click(within(await scope()).getByRole('button', { name: 'All 51 on this page' }));
      });
      const q = await question();
      expect(q.textContent).toContain('Select 51 items? Each is its own ingest run on the server (embedder: local).');
      expect(source.calls.filter((c) => c.startsWith('pending.selectAllItems'))).toEqual([]);
      expect(within(await scope()).getByRole('button', { name: 'All 51 on this page' })).toHaveProperty('disabled', true);
      await act(async () => {
        fireEvent.click(within(q).getByRole('button', { name: 'Select 51' }));
      });
      await waitFor(() => expect(source.calls).toContain('pending.selectAllItems sit-1 confirmed'));
    });
  });
});

