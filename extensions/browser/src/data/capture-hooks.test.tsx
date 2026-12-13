import { act, render, screen } from '@testing-library/react';
import { activeToken } from '../hint';
import { COMPLETION_DEBOUNCE_MS, CONNECTION_TTL_MS, useCompletions, useConnection, useIsOwner } from './capture-hooks';
import { DataProvider } from './provider';
import { fakeSource, type FakeSource } from './testing/fake-source';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function Health() {
  const c = useConnection();
  return <p data-testid="health">{c.supported ? (c.data ?? 'checking') : 'none'}</p>;
}

function Owner() {
  return <p data-testid="owner">{String(useIsOwner())}</p>;
}

function Completions({ text }: { text: string }) {
  const items = useCompletions(activeToken(text, text.length));
  return <p data-testid="items">{items.map((i) => `${i.value}${i.count ? `(${i.count})` : ''}`).join(' ')}</p>;
}

/** Advance fake time, then let promises and react-query's batched notifications settle. */
async function tick(ms = 0) {
  await act(async () => void jest.advanceTimersByTime(ms));
  for (let i = 0; i < 5; i++) await act(async () => void jest.advanceTimersByTime(1));
}

beforeEach(() => jest.useFakeTimers());
afterEach(() => jest.useRealTimers());

describe('useConnection', () => {
  it('tests once per 30 s, however often a view mounts', async () => {
    const source: FakeSource = fakeSource({ connection: 'connected' });
    const { rerender, unmount } = render(
      <DataProvider source={source}>
        <Health />
      </DataProvider>,
    );
    await tick();
    expect(screen.getByTestId('health').textContent).toBe('connected');
    rerender(
      <DataProvider source={source}>
        <Health key="again" />
      </DataProvider>,
    );
    await tick(CONNECTION_TTL_MS - 1000);
    expect(source.calls.filter((c) => c === 'connection.test')).toHaveLength(1);
    rerender(
      <DataProvider source={source}>
        <Health key="later" />
      </DataProvider>,
    );
    await tick(2000);
    rerender(
      <DataProvider source={source}>
        <Health key="last" />
      </DataProvider>,
    );
    await tick();
    expect(source.calls.filter((c) => c === 'connection.test')).toHaveLength(2);
    unmount();
  });

  it('is unsupported when the source has no test', async () => {
    render(
      <DataProvider source={fakeSource()}>
        <Health />
      </DataProvider>,
    );
    await tick();
    expect(screen.getByTestId('health').textContent).toBe('none');
  });
});

describe('useIsOwner', () => {
  it.each([
    ['the owner', { owner: true }, 'true'],
    ['another principal', { owner: false }, 'false'],
    ['a source that cannot tell', {}, 'false'],
  ])('%s', async (_, data, shown) => {
    render(
      <DataProvider source={fakeSource(data)}>
        <Owner />
      </DataProvider>,
    );
    await tick();
    expect(screen.getByTestId('owner').textContent).toBe(shown);
  });
});

describe('useCompletions', () => {
  const data = {
    tags: [
      { label: 'golang', count: 3 },
      { label: 'go', count: 9 },
      { label: 'two words', count: 5 },
    ],
    mentionable: [{ slug: 'project.ctxt', title: 'ctxt' }],
  };

  function mount(source: FakeSource, text: string) {
    return render(
      <DataProvider source={source}>
        <Completions text={text} />
      </DataProvider>,
    );
  }

  it('asks after the typing pause, ranks prefix-first and drops labels with spaces', async () => {
    const source = fakeSource(data);
    mount(source, 'about #go');
    await act(async () => void jest.advanceTimersByTime(COMPLETION_DEBOUNCE_MS - 1));
    expect(source.calls).toEqual([]);
    await tick(1);
    expect(source.calls).toEqual(['suggest.tags go 8']);
    expect(screen.getByTestId('items').textContent).toBe('#go(9) #golang(3)');
  });

  it('completes mentions from entities', async () => {
    mount(fakeSource(data), '@proj');
    await tick(COMPLETION_DEBOUNCE_MS);
    await tick();
    expect(screen.getByTestId('items').textContent).toBe('@project.ctxt');
  });

  it('one request per prefix: the cache answers it again', async () => {
    const source = fakeSource(data);
    const { rerender } = mount(source, '#go');
    await tick(COMPLETION_DEBOUNCE_MS);
    await tick();
    for (const text of ['#gol', '#go']) {
      rerender(
        <DataProvider source={source}>
          <Completions text={text} />
        </DataProvider>,
      );
      await tick(COMPLETION_DEBOUNCE_MS);
      await tick();
    }
    expect(source.calls).toEqual(['suggest.tags go 8', 'suggest.tags gol 8']);
  });

  it('nothing without a token, without a completion source, or after an escaped @', async () => {
    const source = fakeSource(data);
    mount(source, 'plain words \\@x');
    mount(fakeSource(), '#go');
    await tick(COMPLETION_DEBOUNCE_MS);
    await tick();
    expect(source.calls).toEqual([]);
    for (const el of screen.getAllByTestId('items')) expect(el.textContent).toBe('');
  });
});
