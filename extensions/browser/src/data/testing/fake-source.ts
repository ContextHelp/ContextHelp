import type { EntitySummary, Job, KnowledgeObject, Profile } from '../../api/types';
import type { PendingView } from '../../services/pending';
import type { RelatedAnswer } from '../../assist/related';
import type {
  CaptureSummary,
  ConnectionState,
  KnowledgeSource,
  PageCapturesView,
  PageView,
  RelatedView,
  SpreadView,
  SearchParams,
  ServerCapture,
  SourceChange,
} from '../source';

export interface FakeList {
  id: string;
  title: string;
  items: KnowledgeObject[];
}

/** In-memory KnowledgeSource for tests: records calls, serves fixtures. Test-only. */
export interface FakeSource extends KnowledgeSource {
  calls: string[];
  /** Simulate a change made elsewhere (another page, the worker). */
  emit(change: SourceChange): void;
  /** What related answers from now on. */
  setRelated(answer: RelatedAnswer): void;
}

export function object(id: string, extra: Partial<KnowledgeObject> = {}): KnowledgeObject {
  return {
    id,
    type: 'article',
    summaries: [`Title of ${id}`],
    created_at: '2026-11-01T00:00:00Z',
    updated_at: '2026-11-02T00:00:00Z',
    ...extra,
  };
}

export interface FakeData {
  /** Search results per profile ('' = none); paged by `pageSize`. */
  results?: Record<string, KnowledgeObject[]>;
  pageSize?: number;
  objects?: KnowledgeObject[];
  entities?: EntitySummary[];
  backlinks?: Record<string, KnowledgeObject[]>;
  lists?: FakeList[];
  /** The active tab's page as the worker reads it; absent: a page not captured yet titled "Untitled". */
  page?: PageView;
  /** The page sections' related answers by object id. */
  pageRelated?: Record<string, RelatedView>;
  /** The page's highlight captures; absent: none. */
  pageCaptures?: PageCapturesView;
  /** Stance spread answers by mention slug; absent: an empty spread. */
  spreads?: Record<string, SpreadView>;
  /** Search results per query, ahead of `results` (any profile). */
  resultsByQuery?: Record<string, KnowledgeObject[]>;
  /** What the UI probe answers; absent: the source cannot probe. */
  uiLink?: string | null;
  jobs?: Job[];
  profiles?: Profile[];
  captures?: CaptureSummary[];
  /** The server's recent capture jobs. */
  recent?: ServerCapture[];
  /** The session's profile (picked, else the default) as the source answers it. */
  activeProfile?: string | null;
  /** The options default the session reports. */
  defaultProfile?: string | null;
  /** The worker could not read the options default (and no pick applies). */
  defaultUnreadable?: boolean;
  /** The saved server's name the session reports; absent: none. */
  server?: string | null;
  /** The session reports a server it cannot name (unreadable setting, no host in it). */
  serverUnknown?: boolean;
  /** Origin of the saved server the session reports; absent: unknown. */
  serverOrigin?: string;
  /** What the connection test answers; absent: the source has no test. */
  connection?: ConnectionState;
  /** Whether the caller is the owner; absent: the source cannot tell. */
  owner?: boolean;
  /** The pending captures of every tab; null: none; absent: the source has no pending service. */
  pending?: PendingView | null;
  /** What the related read answers; absent (and not failing): the source has no related read. */
  related?: RelatedAnswer;
  /** Methods that throw NotSupported, by name (`search`, `entities.backlinks`, …). */
  unsupported?: string[];
  /** Methods that reject with the given error, by name (`captures.recent`, …). */
  failing?: Record<string, unknown>;
}

