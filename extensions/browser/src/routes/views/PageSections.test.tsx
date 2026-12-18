import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { DataProvider } from '../../data/provider';
import { fakeSource, object, type FakeData } from '../../data/testing/fake-source';
import { PAGE_BLOCKS, type PageCapture, type PageCapturesView } from '../../services/page';
import { createMemoryHistory } from '../history';
import { RouteRoot } from '../RouteRoot';
import { BLOCK_REASON, NO_CAPTURES, NONE_WITH_STANCE, NOT_ON_PAGE, NOT_YOURS, PageSearch, SPREAD_MENTIONS, ThisPageSections, UNCAPTURED_RELATED } from './PageSections';

const KNOWN = object('o1', {
  summaries: ['Known article'],
  tags: [{ label: 'rust' }],
  status: 'ready',
  profile_id: 'work',
  mentions: ['ctxt://entity/people.ada', 'ctxt://entity/org.acme'],
});

function mount(data: FakeData, path = '/') {
  const source = fakeSource({
    objects: [KNOWN, object('r1', { summaries: ['Related one'] })],
    entities: [{ slug: 'people.ada', title: 'Ada' }],
    backlinks: { 'people.ada': [object('b1', { summaries: ['Backlink one'] })] },
    ...data,
  });
  const history = createMemoryHistory(path);
  render(
    <DataProvider source={source}>
      <RouteRoot
        history={history}
        home={
          <>
            <PageSearch />
            <ThisPageSections />
          </>
        }
      />
    </DataProvider>,
  );
  return { source, history };
}

const section = (name: string) => screen.findByRole('region', { name });

