import { act, render, screen, waitFor } from '@testing-library/react';
import type { ReactNode } from 'react';
import type { EventFeed, RelayedEvent } from './events';
import { useCaptures, useEntity, useJobs, useList, useObject, useProfiles, useSearch, useSession } from './hooks';
import { DataProvider } from './provider';
import { createRpcSource } from './rpc-source';
import { fakeSource, object, type FakeSource } from './testing/fake-source';
import type { Job } from '../api/types';

/** A feed the test drives by hand; counts subscribers like a real one. */
function manualFeed(): EventFeed & { push(e: RelayedEvent): void; subscribers(): number } {
  const ls = new Set<(e: RelayedEvent) => void>();
  return {
    subscribe: (l) => (ls.add(l), () => void ls.delete(l)),
    push: (e) => ls.forEach((l) => l(e)),
    subscribers: () => ls.size,
  };
}

function Search({ q, testId }: { q: string; testId: string }) {
  const r = useSearch(q);
  return <p data-testid={testId}>{r.isLoading ? 'loading' : (r.data ?? []).map((o) => o.id).join(',')}</p>;
}

function wrap(source: FakeSource, children: ReactNode, events?: EventFeed) {
  return (
    <DataProvider source={source} events={events}>
      {children}
    </DataProvider>
  );
}

describe('useSearch', () => {
  it('searches in the session profile and keys the cache by it', async () => {
    const source = fakeSource({
      activeProfile: 'work',
      results: { work: [object('w1')], research: [object('r1')] },
    });
    function Switch() {
      const s = useSession();
      return <button onClick={() => void s.setActiveProfile('research')}>switch</button>;
    }
    render(wrap(source, <><Search q="go" testId="out" /><Switch /></>));
    await waitFor(() => expect(screen.getByTestId('out').textContent).toBe('w1'));
    act(() => screen.getByText('switch').click());
    await waitFor(() => expect(screen.getByTestId('out').textContent).toBe('r1'));
    expect(source.calls.filter((c) => c.startsWith('search'))).toEqual([
      'search go profile=work cursor=',
      'search go profile=research cursor=',
    ]);
  });

  it('waits for the session before searching, and skips an empty query', async () => {
    const source = fakeSource({ activeProfile: 'work' });
    render(wrap(source, <><Search q="" testId="a" /><Search q="x" testId="b" /></>));
    await waitFor(() => expect(source.calls).toContain('search x profile=work cursor='));
    expect(source.calls.filter((c) => c.startsWith('search'))).toHaveLength(1);
    expect(source.calls.indexOf('session.get')).toBeLessThan(source.calls.indexOf('search x profile=work cursor='));
  });

  it('pages by cursor', async () => {
    const source = fakeSource({ results: { '': [object('a'), object('b'), object('c')] }, pageSize: 2 });
    let more = () => {};
    function Paged() {
      const r = useSearch('q');
      more = r.fetchMore;
      return <p data-testid="p">{`${(r.data ?? []).map((o) => o.id).join(',')}|${r.total}|${r.hasMore}`}</p>;
    }
    render(wrap(source, <Paged />));
    await waitFor(() => expect(screen.getByTestId('p').textContent).toBe('a,b|3|true'));
    act(() => more());
    await waitFor(() => expect(screen.getByTestId('p').textContent).toBe('a,b,c|3|false'));
  });

  it('reports a feature the server lacks as unsupported, not as an error, without retrying', async () => {
    const source = fakeSource({ unsupported: ['search'] });
    function S() {
      const r = useSearch('q');
      return <p data-testid="s">{`${r.supported}|${r.error === null}|${r.isLoading}`}</p>;
    }
    render(wrap(source, <S />));
    await waitFor(() => expect(screen.getByTestId('s').textContent).toBe('false|true|false'));
    expect(source.calls.filter((c) => c.startsWith('search'))).toHaveLength(1);
  });
});

