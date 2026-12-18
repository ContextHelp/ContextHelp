/**
 * Dashboard readiness: the sidebar's route components mounted
 * the way a full-tab page will mount them. A generic full-width container,
 * hash history, one DataProvider over the RPC source, the worker's
 * knowledge and page contracts faked. Nothing from src/entrypoints: no
 * sidebar header, no panel, no memory history.
 */
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import type { EntitySummary } from '../src/api/types';
import { DataProvider } from '../src/data/provider';
import { createRpcSource } from '../src/data/rpc-source';
import { NotSupported, type KnowledgeSource } from '../src/data/source';
import { object } from '../src/data/testing/fake-source';
import { createHashHistory, type RouteHistory } from '../src/routes/history';
import { RouteRoot } from '../src/routes/RouteRoot';
import type { KnowledgeService } from '../src/services/knowledge';
import type { PageCapturesView, PageService, PageView, RelatedView, SpreadView } from '../src/services/page';

const ARTICLE = object('o1', {
  summaries: ['Known article\nWhy it matters'],
  tags: [{ label: 'rust' }],
  status: 'ready',
  profile_id: 'work',
  source: 'https://example.test/article',
  mentions: ['ctxt://entity/people.ada'],
});
const RELATED = object('r1', { summaries: ['Related one'] });
const RESULT = object('s1', { summaries: ['Search hit'] });
const BACKLINK = object('b1', { summaries: ['Backlink one'] });
const OBJECTS = [ARTICLE, RELATED, RESULT, BACKLINK];
const ENTITIES: EntitySummary[] = [{ slug: 'people.ada', title: 'Ada' }];

const page = <T,>(items: T[]) => ({ items });

/** The worker's knowledge contract, faked: reads served, methods with no server side refused. */
function fakeKnowledge(calls: string[]): KnowledgeService {
  const rec = (name: string, args: unknown[]) => calls.push(`${name} ${JSON.stringify(args)}`);
  return {
    search: async (...args) => {
      rec('search', args);
      return { ...page(args[0] === 'rust' ? [RESULT] : []), total: args[0] === 'rust' ? 1 : 0 };
    },
    objects: {
      get: async (id) => {
        rec('objects.get', [id]);
        const o = OBJECTS.find((x) => x.id === id);
        if (!o) throw new Error(`no object ${id}`);
        return o;
      },
      patch: async (id) => {
        rec('objects.patch', [id]);
        throw new NotSupported('objects.patch');
      },
      history: async (id) => {
        rec('objects.history', [id]);
        throw new NotSupported('objects.history');
      },
    },
    entities: {
      get: async (slug) => {
        rec('entities.get', [slug]);
        return ENTITIES.find((e) => e.slug === slug) ?? { slug };
      },
      backlinks: async (...args) => {
        rec('entities.backlinks', args);
        return page(args[0] === 'people.ada' ? [BACKLINK] : []);
      },
    },
    lists: {
      get: async (id) => {
        rec('lists.get', [id]);
        throw new NotSupported('lists.get');
      },
    },
    jobs: {
      list: async (...args) => {
        rec('jobs.list', args);
        return page([]);
      },
    },
  };
}

/** The worker's page contract, faked: the active tab was captured as ARTICLE, with one own highlight. */
function fakePage(calls: string[]): PageService {
  return {
    view: async (params): Promise<PageView> => {
      calls.push(`page.view ${JSON.stringify(params)}`);
      return { url: 'https://example.com/post', title: 'Tab title', total: 1, object: ARTICLE };
    },
    related: async (params): Promise<RelatedView> => {
      calls.push(`page.related ${JSON.stringify(params)}`);
      return params.objectId === ARTICLE.id ? { items: [RELATED] } : { items: [] };
    },
    captures: async (params): Promise<PageCapturesView> => {
      calls.push(`page.captures ${JSON.stringify(params)}`);
      return {
        items: [{ id: 'h1', quote: 'A quoted line', stance: 'agree', note: 'Fair point', own: true, capturedAt: '2026-01-01T00:00:00Z' }],
        missing: [],
        overLimit: 0,
        moreOnServer: false,
      };
    },
    stanceSpread: async (params): Promise<SpreadView> => {
      calls.push(`page.stanceSpread ${JSON.stringify(params)}`);
      return { total: 2, byStance: { agree: 1, 'lean-agree': 0, neutral: 0, 'lean-disagree': 0, disagree: 1, none: 0 } };
    },
    uiLink: async () => null,
  };
}