describe('sidebar page sections', () => {
  it('a known page renders its object (title, tags, status, profile) and related by its mentions', async () => {
    const { source } = mount({
      page: { url: 'https://example.com/post', title: 'Tab title', total: 1, object: KNOWN },
      pageRelated: { o1: { items: [object('r1', { summaries: ['Related one'] })] } },
    });
    const page = await section('This page');
    expect(await within(page).findByText('Known article')).toBeTruthy();
    // The page's own title is captured content: the serif face.
    expect(within(page).getByText('Known article').closest('.font-serif')).not.toBeNull();
    expect(within(page).getByText('#rust')).toBeTruthy();
    expect(within(page).getByText('ready')).toBeTruthy();
    expect(within(page).getByText('Profile: work')).toBeTruthy();
    const related = await section('Related');
    expect(await within(related).findByRole('button', { name: 'Related one' })).toBeTruthy();
    expect(source.calls).toContain('thisPage.related o1 profile=');
  });

  it('an unknown page shows its title and no related rows, saying why; sends nothing about it, no title search', async () => {
    const { source } = mount({ page: { url: 'https://example.com/post', title: 'Rust book', total: 0 } });
    const page = await section('This page');
    expect(await within(page).findByText('Not captured yet.')).toBeTruthy();
    expect(within(page).getByText('Rust book').closest('.font-serif')).not.toBeNull();
    const related = await section('Related');
    expect(within(related).getByText(UNCAPTURED_RELATED)).toBeTruthy();
    expect(within(related).queryAllByRole('button')).toHaveLength(0);
    expect(UNCAPTURED_RELATED).toMatch(/until this page is captured/i);
    expect(source.calls.some((c) => c.startsWith('thisPage.related') || c.startsWith('search'))).toBe(false);
  });

  it.each(PAGE_BLOCKS)('page not looked up (%s): the reason shown, nothing more read', async (reason) => {
    const { source } = mount({ page: { blocked: reason } });
    const page = await section('This page');
    expect(await within(page).findByText(BLOCK_REASON[reason])).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'Related' })).toBeNull();
    expect(source.calls.some((c) => c.startsWith('thisPage.related'))).toBe(false);
  });

  it('lookups off and the history-recorded opt-out say why in words', () => {
    expect(BLOCK_REASON['lookups-off']).toMatch(/lookups are off/i);
    expect(BLOCK_REASON['history-recorded']).toMatch(/search history/i);
  });

  it('a private window, a change mid-lookup and an item from another page each say why in their own words', () => {
    expect(BLOCK_REASON.incognito).toBe('This page is not looked up: it is in a private window.');
    expect(BLOCK_REASON.changed).toBe('A setting or the page changed while it was being looked up. Try again.');
    expect(BLOCK_REASON['not-this-page']).toBe('Nothing related shown: that capture is not from the page in this tab.');
    expect(new Set(PAGE_BLOCKS.map((b) => BLOCK_REASON[b])).size).toBe(PAGE_BLOCKS.length);
  });

  it('related refused by the worker: its reason in the Related section, no rows', async () => {
    mount({ page: { url: 'https://example.com/post', title: 'T', total: 1, object: KNOWN }, pageRelated: { o1: { blocked: 'history-recorded' } } });
    const related = await section('Related');
    expect(await within(related).findByText(BLOCK_REASON['history-recorded'])).toBeTruthy();
    expect(within(related).queryAllByRole('button')).toHaveLength(0);
  });

  it('empty states for each section', async () => {
    mount({ page: { url: 'https://example.com/post', title: 'T', total: 1, object: KNOWN }, pageRelated: { o1: { items: [] } } });
    expect(await within(await section('Related')).findByText('Nothing related yet.')).toBeTruthy();
  });

  it('a failed page read shows an alert in its section', async () => {
    mount({ failing: { 'thisPage.view': { kind: 'unreachable', reason: 'network' } } });
    const page = await section('This page');
    expect((await within(page).findByRole('alert', {}, { timeout: 4000 })).textContent).toContain('Cannot reach the server');
  });

  it('a failed related read shows an alert in its section', async () => {
    mount({
      page: { url: 'https://example.com/post', title: 'T', total: 1, object: KNOWN },
      failing: { 'thisPage.related': { kind: 'server', status: 500 } },
    });
    const related = await section('Related');
    expect(await within(related).findByRole('alert', {}, { timeout: 4000 })).toBeTruthy();
  });

  it('a result opens its object in the panel', async () => {
    const { history } = mount({
      page: { url: 'https://example.com/post', title: 'T', total: 1, object: KNOWN },
      pageRelated: { o1: { items: [object('r1', { summaries: ['Related one'] })] } },
    });
    fireEvent.click(await within(await section('Related')).findByRole('button', { name: 'Related one' }));
    await waitFor(() => expect(history.location()).toBe('/objects/r1'));
  });

  it('a mention opens its entity, and the backlinks load on that click', async () => {
    const { source, history } = mount({ page: { url: 'https://example.com/post', title: 'T', total: 1, object: KNOWN } });
    const page = await section('This page');
    expect(source.calls.some((c) => c.startsWith('entities.backlinks'))).toBe(false);
    fireEvent.click(await within(page).findByRole('button', { name: '@people.ada' }));
    await waitFor(() => expect(history.location()).toBe('/entities/people.ada'));
    expect(await screen.findByRole('button', { name: 'Backlink one' })).toBeTruthy();
    expect(source.calls).toContain('entities.backlinks people.ada cursor=');
  });

  it('the search box opens results in the panel', async () => {
    const { history } = mount({ page: { url: 'https://example.com/post', title: 'T', total: 0 } });
    fireEvent.change(screen.getByRole('searchbox', { name: 'Search' }), { target: { value: 'rust' } });
    fireEvent.submit(screen.getByRole('search'));
    await waitFor(() => expect(history.location()).toBe('/browse?q=rust'));
  });

  it('the page is read again when the tab changes', async () => {
    const { source } = mount({ page: { url: 'https://example.com/post', title: 'T', total: 0 } });
    await section('This page');
    await waitFor(() => expect(source.calls.filter((c) => c.startsWith('thisPage.view'))).toHaveLength(1));
    act(() => source.emit({ kind: 'page' }));
    await waitFor(() => expect(source.calls.filter((c) => c.startsWith('thisPage.view'))).toHaveLength(2));
  });

  describe('open in dpkms UI', () => {
    it('shows the link when the server serves its UI, probed once per panel session', async () => {
      const { source, history } = mount({ page: { url: 'https://example.com/post', title: 'T', total: 1, object: KNOWN }, uiLink: 'http://localhost:8080/ui/' });
      const link = await screen.findByRole('link', { name: 'Open in dpkms UI' });
      expect(link.getAttribute('href')).toBe('http://localhost:8080/ui/');
      expect(link.getAttribute('rel')?.split(' ').sort()).toEqual(['noopener', 'noreferrer']);
      act(() => history.push('/objects/o1'));
      await screen.findByRole('heading', { name: 'Known article' });
      act(() => history.back());
      await section('This page');
      act(() => source.emit({ kind: 'page' }));
      await screen.findByRole('link', { name: 'Open in dpkms UI' });
      expect(source.calls.filter((c) => c === 'uiLink')).toHaveLength(1);
    });

    it('no link when the probe answers null', async () => {
      const { source } = mount({ page: { url: 'https://example.com/post', title: 'T', total: 1, object: KNOWN }, uiLink: null });
      await within(await section('This page')).findByText('Known article');
      await waitFor(() => expect(source.calls).toContain('uiLink'));
      expect(screen.queryByRole('link', { name: 'Open in dpkms UI' })).toBeNull();
    });
  });
});

