import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { DataProvider } from '../../../data/provider';
import { fakeSource, object, type FakeData } from '../../../data/testing/fake-source';
import { createMemoryHistory } from '../../../routes/history';
import { RouteRoot } from '../../../routes/RouteRoot';
import { CapturedBefore, capturedText, detailText } from './CapturedBefore';

const NOW = Date.parse('2026-12-18T12:00:00Z');
const NINE_MONTHS = new Date(NOW - 9 * 30 * 86_400_000 - 86_400_000).toISOString();
const PAGE = object('p1', {
  summaries: ['Field notes on slow reading'],
  created_at: NINE_MONTHS,
  mentions: ['ctxt://entity/topic.slow-reading', 'ctxt://entity/person.mara', 'ctxt://entity/topic.slow-reading'],
});

function mount(data: FakeData = {}, props: { keyed?: boolean; total?: number } = {}) {
  const source = fakeSource({ objects: [PAGE], ...data });
  const history = createMemoryHistory('/');
  render(
    <DataProvider source={source}>
      <RouteRoot history={history} home={<CapturedBefore object={PAGE} total={props.total ?? 1} keyed={props.keyed ?? true} now={NOW} />} />
    </DataProvider>,
  );
  return { source, history };
}

describe('the captured-before text', () => {
  it.each<[number, number, string]>([
    [1, 3, 'Captured 9 months ago. 1 capture, 3 mentions linked.'],
    [2, 1, 'Captured 9 months ago. 2 captures, 1 mention linked.'],
    [1, 0, 'Captured 9 months ago. 1 capture.'],
  ])('%i captures, %i mentions', (total, mentions, text) => {
    expect(capturedText('9 months ago', total, mentions)).toBe(text);
  });

  it('no time known: the counts alone', () => {
    expect(capturedText('', 1, 3)).toBe('1 capture, 3 mentions linked.');
    expect(detailText('', 2, 0)).toBe('2 captures');
  });

  it('the detail line', () => {
    expect(detailText('9 months ago', 1, 3)).toBe('9 months ago · 1 capture · 3 mentions');
    expect(detailText('2 min ago', 3, 0)).toBe('2 min ago · 3 captures');
  });
});