const unused = (): never => {
  throw new Error('not used by the route components');
};

function source(calls: string[]): KnowledgeSource {
  return createRpcSource({
    knowledge: fakeKnowledge(calls),
    page: fakePage(calls),
    capture: { list: unused, recent: unused, retry: unused, resend: unused, discard: unused },
    profiles: async (): Promise<never[]> => [],
  });
}

/** A full-tab page: hash history, one provider, a container that is not a side panel. */
function mountDashboard(path: string) {
  window.location.hash = path;
  const history = createHashHistory(window);
  const calls: string[] = [];
  render(
    <main data-testid="dashboard" className="w-full" style={{ width: '1440px' }}>
      <DataProvider source={source(calls)}>
        <RouteRoot history={history} home={<p>dashboard home</p>} />
      </DataProvider>
    </main>,
  );
  return { history, calls };
}

/** The route as the address bar shows it. */
const hash = () => window.location.hash;

async function atRoute(history: RouteHistory, path: string) {
  await waitFor(() => expect(history.location()).toBe(path));
  expect(hash()).toBe(`#${path}`);
}

const section = (name: string) => screen.findByRole('region', { name });

afterEach(() => {
  window.location.hash = '';
});

describe('dashboard readiness: route components in a full-width page with hash history', () => {
  it('object: renders title, type, summary, tags and source from the knowledge contract', async () => {
    const { calls } = mountDashboard('/objects/o1');
    expect(await screen.findByRole('heading', { name: 'Known article', level: 2 })).toBeTruthy();
    expect(screen.getByText('article')).toBeTruthy();
    expect(screen.getByText('Why it matters')).toBeTruthy();
    expect(screen.getByRole('list', { name: 'Tags' }).textContent).toContain('#rust');
    expect(screen.getByRole('link', { name: 'https://example.test/article' })).toBeTruthy();
    expect(calls).toContain('objects.get ["o1"]');
  });

  it('this page: the page object and its related list; a related row opens its object in the hash', async () => {
    const { history, calls } = mountDashboard('/page');
    const thisPage = await section('This page');
    expect(await within(thisPage).findByRole('button', { name: 'Known article' })).toBeTruthy();
    expect(within(thisPage).getByText('Profile: work')).toBeTruthy();
    const captures = await within(thisPage).findByRole('list', { name: 'Captures from this page' });
    expect(within(captures).getByText('A quoted line')).toBeTruthy();
    expect(within(thisPage).getByRole('radiogroup', { name: 'Filter by stance' })).toBeTruthy();
    const spread = await within(thisPage).findByRole('list', { name: 'Stance spread' });
    expect(within(spread).getByText('@people.ada')).toBeTruthy();
    expect(calls).toContain('page.stanceSpread {"objectId":"o1","slug":"people.ada"}');
    const related = await section('Related');
    fireEvent.click(await within(related).findByRole('button', { name: 'Related one' }));
    await atRoute(history, '/objects/r1');
    expect(await screen.findByRole('heading', { name: 'Related one' })).toBeTruthy();
    expect(calls).toContain('page.related {"objectId":"o1"}');
  });

  it('this page: a mention opens its entity and backlinks', async () => {
    const { history } = mountDashboard('/page');
    const thisPage = await section('This page');
    fireEvent.click(await within(thisPage).findByRole('button', { name: '@people.ada' }));
    await atRoute(history, '/entities/people.ada');
    expect(await screen.findByRole('heading', { name: 'Ada' })).toBeTruthy();
    fireEvent.click(await screen.findByRole('button', { name: 'Backlink one' }));
    await atRoute(history, '/objects/b1');
    expect(await screen.findByRole('heading', { name: 'Backlink one' })).toBeTruthy();
  });

  it('browse: searches the query, a new query moves the hash, a result opens its object', async () => {
    const { history, calls } = mountDashboard('/browse?q=nothing');
    expect(await screen.findByText('No results.')).toBeTruthy();
    expect(calls.some((c) => c.startsWith('search ["nothing"'))).toBe(true);
    fireEvent.change(screen.getByRole('searchbox', { name: 'Search' }), { target: { value: 'rust' } });
    fireEvent.submit(screen.getByRole('search'));
    await atRoute(history, '/browse?q=rust');
    fireEvent.click(await screen.findByRole('button', { name: 'Search hit' }));
    await atRoute(history, '/objects/s1');
    expect(await screen.findByRole('heading', { name: 'Search hit' })).toBeTruthy();
  });

  it('back returns through the hash to the previous view', async () => {
    const { history } = mountDashboard('/page');
    fireEvent.click(await within(await section('Related')).findByRole('button', { name: 'Related one' }));
    await screen.findByRole('heading', { name: 'Related one' });
    act(() => screen.getByRole('button', { name: 'Back' }).click());
    await atRoute(history, '/page');
    expect(await section('This page')).toBeTruthy();
  });

  it('a link into the page (the address bar, a bookmark) opens its route', async () => {
    mountDashboard('/');
    expect(screen.getByText('dashboard home')).toBeTruthy();
    act(() => {
      window.location.hash = '#/objects/r1';
      window.dispatchEvent(new HashChangeEvent('hashchange'));
    });
    expect(await screen.findByRole('heading', { name: 'Related one' })).toBeTruthy();
  });

  it('a contract method with no server side is hidden, not an error (lists)', async () => {
    const { calls } = mountDashboard('/lists/l1');
    expect(await screen.findByText('Lists are not available on this server.')).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(calls).toContain('lists.get ["l1"]');
  });

  /** What each view shows once every read under it has answered. */
  const settled: Record<string, () => Promise<unknown>> = {
    '/objects/o1': () => screen.findByRole('heading', { name: 'Known article', level: 2 }),
    '/page': async () => {
      await screen.findByRole('list', { name: 'Captures from this page' });
      await screen.findByRole('list', { name: 'Stance spread' });
      await within(await section('Related')).findByRole('button', { name: 'Related one' });
    },
    '/browse?q=rust': () => screen.findByRole('button', { name: 'Search hit' }),
    '/entities/people.ada': () => screen.findByRole('button', { name: 'Backlink one' }),
  };

  it.each(Object.keys(settled))(
    '%s takes its width from the container: no panel width anywhere in the view',
    async (path) => {
      mountDashboard(path);
      await settled[path]();
      await waitFor(() => expect(screen.queryAllByRole('status', { name: 'Loading' })).toHaveLength(0));
      const root = within(screen.getByTestId('dashboard')).getByTestId('route-root');
      expect(root.className).toContain('w-full');
      const fixed = /(^|\s)(min-|max-)?w-(\[[^\]]+\]|[1-9][\d.]*|xs|sm|md|lg|xl|\dxl|prose|screen-\w+)(\s|$)/;
      const offenders = [root, ...root.querySelectorAll<HTMLElement>('*')].filter(
        (el) => fixed.test(el.getAttribute('class') ?? '') || /(^|;)\s*(min-|max-)?width\s*:/.test(el.getAttribute('style') ?? ''),
      );
      expect(offenders.map((el) => `${el.tagName} ${el.getAttribute('class')}`)).toEqual([]);
    },
  );
});