function cap(id: string, over: Partial<PageCapture> = {}): PageCapture {
  return { id, quote: `quote ${id}`, stance: 'agree', note: '', own: true, capturedAt: '2026-11-03T09:01:00Z', ...over };
}

const CAPTURES: PageCapturesView = {
  items: [
    cap('c1', { note: 'holds up' }),
    cap('c2', { stance: 'disagree', note: 'too strong' }),
    cap('c3', { stance: 'agree' }),
    cap('c4', { stance: null, own: false }),
    cap('c5', { stance: 'lean-disagree', note: 'was here' }),
  ],
  missing: ['c5'],
  overLimit: 0,
  moreOnServer: false,
};

describe('this page: captures with stance and note, stance filter, not on page anymore', () => {
  const captures = () => screen.findByRole('list', { name: 'Captures from this page' });
  const filter = () => screen.findByRole('radiogroup', { name: 'Filter by stance' });

  it('lists every capture from the page with its stance bar and its note beside the stance', async () => {
    mount({ page: { url: 'https://example.com/post', title: 'T', total: 1, object: KNOWN }, pageCaptures: CAPTURES });
    const list = await captures();
    const rows = within(list).getAllByRole('listitem');
    expect(rows.map((r) => within(r).getByText(/^quote /).textContent)).toEqual(['quote c1', 'quote c2', 'quote c3', 'quote c4']);
    expect(within(rows[0]).getByText('Agree')).toBeTruthy();
    expect(within(rows[0]).getByText('holds up')).toBeTruthy();
    expect(within(rows[0]).getByRole('img').getAttribute('aria-label')).toBe('1 agree');
    expect(within(rows[1]).getByText('too strong')).toBeTruthy();
    // Someone else's capture: a gray bar, no stance, no note.
    expect(within(rows[3]).getByRole('img').getAttribute('aria-label')).toBe(NOT_YOURS);
    expect(within(rows[3]).queryByText('No stance', { selector: '[data-stance]' })).toBeNull();
  });

  it("counts match the caller's own captures, those not on the page anymore included; zero values dimmed", async () => {
    mount({ page: { url: 'https://example.com/post', title: 'T', total: 1, object: KNOWN }, pageCaptures: CAPTURES });
    const row = await filter();
    expect(within(row).getByRole('radio', { name: 'All 5' })).toBeTruthy();
    expect(within(row).getByRole('radio', { name: 'Agree 2' })).toBeTruthy();
    expect(within(row).getByRole('radio', { name: 'Disagree 1' })).toBeTruthy();
    expect(within(row).getByRole('radio', { name: 'Lean disagree 1' })).toBeTruthy();
    expect((within(row).getByRole('radio', { name: 'Neutral 0' }) as HTMLButtonElement).disabled).toBe(true);
    expect((within(row).getByRole('radio', { name: 'Lean agree 0' }) as HTMLButtonElement).disabled).toBe(true);
  });

  it('the filter narrows the list to one stance; All brings every capture back', async () => {
    mount({ page: { url: 'https://example.com/post', title: 'T', total: 1, object: KNOWN }, pageCaptures: CAPTURES });
    fireEvent.click(within(await filter()).getByRole('radio', { name: 'Agree 2' }));
    const quotes = () => within(screen.getByRole('list', { name: 'Captures from this page' })).queryAllByText(/^quote /).map((e) => e.textContent);
    await waitFor(() => expect(quotes()).toEqual(['quote c1', 'quote c3']));
    expect(screen.queryByRole('list', { name: NOT_ON_PAGE })).toBeNull();
    fireEvent.click(within(await filter()).getByRole('radio', { name: 'All 5' }));
    await waitFor(() => expect(quotes()).toEqual(['quote c1', 'quote c2', 'quote c3', 'quote c4']));
  });

  it('a stance held only by captures not on the page anymore: the list says none on the page', async () => {
    mount({ page: { url: 'https://example.com/post', title: 'T', total: 1, object: KNOWN }, pageCaptures: CAPTURES });
    fireEvent.click(within(await filter()).getByRole('radio', { name: 'Lean disagree 1' }));
    expect(await screen.findByText(NONE_WITH_STANCE)).toBeTruthy();
    expect(within(screen.getByRole('list', { name: NOT_ON_PAGE })).getByText('quote c5')).toBeTruthy();
    expect(screen.queryByRole('list', { name: 'Captures from this page' })).toBeNull();
  });

  it('every capture gone from the page: no empty list and no filter message under All', async () => {
    mount({ page: { url: 'https://example.com/post', title: 'T', total: 1, object: KNOWN }, pageCaptures: { ...CAPTURES, missing: CAPTURES.items.map((c) => c.id) } });
    await screen.findByRole('list', { name: NOT_ON_PAGE });
    expect(screen.queryByRole('list', { name: 'Captures from this page' })).toBeNull();
    expect(screen.queryByText(NONE_WITH_STANCE)).toBeNull();
  });

  it('anchors that did not resolve are listed as not on page anymore, apart from the rest', async () => {
    mount({ page: { url: 'https://example.com/post', title: 'T', total: 1, object: KNOWN }, pageCaptures: CAPTURES });
    const gone = await screen.findByRole('list', { name: NOT_ON_PAGE });
    const rows = within(gone).getAllByRole('listitem');
    expect(rows).toHaveLength(1);
    expect(within(rows[0]).getByText('quote c5')).toBeTruthy();
    expect(within(rows[0]).getByText('was here')).toBeTruthy();
    expect(within(await captures()).queryByText('quote c5')).toBeNull();
    expect(NOT_ON_PAGE).toBe('Not on page anymore');
  });

  it('highlights past the limit are reported, not listed; the server holding more is said too', async () => {
    mount({
      page: { url: 'https://example.com/post', title: 'T', total: 1, object: KNOWN },
      pageCaptures: { ...CAPTURES, missing: [], overLimit: 3, moreOnServer: true },
    });
    const page = await section('This page');
    expect(await within(page).findByText('3 more captures are not shown: over the limit for one page.')).toBeTruthy();
    expect(within(page).getByText('The server holds more captures from this page than it sent.')).toBeTruthy();
  });

  it('the server holding no more (last page): not said', async () => {
    mount({ page: { url: 'https://example.com/post', title: 'T', total: 1, object: KNOWN }, pageCaptures: { ...CAPTURES, moreOnServer: false } });
    const page = await section('This page');
    await within(page).findByRole('list', { name: 'Captures from this page' });
    expect(within(page).queryByText('The server holds more captures from this page than it sent.')).toBeNull();
  });

  it('no captures: says so; a page not captured yet still asks', async () => {
    const { source } = mount({ page: { url: 'https://example.com/post', title: 'T', total: 0 } });
    const page = await section('This page');
    expect(await within(page).findByText(NO_CAPTURES)).toBeTruthy();
    expect(screen.queryByRole('radiogroup', { name: 'Filter by stance' })).toBeNull();
    expect(source.calls).toContain('thisPage.captures profile=');
  });

  it.each(PAGE_BLOCKS)('page not looked up (%s): no captures read', async (reason) => {
    const { source } = mount({ page: { blocked: reason }, pageCaptures: CAPTURES });
    await within(await section('This page')).findByText(BLOCK_REASON[reason]);
    expect(source.calls.some((c) => c.startsWith('thisPage.captures') || c.startsWith('thisPage.stanceSpread'))).toBe(false);
  });

  it('the captures read refused by the gate: its reason, no rows', async () => {
    mount({ page: { url: 'https://example.com/post', title: 'T', total: 1, object: KNOWN }, pageCaptures: { blocked: 'changed' } });
    const page = await section('This page');
    expect(await within(page).findByText(BLOCK_REASON.changed)).toBeTruthy();
    expect(screen.queryByRole('list', { name: 'Captures from this page' })).toBeNull();
  });

  it('a failed captures read shows an alert', async () => {
    mount({ page: { url: 'https://example.com/post', title: 'T', total: 1, object: KNOWN }, failing: { 'thisPage.captures': { kind: 'server', status: 500 } } });
    const page = await section('This page');
    expect(await within(page).findByRole('alert', {}, { timeout: 4000 })).toBeTruthy();
  });
});