describe('two providers at once', () => {
  it('each subtree reads its own source and cache', async () => {
    const a = fakeSource({ results: { '': [object('from-a')] } });
    const b = fakeSource({ results: { '': [object('from-b')] } });
    render(
      <>
        {wrap(a, <Search q="q" testId="a" />)}
        {wrap(b, <Search q="q" testId="b" />)}
      </>,
    );
    await waitFor(() => expect(screen.getByTestId('a').textContent).toBe('from-a'));
    await waitFor(() => expect(screen.getByTestId('b').textContent).toBe('from-b'));
  });

  it('share one event feed: both refresh on an object event, the feed outlives one', async () => {
    const feed = manualFeed();
    const a = fakeSource({ results: { '': [object('a')] } });
    const b = fakeSource({ results: { '': [object('b')] } });
    const { rerender } = render(
      <>
        {wrap(a, <Search q="q" testId="a" />, feed)}
        {wrap(b, <Search q="q" testId="b" />, feed)}
      </>,
    );
    await waitFor(() => expect(screen.getByTestId('b').textContent).toBe('b'));
    expect(feed.subscribers()).toBe(2);
    act(() => feed.push({ kind: 'object.updated' }));
    await waitFor(() => expect(a.calls.filter((c) => c.startsWith('search'))).toHaveLength(2));
    await waitFor(() => expect(b.calls.filter((c) => c.startsWith('search'))).toHaveLength(2));

    rerender(<>{wrap(b, <Search q="q" testId="b" />, feed)}</>);
    expect(feed.subscribers()).toBe(1);
  });

  it('an event on one provider\'s feed leaves the other alone', async () => {
    const feedA = manualFeed();
    const a = fakeSource({ results: { '': [object('a')] } });
    const b = fakeSource({ results: { '': [object('b')] } });
    render(
      <>
        {wrap(a, <Search q="q" testId="a" />, feedA)}
        {wrap(b, <Search q="q" testId="b" />)}
      </>,
    );
    await waitFor(() => expect(screen.getByTestId('b').textContent).toBe('b'));
    act(() => feedA.push({ kind: 'object.ingested' }));
    await waitFor(() => expect(a.calls.filter((c) => c.startsWith('search'))).toHaveLength(2));
    expect(b.calls.filter((c) => c.startsWith('search'))).toHaveLength(1);
  });
});

