import { act, render, screen } from '@testing-library/react';
import { CONNECTION_TTL_MS, useConnection, useIsOwner } from './capture-hooks';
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

  it('keeps a test per server address, not per name: a new server under the same name never shows the old answer', async () => {
    const data: Parameters<typeof fakeSource>[0] = { connection: 'connected', server: 'Home', serverOrigin: 'https://a.example.test' };
    const source = fakeSource(data);
    render(
      <DataProvider source={source}>
        <Health />
      </DataProvider>,
    );
    await tick();
    expect(screen.getByTestId('health').textContent).toBe('connected');
    data.serverOrigin = 'https://b.example.test';
    source.connection = { test: () => new Promise(() => undefined) };
    act(() => source.emit({ kind: 'session' }));
    await tick();
    expect(screen.getByTestId('health').textContent).toBe('checking');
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