describe('this page: stance spread per mention', () => {
  const SPREAD = { total: 15, byStance: { agree: 5, 'lean-agree': 3, neutral: 2, 'lean-disagree': 1, disagree: 2, none: 2 } };

  it("shows the spread for the page object's mentions and runs the matching search in the panel", async () => {
    const { source, history } = mount({ page: { url: 'https://example.com/post', title: 'T', total: 1, object: KNOWN }, spreads: { 'people.ada': SPREAD } });
    const spread = await screen.findByRole('list', { name: 'Stance spread' });
    expect(source.calls).toContain('thisPage.stanceSpread o1 people.ada profile=');
    expect(source.calls).toContain('thisPage.stanceSpread o1 org.acme profile=');
    fireEvent.click(await within(spread).findByRole('button', { name: '8 for' }));
    await waitFor(() =>
      expect(history.location()).toBe(`/browse?q=${encodeURIComponent('mention=="ctxt://entity/people.ada";stance=in=(agree,lean-agree)')}`),
    );
  });

  it(`asks for at most ${SPREAD_MENTIONS} mentions`, async () => {
    const many = object('o1', { mentions: ['@a', '@b', '@c', '@d', '@e'] });
    const { source } = mount({ objects: [many], page: { url: 'https://example.com/post', title: 'T', total: 1, object: many } });
    await screen.findByRole('list', { name: 'Stance spread' });
    await waitFor(() => expect(source.calls.filter((c) => c.startsWith('thisPage.stanceSpread'))).toHaveLength(SPREAD_MENTIONS));
    expect(SPREAD_MENTIONS).toBe(3);
  });

  it('hidden for a caller that is not the owner (403 OWNER_ONLY_FIELD)', async () => {
    const { source } = mount({
      page: { url: 'https://example.com/post', title: 'T', total: 1, object: KNOWN },
      spreads: { 'people.ada': { ownerOnly: true }, 'org.acme': { ownerOnly: true } },
    });
    await within(await section('This page')).findByText('Known article');
    await waitFor(() => expect(source.calls.filter((c) => c.startsWith('thisPage.stanceSpread'))).toHaveLength(2));
    expect(screen.queryByRole('list', { name: 'Stance spread' })).toBeNull();
    expect(screen.queryByText(/captures ·/)).toBeNull();
  });

  it('a page not captured yet has no mentions, so no spread is asked for', async () => {
    const { source } = mount({ page: { url: 'https://example.com/post', title: 'T', total: 0 } });
    await within(await section('This page')).findByText('Not captured yet.');
    expect(source.calls.some((c) => c.startsWith('thisPage.stanceSpread'))).toBe(false);
  });
});