describe('other hooks', () => {
  it('useObject and useEntity read through the source', async () => {
    const source = fakeSource({
      objects: [object('o1')],
      entities: [{ slug: 'acme.paper', title: 'Paper' }],
      backlinks: { 'acme.paper': [object('b1'), object('b2')] },
    });
    function V() {
      const o = useObject('o1');
      const e = useEntity('acme.paper');
      return (
        <p data-testid="v">
          {`${o.data?.id}|${e.data?.title}|${(e.backlinks.data ?? []).map((x) => x.id).join(',')}`}
        </p>
      );
    }
    render(wrap(source, <V />));
    await waitFor(() => expect(screen.getByTestId('v').textContent).toBe('o1|Paper|b1,b2'));
  });

  it('pages backlinks by cursor', async () => {
    const source = fakeSource({
      pageSize: 2,
      backlinks: { 'acme.paper': [object('b1'), object('b2'), object('b3')] },
    });
    let more = () => {};
    function V() {
      const { backlinks } = useEntity('acme.paper');
      more = backlinks.fetchMore;
      return <p data-testid="v">{`${(backlinks.data ?? []).map((x) => x.id).join(',')}|${backlinks.hasMore}`}</p>;
    }
    render(wrap(source, <V />));
    await waitFor(() => expect(screen.getByTestId('v').textContent).toBe('b1,b2|true'));
    act(() => more());
    await waitFor(() => expect(screen.getByTestId('v').textContent).toBe('b1,b2,b3|false'));
    expect(source.calls.filter((c) => c.startsWith('entities.backlinks'))).toEqual([
      'entities.backlinks acme.paper cursor=',
      'entities.backlinks acme.paper cursor=2',
    ]);
  });

  it('hides backlinks alone when only they are unsupported', async () => {
    const source = fakeSource({ unsupported: ['entities.backlinks'] });
    function V() {
      const e = useEntity('x');
      return <p data-testid="v">{`${e.supported}|${e.backlinks.supported}|${e.data?.slug}`}</p>;
    }
    render(wrap(source, <V />));
    await waitFor(() => expect(screen.getByTestId('v').textContent).toBe('true|false|x'));
  });

  it('useProfiles lists the server profiles', async () => {
    const source = fakeSource({ profiles: [{ slug: 'work', description: '', tags: [], default: true }] });
    function V() {
      return <p data-testid="v">{(useProfiles().data ?? []).map((p) => p.slug).join(',')}</p>;
    }
    render(wrap(source, <V />));
    await waitFor(() => expect(screen.getByTestId('v').textContent).toBe('work'));
  });

  it('useCaptures refreshes on a job event and on a captures change from elsewhere', async () => {
    const feed = manualFeed();
    const source = fakeSource();
    function V() {
      useCaptures();
      return null;
    }
    render(wrap(source, <V />, feed));
    const count = () => source.calls.filter((c) => c === 'captures.list').length;
    await waitFor(() => expect(count()).toBe(1));
    act(() => feed.push({ kind: 'job.completed' }));
    await waitFor(() => expect(count()).toBe(2));
    act(() => source.emit({ kind: 'captures' }));
    await waitFor(() => expect(count()).toBe(3));
  });

  it('useSession follows a switch made on another page', async () => {
    const source = fakeSource({ activeProfile: 'work' });
    function V() {
      return <p data-testid="v">{useSession().activeProfile}</p>;
    }
    render(wrap(source, <V />));
    await waitFor(() => expect(screen.getByTestId('v').textContent).toBe('work'));
    await act(() => source.session.setActiveProfile('research'));
    act(() => source.emit({ kind: 'session' }));
    await waitFor(() => expect(screen.getByTestId('v').textContent).toBe('research'));
  });

  it('useSession re-reads the worker session after the server changes in options', async () => {
    // The worker's view: the pick holds on server A only.
    let server = 'A';
    let reads = 0;
    const listeners = new Set<() => void>();
    const source = createRpcSource({
      knowledge: {} as never,
      capture: {} as never,
      profiles: async () => [],
      session: {
        get: async () => (
          reads++, { activeProfile: server === 'A' ? 'client-acme' : 'work', defaultProfile: { status: 'ok' as const, value: 'work' }, server: null }
        ),
        setActiveProfile: async () => ({ activeProfile: null, defaultProfile: { status: 'ok' as const, value: '' }, server: null }),
      },
      settingsChanged: (l) => (listeners.add(l), () => void listeners.delete(l)),
    });
    function V() {
      return <p data-testid="v">{useSession().activeProfile}</p>;
    }
    render(<DataProvider source={source}><V /></DataProvider>);
    await waitFor(() => expect(screen.getByTestId('v').textContent).toBe('client-acme'));
    server = 'B';
    act(() => listeners.forEach((l) => l()));
    await waitFor(() => expect(screen.getByTestId('v').textContent).toBe('work'));
    expect(reads).toBe(2);
  });

  it('useJobs pages by cursor', async () => {
    const job = (id: string) => ({ id, status: 'completed' }) as Job;
    const source = fakeSource({ jobs: [job('j1'), job('j2'), job('j3')], pageSize: 2 });
    let more = () => {};
    function V() {
      const j = useJobs();
      more = j.fetchMore;
      return <p data-testid="v">{(j.data ?? []).map((x) => x.id).join(',')}</p>;
    }
    render(wrap(source, <V />));
    await waitFor(() => expect(screen.getByTestId('v').textContent).toBe('j1,j2'));
    act(() => more());
    await waitFor(() => expect(screen.getByTestId('v').textContent).toBe('j1,j2,j3'));
  });

  it('hooks outside a provider fail loudly', () => {
    const spy = jest.spyOn(console, 'error').mockImplementation(() => {});
    expect(() => render(<Search q="q" testId="x" />)).toThrow(/inside a DataProvider/);
    spy.mockRestore();
  });
});

describe('reads waiting on the session', () => {
  it('are loading, not empty: no empty state shows for a read that has not run', async () => {
    const source = fakeSource({ results: { '': [object('o1')] } });
    let answer: (s: Awaited<ReturnType<FakeSource['session']['get']>>) => void = () => {};
    source.session.get = () => new Promise((resolve) => (answer = resolve));
    function Reads() {
      const search = useSearch('x');
      const entity = useEntity('people.ada');
      const list = useList('l1');
      const state = (r: { isLoading: boolean }) => (r.isLoading ? 'loading' : 'idle');
      return <p data-testid="v">{[search, entity.backlinks, list.items].map(state).join(',')}</p>;
    }
    render(wrap(source, <Reads />));
    expect(screen.getByTestId('v').textContent).toBe('loading,loading,loading');
    expect(source.calls.some((c) => /^(search|entities\.backlinks|lists\.get)/.test(c))).toBe(false);
    act(() => answer({ activeProfile: null }));
    await waitFor(() => expect(source.calls).toContain('search x profile= cursor='));
  });

  it('an empty query or no id is not loading', () => {
    const source = fakeSource();
    source.session.get = () => new Promise(() => {});
    function Reads() {
      const states = [useSearch(''), useEntity(null).backlinks, useList(null).items];
      return <p data-testid="v">{states.map((r) => (r.isLoading ? 'loading' : 'idle')).join(',')}</p>;
    }
    render(wrap(source, <Reads />));
    expect(screen.getByTestId('v').textContent).toBe('idle,idle,idle');
  });
});