export function fakeSource(data: FakeData = {}): FakeSource {
  const calls: string[] = [];
  const listeners = new Set<(c: SourceChange) => void>();
  let active = data.activeProfile ?? null;
  let defaultProfile = data.defaultProfile ?? null;

  function call<T>(name: string, detail: string, value: () => T): Promise<T> {
    calls.push(detail ? `${name} ${detail}` : name);
    if (data.unsupported?.includes(name)) {
      const e = new Error(`${name} not supported`);
      e.name = 'NotSupported';
      return Promise.reject(e);
    }
    if (data.failing && name in data.failing) return Promise.reject(data.failing[name]);
    try {
      return Promise.resolve(value());
    } catch (e) {
      return Promise.reject(e);
    }
  }

  function page<T>(all: T[], cursor: string | undefined, size: number) {
    const start = cursor ? Number(cursor) : 0;
    const next = start + size;
    return { items: all.slice(start, next), cursor: next < all.length ? String(next) : undefined };
  }

  return {
    calls,
    emit: (c) => listeners.forEach((l) => l(c)),
    setRelated: (a) => void (data.related = a),
    ...(data.related || (data.failing && 'related' in data.failing)
      ? {
          related: {
            forDraft: (r) =>
              call(
                'related',
                `tab=${r.tabId} mentions=${(r.mentions ?? []).join(',')} content=${r.content ?? ''}`,
                () => data.related!,
              ),
          },
        }
      : {}),
    search: (q, p: SearchParams) =>
      call('search', `${q} profile=${p.profile ?? ''} cursor=${p.cursor ?? ''}`, () => {
        const all = data.resultsByQuery?.[q] ?? data.results?.[p.profile ?? ''] ?? [];
        return { ...page(all, p.cursor, data.pageSize ?? p.limit), total: all.length };
      }),
    objects: {
      get: (id) =>
        call('objects.get', id, () => {
          const o = data.objects?.find((x) => x.id === id);
          if (!o) throw new Error(`no object ${id}`);
          return o;
        }),
    },
    entities: {
      get: (slug) =>
        call('entities.get', slug, () => data.entities?.find((e) => e.slug === slug) ?? { slug }),
      backlinks: (slug, params) =>
        call('entities.backlinks', `${slug} cursor=${params?.cursor ?? ''}`, () =>
          page(data.backlinks?.[slug] ?? [], params?.cursor, data.pageSize ?? 50),
        ),
    },
    lists: {
      get: (id, params) =>
        call('lists.get', `${id} cursor=${params?.cursor ?? ''}`, () => {
          const l = data.lists?.find((x) => x.id === id);
          if (!l) throw new Error(`no list ${id}`);
          return { id: l.id, title: l.title, ...page(l.items, params?.cursor, data.pageSize ?? 50) };
        }),
    },
    thisPage: {
      view: (params) =>
        call('thisPage.view', `profile=${params?.profile ?? ''}`, () => data.page ?? { url: 'https://example.com/post', title: 'Untitled', total: 0 }),
      related: (params) =>
        call('thisPage.related', `${params.objectId} profile=${params.profile ?? ''}`, () => data.pageRelated?.[params.objectId] ?? { items: [] }),
      captures: (params) =>
        call(
          'thisPage.captures',
          `profile=${params?.profile ?? ''}`,
          () => data.pageCaptures ?? { items: [], missing: [], overLimit: 0, moreOnServer: false },
        ),
      stanceSpread: (params) =>
        call(
          'thisPage.stanceSpread',
          `${params.objectId} ${params.slug} profile=${params.profile ?? ''}`,
          () =>
            data.spreads?.[params.slug] ?? {
              total: 0,
              byStance: { agree: 0, 'lean-agree': 0, neutral: 0, 'lean-disagree': 0, disagree: 0, none: 0 },
            },
        ),
    },
    ...(data.uiLink !== undefined ? { uiLink: () => call('uiLink', '', () => data.uiLink!) } : {}),
    jobs: {
      list: ({ cursor }) =>
        call('jobs.list', cursor ?? '', () => page(data.jobs ?? [], cursor, data.pageSize ?? 50)),
    },
    profiles: () => call('profiles', '', () => data.profiles ?? []),
    captures: {
      list: () => call('captures.list', '', () => data.captures ?? []),
      recent: () => call('captures.recent', '', () => data.recent ?? []),
      retry: (id) => call('captures.retry', id, () => undefined),
      resend: (id) => call('captures.resend', id, () => undefined),
      discard: (id) =>
        call('captures.discard', id, () => {
          data.captures = data.captures?.filter((c) => c.id !== id);
          if (data.pending) {
            const left = data.pending.captures.filter((c) => c.id !== id);
            data.pending = left.length ? { ...data.pending, captures: left } : null;
          }
        }),
    },
    ...(data.pending !== undefined
      ? {
          pending: {
            // The target is the worker's: the session's pick, else the view's.
            forTab: (tabId: number) =>
              call('pending.forTab', String(tabId), () => (data.pending ? { ...data.pending, profile: active ?? data.pending.profile } : null)),
            remove: (sittingId: string, captureId: string) =>
              call('pending.remove', `${sittingId} ${captureId}`, () => {
                if (!data.pending || data.pending.sittingId !== sittingId) return;
                const left = data.pending.captures.filter((c) => c.id !== captureId);
                data.pending = left.length ? { ...data.pending, captures: left } : null;
              }),
            carry: (sittingId: string, carry: { hints: string[]; mentions: string[] }) =>
              call('pending.carry', [sittingId, ...carry.hints.map((h) => `#${h}`), ...carry.mentions].join(' '), () => {
                if (data.pending) data.pending = { ...data.pending, carry: { hints: [...carry.hints], mentions: [...carry.mentions] } };
              }),
            capture: (sittingId: string, opts?: { confirmed?: boolean }) =>
              call('pending.capture', `${sittingId}${opts?.confirmed ? ' confirmed' : ''}`, () => {
                const count = data.pending?.captures.length ?? 0;
                data.pending = null;
                return { count };
              }),
            selectAllItems: (sittingId: string, opts?: { confirmed?: boolean }) =>
              call('pending.selectAllItems', `${sittingId}${opts?.confirmed ? ' confirmed' : ''}`, () => {
                const scope = data.pending?.scope;
                if (data.pending && scope?.onPage !== undefined) data.pending = { ...data.pending, scope: { ...scope, selected: scope.onPage } };
              }),
            discardAll: (sittingId: string) =>
              call('pending.discardAll', sittingId, () => {
                data.pending = null;
              }),
          },
        }
      : {}),
    session: {
      get: () =>
        call('session.get', '', () => ({
          activeProfile: active ?? defaultProfile,
          defaultProfile,
          ...(data.defaultUnreadable ? { defaultUnreadable: true } : {}),
          ...(data.server !== undefined ? { server: data.server } : {}),
          ...(data.serverUnknown ? { serverUnknown: true } : {}),
          ...(data.serverOrigin ? { serverOrigin: data.serverOrigin } : {}),
        })),
      setActiveProfile: (slug) =>
        call('session.setActiveProfile', slug ?? '', () => {
          active = slug;
        }),
      ...(data.unsupported?.includes('session.makeDefault')
        ? {}
        : {
            makeDefault: (slug: string) =>
              call('session.makeDefault', slug, () => {
                defaultProfile = slug;
              }),
          }),
    },
    ...(data.connection !== undefined
      ? { connection: { test: () => call('connection.test', '', () => data.connection!) } }
      : {}),
    ...(data.owner !== undefined ? { caller: { isOwner: () => call('caller.isOwner', '', () => data.owner!) } } : {}),
    subscribe(l) {
      listeners.add(l);
      return () => listeners.delete(l);
    },
  };
}
