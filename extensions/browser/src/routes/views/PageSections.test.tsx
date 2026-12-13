import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { DataProvider } from '../../data/provider';
import { fakeSource, object, type FakeData } from '../../data/testing/fake-source';
import { PAGE_BLOCKS } from '../../services/page';
import { createMemoryHistory } from '../history';
import { RouteRoot } from '../RouteRoot';
import { BLOCK_REASON, PageSearch, ThisPageSections, UNCAPTURED_RELATED } from './PageSections';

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

describe('sidebar page sections (FR-11)', () => {
  it('a known page renders its object (title, tags, status, profile) and related by its mentions', async () => {
    const { source } = mount({
      page: { title: 'Tab title', total: 1, object: KNOWN },
      pageRelated: { o1: { items: [object('r1', { summaries: ['Related one'] })] } },
    });
    const page = await section('This page');
    expect(await within(page).findByText('Known article')).toBeTruthy();
    expect(within(page).getByText('#rust')).toBeTruthy();
    expect(within(page).getByText('ready')).toBeTruthy();
    expect(within(page).getByText('Profile: work')).toBeTruthy();
    const related = await section('Related');
    expect(await within(related).findByRole('button', { name: 'Related one' })).toBeTruthy();
    expect(source.calls).toContain('thisPage.related o1 profile=');
  });

  it('an unknown page shows its title and no related rows, saying why; sends nothing about it, no title search', async () => {
    const { source } = mount({ page: { title: 'Rust book', total: 0 } });
    const page = await section('This page');
    expect(await within(page).findByText('Not captured yet.')).toBeTruthy();
    expect(within(page).getByText('Rust book')).toBeTruthy();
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
    mount({ page: { title: 'T', total: 1, object: KNOWN }, pageRelated: { o1: { blocked: 'history-recorded' } } });
    const related = await section('Related');
    expect(await within(related).findByText(BLOCK_REASON['history-recorded'])).toBeTruthy();
    expect(within(related).queryAllByRole('button')).toHaveLength(0);
  });

  it('empty states for each section', async () => {
    mount({ page: { title: 'T', total: 1, object: KNOWN }, pageRelated: { o1: { items: [] } } });
    expect(await within(await section('Related')).findByText('Nothing related yet.')).toBeTruthy();
  });

  it('a failed page read shows an alert in its section', async () => {
    mount({ failing: { 'thisPage.view': { kind: 'unreachable', reason: 'network' } } });
    const page = await section('This page');
    expect((await within(page).findByRole('alert', {}, { timeout: 4000 })).textContent).toContain('Cannot reach the server');
  });

  it('a failed related read shows an alert in its section', async () => {
    mount({
      page: { title: 'T', total: 1, object: KNOWN },
      failing: { 'thisPage.related': { kind: 'server', status: 500 } },
    });
    const related = await section('Related');
    expect(await within(related).findByRole('alert', {}, { timeout: 4000 })).toBeTruthy();
  });

  it('a result opens its object in the panel', async () => {
    const { history } = mount({
      page: { title: 'T', total: 1, object: KNOWN },
      pageRelated: { o1: { items: [object('r1', { summaries: ['Related one'] })] } },
    });
    fireEvent.click(await within(await section('Related')).findByRole('button', { name: 'Related one' }));
    await waitFor(() => expect(history.location()).toBe('/objects/r1'));
  });

  it('a mention opens its entity, and the backlinks load on that click', async () => {
    const { source, history } = mount({ page: { title: 'T', total: 1, object: KNOWN } });
    const page = await section('This page');
    expect(source.calls.some((c) => c.startsWith('entities.backlinks'))).toBe(false);
    fireEvent.click(await within(page).findByRole('button', { name: '@people.ada' }));
    await waitFor(() => expect(history.location()).toBe('/entities/people.ada'));
    expect(await screen.findByRole('button', { name: 'Backlink one' })).toBeTruthy();
    expect(source.calls).toContain('entities.backlinks people.ada cursor=');
  });

  it('the search box opens results in the panel', async () => {
    const { history } = mount({ page: { title: 'T', total: 0 } });
    fireEvent.change(screen.getByRole('searchbox', { name: 'Search' }), { target: { value: 'rust' } });
    fireEvent.submit(screen.getByRole('search'));
    await waitFor(() => expect(history.location()).toBe('/browse?q=rust'));
  });

  it('the page is read again when the tab changes', async () => {
    const { source } = mount({ page: { title: 'T', total: 0 } });
    await section('This page');
    await waitFor(() => expect(source.calls.filter((c) => c.startsWith('thisPage.view'))).toHaveLength(1));
    act(() => source.emit({ kind: 'page' }));
    await waitFor(() => expect(source.calls.filter((c) => c.startsWith('thisPage.view'))).toHaveLength(2));
  });

  describe('open in dpkms UI', () => {
    it('shows the link when the server serves its UI, probed once per panel session', async () => {
      const { source, history } = mount({ page: { title: 'T', total: 1, object: KNOWN }, uiLink: 'http://localhost:8080/ui/' });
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
      const { source } = mount({ page: { title: 'T', total: 1, object: KNOWN }, uiLink: null });
      await within(await section('This page')).findByText('Known article');
      await waitFor(() => expect(source.calls).toContain('uiLink'));
      expect(screen.queryByRole('link', { name: 'Open in dpkms UI' })).toBeNull();
    });
  });
});
