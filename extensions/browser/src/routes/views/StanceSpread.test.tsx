import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { DataProvider } from '../../data/provider';
import { fakeSource, object } from '../../data/testing/fake-source';
import type { StanceTally } from '../../data/source';
import { createMemoryHistory } from '../history';
import { RouteRoot } from '../RouteRoot';
import { useNavigate } from '../router';
import { MAX_PARAM } from '../targets';
import { StanceSpread, spreadQuery } from './StanceSpread';

const BY: StanceTally = { agree: 5, 'lean-agree': 3, neutral: 2, 'lean-disagree': 1, disagree: 2, none: 2 };
const MENTION = 'mention=="ctxt://entity/people.ada"';
const FOR = `${MENTION};stance=in=(agree,lean-agree)`;
const AGAINST = `${MENTION};stance=in=(lean-disagree,disagree)`;

describe('stance spread for a mention (S-15)', () => {
  it('builds the mention search, narrowed by stance=in=(…)', () => {
    expect(spreadQuery('people.ada')).toBe(MENTION);
    expect(spreadQuery('people.ada', ['agree', 'lean-agree'])).toBe(FOR);
    expect(spreadQuery('people.ada', [])).toBe(MENTION);
  });

  it('says "15 captures · 8 for, 3 against" beside a stance bar; each count runs its search', () => {
    const onSearch = jest.fn();
    render(<StanceSpread slug="people.ada" total={15} byStance={BY} onSearch={onSearch} />);
    expect(screen.getByText('@people.ada')).toBeTruthy();
    expect(screen.getByRole('img').getAttribute('aria-label')).toBe(
      '5 agree, 3 lean agree, 2 neutral, 1 lean disagree, 2 disagree, 2 no stance',
    );
    fireEvent.click(screen.getByRole('button', { name: '15 captures' }));
    fireEvent.click(screen.getByRole('button', { name: '8 for' }));
    fireEvent.click(screen.getByRole('button', { name: '3 against' }));
    expect(onSearch.mock.calls).toEqual([[MENTION], [FOR], [AGAINST]]);
  });

  it('a zero count is text, not a link; one capture is singular', () => {
    const none: StanceTally = { agree: 0, 'lean-agree': 0, neutral: 1, 'lean-disagree': 0, disagree: 0, none: 0 };
    render(<StanceSpread slug="a" total={1} byStance={none} onSearch={() => {}} />);
    expect(screen.getByRole('button', { name: '1 capture' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: '0 for' })).toBeNull();
    expect(screen.getByText('0 for')).toBeTruthy();
    expect(screen.getByText('0 against')).toBeTruthy();
  });

  it('a search too long for a route is not offered as a link', () => {
    const slug = 'x'.repeat(MAX_PARAM - 10);
    render(<StanceSpread slug={slug} total={2} byStance={BY} onSearch={() => {}} />);
    expect(screen.queryAllByRole('button')).toHaveLength(0);
  });

  it('spread totals equal the search totals: each link opens the panel search, whose total is the count', async () => {
    const ids = (n: number, p: string) => Array.from({ length: n }, (_, i) => object(`${p}${i}`, { summaries: [`${p} ${i}`] }));
    const source = fakeSource({
      pageSize: 50,
      resultsByQuery: { [MENTION]: ids(15, 'all'), [FOR]: ids(8, 'pro'), [AGAINST]: ids(3, 'con') },
    });
    const history = createMemoryHistory('/');
    function Home() {
      const navigate = useNavigate();
      return <StanceSpread slug="people.ada" total={15} byStance={BY} onSearch={(q) => navigate({ kind: 'browse', q })} />;
    }
    render(
      <DataProvider source={source}>
        <RouteRoot history={history} home={<Home />} />
      </DataProvider>,
    );
    for (const [label, q, n] of [
      ['15 captures', MENTION, 15],
      ['8 for', FOR, 8],
      ['3 against', AGAINST, 3],
    ] as const) {
      fireEvent.click(await screen.findByRole('button', { name: label }));
      await waitFor(() => expect(history.location()).toBe(`/browse?q=${encodeURIComponent(q)}`));
      const results = await screen.findByRole('list', { name: 'Results' });
      await waitFor(() => expect(within(results).getAllByRole('listitem')).toHaveLength(n));
      const total = await source.search(q, { profile: null, limit: 50 });
      expect(total.total).toBe(n);
      history.back();
    }
    expect(source.calls.filter((c) => c.startsWith('search ')).map((c) => c.split(' profile=')[0])).toEqual(
      expect.arrayContaining([`search ${MENTION}`, `search ${FOR}`, `search ${AGAINST}`]),
    );
  });
});