describe('Captured before banner', () => {
  it('closed: names when and how much, mentions counted once; nothing more read', () => {
    const { source } = mount({ uiLink: 'http://localhost:8080/ui/' });
    const banner = screen.getByRole('region', { name: 'Captured before' });
    expect(banner.textContent).toContain('Captured 9 months ago. 1 capture, 2 mentions linked.');
    const details = within(banner).getByRole('button', { name: 'Details' });
    expect(details.getAttribute('aria-expanded')).toBe('false');
    expect(source.calls.some((c) => c.startsWith('thisPage.captures') || c.startsWith('thisPage.related'))).toBe(false);
  });

  it('Details opens captures, mentions and related, the toggle keeping focus; Hide details closes it', async () => {
    const { source } = mount({
      uiLink: 'http://localhost:8080/ui/',
      pageCaptures: {
        items: [{ id: 'h1', quote: 'Reading slowly is a habit', stance: null, note: '', own: true, capturedAt: NINE_MONTHS }],
        missing: [],
        overLimit: 0,
        moreOnServer: false,
      },
      pageRelated: { p1: { items: [object('r1', { summaries: ['Notes on pacing, week 3'], created_at: NINE_MONTHS })] } },
    });
    const banner = screen.getByRole('region', { name: 'Captured before' });
    fireEvent.click(within(banner).getByRole('button', { name: 'Details' }));
    const hide = within(banner).getByRole('button', { name: 'Hide details' });
    expect(hide.getAttribute('aria-expanded')).toBe('true');
    expect(document.activeElement).toBe(hide);
    expect(document.getElementById(hide.getAttribute('aria-controls')!)).not.toBeNull();
    expect(banner.textContent).toContain('9 months ago · 1 capture · 2 mentions');

    const captures = within(banner).getByRole('list', { name: 'Captures from this page' });
    expect(within(captures).getByText('page')).toBeTruthy();
    expect(within(captures).getByRole('button', { name: 'Field notes on slow reading' })).toBeTruthy();
    expect(await within(captures).findByText('Reading slowly is a habit')).toBeTruthy();
    const mentions = within(banner).getByRole('list', { name: 'Mentions' });
    expect(within(mentions).getAllByRole('button').map((b) => b.textContent)).toEqual(['@topic.slow-reading', '@person.mara']);
    const related = await within(banner).findByRole('list', { name: 'Related' });
    expect(within(related).getByRole('button').textContent).toBe('Notes on pacing, week 3 · 9 months ago');
    const open = await within(banner).findByRole('link', { name: 'Open in ctxt (opens in a new tab)' });
    expect(open.getAttribute('href')).toBe('http://localhost:8080/ui/');
    expect(open.getAttribute('target')).toBe('_blank');
    expect(source.calls).toContain('thisPage.related p1 profile=');

    fireEvent.click(hide);
    const details = within(banner).getByRole('button', { name: 'Details' });
    expect(document.activeElement).toBe(details);
    expect(within(banner).queryByRole('list')).toBeNull();
  });

  it("the page's title gives way to its date: it may shrink and is cut with an ellipsis", () => {
    mount();
    fireEvent.click(screen.getByRole('button', { name: 'Details' }));
    const captures = screen.getByRole('list', { name: 'Captures from this page' });
    const title = within(captures).getAllByRole('button')[0];
    const classes = title.className.split(/\s+/);
    // The button base does not shrink: the row's own classes must undo it.
    expect(classes).toEqual(expect.arrayContaining(['min-w-0', 'shrink', 'grow']));
    expect(classes).not.toContain('shrink-0');
    // Cut inside: the button does not clip, so its 24px target reaches past its drawn line.
    expect(classes).not.toContain('truncate');
    expect(classes).toContain('target-24');
    expect(title.firstElementChild!.className.split(/\s+/)).toEqual(expect.arrayContaining(['block', 'truncate']));
  });

  it('an object that is not the page object shows its own type', () => {
    mount({}, { keyed: false });
    fireEvent.click(screen.getByRole('button', { name: 'Details' }));
    const captures = screen.getByRole('list', { name: 'Captures from this page' });
    expect(within(captures).queryByText('page')).toBeNull();
  });

  it('no server UI: no Open in ctxt; no related rows: no Related heading', async () => {
    mount({ uiLink: null, pageRelated: { p1: { items: [] } } });
    fireEvent.click(screen.getByRole('button', { name: 'Details' }));
    await screen.findByRole('list', { name: 'Captures from this page' });
    await waitFor(() => expect(screen.queryByRole('heading', { name: 'Related' })).toBeNull());
    expect(screen.queryByRole('link', { name: /^Open in ctxt/ })).toBeNull();
  });

  it('a mention opens its entity in the panel', () => {
    const { history } = mount();
    fireEvent.click(screen.getByRole('button', { name: 'Details' }));
    fireEvent.click(screen.getByRole('button', { name: '@person.mara' }));
    expect(history.location()).toBe('/entities/person.mara');
  });

  it('a mention the server sends as ns/name reads @ns.name; it still opens by its slug', () => {
    const page = object('p1', { summaries: ['Field notes on slow reading'], created_at: NINE_MONTHS, mentions: ['ctxt://entity/topic/slow-reading'] });
    const history = createMemoryHistory('/');
    render(
      <DataProvider source={fakeSource({ objects: [page] })}>
        <RouteRoot history={history} home={<CapturedBefore object={page} total={1} keyed now={NOW} />} />
      </DataProvider>,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Details' }));
    const mentions = screen.getByRole('list', { name: 'Mentions' });
    expect(within(mentions).getAllByRole('button').map((b) => b.textContent)).toEqual(['@topic.slow-reading']);
    fireEvent.click(within(mentions).getByRole('button', { name: '@topic.slow-reading' }));
    expect(history.location()).toBe(`/entities/${encodeURIComponent('topic/slow-reading')}`);
  });
});

describe('Captured before banner, design values', () => {
  const cls = (el: Element) => (el.getAttribute('class') ?? '').split(/\s+/);
  /** The toggle's drawn mark: a text triangle, hidden from its name. */
  const mark = (el: Element) => el.querySelector('[aria-hidden]');

  it('closed: Details 13/16 with the text triangle ▾, no icon; the title row sets no height of its own', () => {
    mount();
    const banner = screen.getByRole('region', { name: 'Captured before' });
    const details = within(banner).getByRole('button', { name: 'Details' });
    expect(cls(details)).toContain('text-small/4');
    expect(details.querySelector('svg')).toBeNull();
    expect(mark(details)?.textContent).toBe('▾');
    expect(cls(within(banner).getByRole('heading', { level: 2 }).parentElement!)).not.toContain('min-h-8');
  });

  it('Details keeps 4px each side; Hide details ends at the padding and overhangs the title row by 4px each way', () => {
    mount();
    const banner = screen.getByRole('region', { name: 'Captured before' });
    const details = within(banner).getByRole('button', { name: 'Details' });
    expect(cls(details)).toContain('px-1');
    fireEvent.click(details);
    const hide = within(banner).getByRole('button', { name: 'Hide details' });
    expect(cls(hide)).toEqual(expect.arrayContaining(['px-0', '-my-1', 'min-h-6']));
    expect(cls(hide)).not.toContain('px-1');
  });

  it('open: Hide details 12/16 with the text triangle ▴ in the title row; Open in ctxt 13/16, no icon', async () => {
    mount({ uiLink: 'http://localhost:8080/ui/' });
    const banner = screen.getByRole('region', { name: 'Captured before' });
    fireEvent.click(within(banner).getByRole('button', { name: 'Details' }));
    const hide = within(banner).getByRole('button', { name: 'Hide details' });
    expect(cls(hide)).toEqual(expect.arrayContaining(['text-label', 'min-h-6']));
    expect(hide.querySelector('svg')).toBeNull();
    expect(mark(hide)?.textContent).toBe('▴');
    const open = await within(banner).findByRole('link', { name: 'Open in ctxt (opens in a new tab)' });
    expect(cls(open)).toContain('text-small/4');
    expect(open.querySelector('svg')).toBeNull();
  });
});
