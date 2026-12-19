import type { EntityStanceLookup, LookupResponse, PageCapturesLookup } from '../api/client';
import type { KnowledgeObject } from '../api/types';
import { Unreachable } from '../api/errors';
import { eventKind, type ServerEvent } from '../api/sse';
import { originOf } from '../models/captures';
import { mentionSlug } from '../routes/targets';
import type { LookupScope, LookupStore } from '../models/lookups';
import { domainAllowed, isLocalhost, lookupsAllowed } from '../models/settings';
import type { Lookup, LookupService, LookupStatus } from '../services/contracts';
import type { PageBlock } from '../services/page';
import { hasCredentialQueryKey, isCapturable, normalizeUrl } from '../url/normalize';

/** Objects a URL lookup asks for; the count comes from `total`. */
export const LOOKUP_LIMIT = 5;
/** Objects read per page when the first answer does not hold them all (for the earliest date). */
const LOOKUP_PAGE = 100;
/** Objects read at most for the earliest date. */
const LOOKUP_DATES_MAX = 1000;

/** Prefix of the history probe's nonce: a source no page has. */
const PROBE_SOURCE = 'ctxt-history-probe:';

/** What a lookup runs with, read afresh for each one. Worker only. */
export interface LookupContext {
  /** The server in effect. */
  serverUrl: string;
  /** The active profile for that server; empty for none. */
  profile: string;
  /** Saved choice; in effect only for a local server (`lookupsAllowed`). */
  lookupsEnabled: boolean;
  domainAllow: string[];
  domainDeny: string[];
  /** A client for `serverUrl` with the token bound to it. */
  api: {
    lookup(q: string, opts?: { limit?: number; offset?: number; profile?: string }): Promise<LookupResponse>;
    object(id: string): Promise<KnowledgeObject>;
    /** The page-captures lookup, for repaint. */
    pageCaptures(source: string): Promise<PageCapturesLookup>;
    /** The stance spread of an entity, for the sidebar. */
    entityStance(slug: string): Promise<EntityStanceLookup>;
  };
}

/** A URL that may be looked up now, canonical, and the server and profile it would go to. */
export interface LookupTarget {
  url: string;
  scope: LookupScope;
}

export interface LookupWorkerDeps {
  store: LookupStore;
  context(): Promise<LookupContext>;
  /** Whether the runtime `tabs` grant is held: no URL is looked up without it. */
  tabsGranted(): Promise<boolean>;
  /** The history probe's random part. */
  nonce?: () => string;
}

/** How a server answered the history probe. */
type Probe = 'confirmed' | 'refused';

/**
 * A page lookup: why nothing was sent, or what the server holds for the
 * page: `keyedId` names the page object (see `LookupEntry.keyedId`), and
 * `capturedAt` is the earliest `created_at` among the objects found.
 */
export type PageLookup =
  | { blocked: PageBlock }
  | { blocked?: undefined; url: string; total: number; objectIds: string[]; keyedId?: string; capturedAt?: string };

/** A related search for a page's object: why nothing was sent, or the objects found (the object itself left out). */
export type RelatedLookup = { blocked: PageBlock } | { blocked?: undefined; items: KnowledgeObject[] };

/** The stance spread of a mention of a page's object: why nothing was sent, or the server's answer. */
export type SpreadLookup = { blocked: PageBlock } | { blocked?: undefined; spread: EntityStanceLookup };

type Blocked = { blocked: PageBlock };

/** A URL lookup in flight; `dropped` once the page was invalidated meanwhile. */
interface Flight {
  url: string;
  dropped: boolean;
  answer: Promise<PageLookup>;
}

/**
 * The canonical URL to look up, or null when the page may not be looked
 * up: not http(s), unparsable, or with a credential-shaped query key
 * (ADR-092 rule 8). A quote or backslash would need escaping inside the
 * RSQL string: such a URL is skipped too.
 */
export function lookupUrl(raw: string): string | null {
  if (!isCapturable(raw)) return null;
  try {
    if (hasCredentialQueryKey(raw)) return null;
    const url = normalizeUrl(raw);
    return /["\\]/.test(url) ? null : url;
  } catch {
    return null;
  }
}

/**
 * The search a URL lookup sends for a canonical URL: objects whose source
 * is that URL, or whose source key is (RSQL `,` is OR). Extension
 * captures post the tab URL as is with the canonical URL as source key,
 * so a page captured from a URL with tracking keys or a fragment is found
 * through the key; a selection's key (`<url>#sel:<hash>`) matches
 * neither term. `url` comes from `lookupUrl`: no quote, no backslash.
 */
export function lookupQuery(url: string): string {
  return `source=="${url}",source_key=="${url}"`;
}

/** The values a lookup query asks for, in term order. */
export function lookupTerms(q: string): string[] {
  return [...q.matchAll(/=="([^"]*)"/g)].map((m) => m[1]);
}

/** The earliest `created_at` a `Date` reads among `objects`, as the server wrote it; else undefined. */
function earliest(objects: Array<Pick<KnowledgeObject, 'created_at'>>): string | undefined {
  let first: { at: string; t: number } | undefined;
  for (const { created_at: at } of objects) {
    const t = typeof at === 'string' ? Date.parse(at) : NaN;
    if (Number.isFinite(t) && (!first || t < first.t)) first = { at, t };
  }
  return first?.at;
}

/**
 * When the page at `url` was first captured, as its lookup found it (gate
 * and cache included): null while lookups are not in effect or nothing was
 * found. No object is read for it.
 */
export async function capturedBefore(lookups: Pick<LookupWorker, 'page'>, url: string): Promise<string | null> {
  const found = await lookups.page(url);
  return found.blocked ? null : (found.capturedAt ?? null);
}

function canonical(raw: string): string | null {
  try {
    return normalizeUrl(raw);
  } catch {
    return null;
  }
}

function field(e: ServerEvent, name: string): string | null {
  const v = typeof e.data === 'object' && e.data !== null ? (e.data as Record<string, unknown>)[name] : undefined;
  return typeof v === 'string' && v !== '' ? v : null;
}

const warn = (what: string, err: unknown) =>
  console.warn(`lookup: ${what}:`, (err as { kind?: string })?.kind ?? (err instanceof Error ? err.name : 'error'));

/**
 * URL lookups: what the server knows about a page, from the
 * `lookups` cache while fresh, else from GET /search with history=false.
 *
 * Gated on settings read afresh, and read again right before the URL is
 * sent: lookups on and the server local (`lookupsAllowed`), the `tabs`
 * grant held, the page's domain allowed, the URL neither credential-shaped
 * nor anything but http(s). Before the first URL goes to a server, and
 * again after a server change, one search for a random nonce checks that
 * the server honours history=false; URLs go only to a server that
 * confirmed with `X-Search-History: off`. A later answer without the
 * header turns lookups off for that server. The probe answer is kept in
 * memory: one probe per server per worker lifetime.
 *
 * Answers are kept only while lookups are in effect: `forget` (lookups
 * turned off, the domain lists or the `tabs` grant changed) and
 * `serverChanged` clear the cache and drop answers still in flight;
 * `sweep` (worker start) prunes expired entries, or clears all when
 * lookups are not in effect.
 *
 * Served to extension pages only; content scripts never reach it.
 */
export class LookupWorker implements LookupService {
  private readonly probes = new Map<string, Probe>();
  private readonly probing = new Map<string, Promise<Probe | null>>();
  private readonly inflight = new Map<string, Flight>();
  private readonly recorded = new Set<(serverOrigin: string) => void>();
  // Bumped on a server change: answers from before it are not kept.
  private epoch = 0;

  constructor(private readonly deps: LookupWorkerDeps) {}

  /**
   * Calls `fn` with the server's origin each time a server is found to
   * record history (the probe or a later answer without
   * `X-Search-History: off`), so what was fetched from it can go at once.
   * Returns the unsubscribe.
   */
  onHistoryRecorded(fn: (serverOrigin: string) => void): () => void {
    this.recorded.add(fn);
    return () => this.recorded.delete(fn);
  }

  /** `origin` records history: nothing more goes to it, and the listeners hear of it. */
  private refuse(origin: string): void {
    const known = this.probes.get(origin) === 'refused';
    this.probes.set(origin, 'refused');
    if (known) return;
    for (const fn of [...this.recorded]) {
      try {
        fn(origin);
      } catch (err) {
        warn('history listener', err);
      }
    }
  }

  /**
   * Whether lookups are in effect for the configured server (on, and the
   * server local); not while a setting cannot be read.
   */
  async active(): Promise<boolean> {
    try {
      return inEffect(await this.deps.context());
    } catch {
      return false;
    }
  }

  async status(): Promise<LookupStatus> {
    const ctx = await this.deps.context();
    if (!inEffect(ctx)) return 'off';
    const probe = this.probes.get(originOf(ctx.serverUrl));
    return probe === 'confirmed' ? 'on' : probe === 'refused' ? 'history-recorded' : 'unchecked';
  }

  async forUrl(raw: string): Promise<Lookup | null> {
    try {
      const r = await this.page(raw);
      return r.blocked ? null : { url: r.url, total: r.total };
    } catch (err) {
      warn('request', err);
      return null;
    }
  }

  /**
   * `forUrl` for the sidebar: the same rules and cache, with the reason when
   * nothing was sent and the ids of the objects found. Rejects when the
   * server cannot be reached.
   */
  async page(raw: string): Promise<PageLookup> {
    const gate = await this.gate(raw);
    if ('blocked' in gate) return gate;
    const { url, ctx } = gate;
    const scope: LookupScope = { serverOrigin: originOf(ctx.serverUrl), profile: ctx.profile };
    const hit = await this.deps.store.fresh(url, scope);
    if (hit)
      return {
        url,
        total: hit.total,
        objectIds: hit.objectIds,
        ...(hit.keyedId ? { keyedId: hit.keyedId } : {}),
        ...(hit.capturedAt ? { capturedAt: hit.capturedAt } : {}),
      };

    const key = JSON.stringify([scope.serverOrigin, scope.profile, url]);
    const pending = this.inflight.get(key);
    if (pending) return pending.answer;
    const flight: Flight = { url, dropped: false, answer: Promise.resolve({ blocked: 'changed' }) };
    flight.answer = this.fetch(url, scope, ctx, flight).finally(() => {
      if (this.inflight.get(key) === flight) this.inflight.delete(key);
    });
    this.inflight.set(key, flight);
    return flight.answer;
  }

  /**
   * Whether a URL about `raw` may go to the server now, and why not: the
   * settings read afresh, and a server already known to record history.
   * The probe itself runs right before the first request.
   */
  private async gate(raw: string): Promise<{ blocked: PageBlock } | { url: string; ctx: LookupContext }> {
    const ctx = await this.deps.context();
    const server = this.serverGate(ctx);
    if (server && server !== 'history-recorded') return { blocked: server };
    if (!(await this.deps.tabsGranted())) return { blocked: 'no-grant' };
    const url = lookupUrl(raw);
    if (!url) return { blocked: 'not-lookable' };
    if (!domainAllowed(new URL(url).hostname, ctx.domainAllow, ctx.domainDeny)) return { blocked: 'domain' };
    // A server known to record history: nothing goes, not even a cached answer.
    if (server) return { blocked: server };
    return { url, ctx };
  }

  /**
   * The rules about the server alone, page or not: the server on this
   * computer (asked first: lookups cannot be turned on for any other),
   * lookups on, not known to record history. Null when all allow it.
   */
  private serverGate(ctx: LookupContext): PageBlock | null {
    if (!isLocalhost(ctx.serverUrl)) return 'remote-server';
    if (!inEffect(ctx)) return 'lookups-off';
    if (this.probes.get(originOf(ctx.serverUrl)) === 'refused') return 'history-recorded';
    return null;
  }

  /**
   * A typed search that must leave nothing in the server's history (the
   * omnibox's suggestions), under the server rules of a lookup: lookups
   * on, the server on this computer, the history probe confirmed (asked
   * first when this worker has not asked the server yet), the rules again
   * after it, same server and profile; sent with history=false. An answer
   * without `X-Search-History: off` is dropped and turns lookups off for
   * the server. No page is involved: the page rules (the `tabs` grant, the
   * domain lists) do not apply. Rejects when the server cannot be reached.
   */
  async search(q: string, limit: number): Promise<RelatedLookup> {
    const epoch = this.epoch;
    const first = await this.deps.context();
    const refused = this.serverGate(first);
    if (refused) return { blocked: refused };
    const scope: LookupScope = { serverOrigin: originOf(first.serverUrl), profile: first.profile };
    const probe = await this.probe(scope.serverOrigin, first);
    if (probe === null) throw new Unreachable('network');
    if (probe === 'refused') return { blocked: 'history-recorded' };
    const ctx = await this.deps.context();
    const again = this.serverGate(ctx);
    if (again) return { blocked: again };
    if (epoch !== this.epoch || originOf(ctx.serverUrl) !== scope.serverOrigin || ctx.profile !== scope.profile) {
      return { blocked: 'changed' };
    }
    const res = await ctx.api.lookup(q, { limit, ...(scope.profile ? { profile: scope.profile } : {}) });
    if (!res.historyOff) {
      this.refuse(scope.serverOrigin);
      return { blocked: 'history-recorded' };
    }
    if (epoch !== this.epoch) return { blocked: this.serverGate(await this.deps.context()) ?? 'changed' };
    return { items: res.data };
  }

  /**
   * Where `raw` would be looked up, when the gate allows it now: canonical
   * URL, server and profile; else the gate's reason. The probe is not run:
   * for a cache answer, fetched after the probe confirmed and wiped when it
   * no longer may.
   */
  async target(raw: string): Promise<Blocked | (LookupTarget & { blocked?: undefined })> {
    const g = await this.gate(raw);
    if ('blocked' in g) return g;
    return { url: g.url, scope: { serverOrigin: originOf(g.ctx.serverUrl), profile: g.ctx.profile } };
  }

  /**
   * One request about the page at `raw` other than the URL lookup (repaint's
   * page-captures lookup), through `request`, under the same rules: the
   * gate, the history probe (asked first when this worker has not asked the
   * server yet), the gate again after it, same server and profile. An
   * answer without `X-Search-History: off` is dropped and turns lookups off
   * for the server; one that arrived after the kept answers were wiped is
   * dropped too. Rejects when the server cannot be reached.
   */
  async send<R extends { historyOff: boolean }>(
    raw: string,
    request: (url: string, ctx: LookupContext) => Promise<R>,
  ): Promise<Blocked | (LookupTarget & { blocked?: undefined; res: R })> {
    const epoch = this.epoch;
    const first = await this.gate(raw);
    if ('blocked' in first) return first;
    const { url } = first;
    const scope: LookupScope = { serverOrigin: originOf(first.ctx.serverUrl), profile: first.ctx.profile };
    const probe = await this.probe(scope.serverOrigin, first.ctx);
    if (probe === null) throw new Unreachable('network');
    if (probe === 'refused') return { blocked: 'history-recorded' };
    const again = await this.recheck(raw, scope, epoch);
    if ('blocked' in again) return again;
    const res = await request(url, again.ctx);
    if (!res.historyOff) {
      this.refuse(scope.serverOrigin);
      return { blocked: 'history-recorded' };
    }
    if (epoch !== this.epoch) return this.stale(raw);
    return { url, scope, res };
  }

  /**
   * The gate again after a round trip: its reason when a rule now refuses,
   * `changed` when every rule allows it but the server, the profile or the
   * kept answers changed since `epoch`; else the settings in effect.
   */
  private async recheck(raw: string, scope: LookupScope, epoch: number): Promise<Blocked | { ctx: LookupContext }> {
    const g = await this.gate(raw);
    if ('blocked' in g) return g;
    if (epoch !== this.epoch || originOf(g.ctx.serverUrl) !== scope.serverOrigin || g.ctx.profile !== scope.profile) {
      return { blocked: 'changed' };
    }
    return { ctx: g.ctx };
  }

  /** Why an answer that arrived after `epoch` moved is not used: the gate's reason, else `changed`. */
  private async stale(raw: string): Promise<Blocked> {
    const g = await this.gate(raw);
    return 'blocked' in g ? g : { blocked: 'changed' };
  }

  /**
   * The sidebar's related search for the page at `raw`, under
   * the rules of `aboutObject`: the query is built from the object
   * (`build`; null asks nothing) and goes with history=false.
   */
  async related(
    raw: string,
    objectId: string,
    build: (o: KnowledgeObject) => string | null,
    limit: number,
  ): Promise<RelatedLookup> {
    const r = await this.aboutObject(raw, objectId, (o, scope) => {
      const q = build(o);
      if (!q) return null;
      return (ctx) => ctx.api.lookup(q, { limit, ...(scope.profile ? { profile: scope.profile } : {}) });
    });
    if (r.blocked) return r;
    return { items: r.res ? r.res.data.filter((x) => x.id !== objectId) : [] };
  }

  /**
   * The stance spread of `slug` for the sidebar, under
   * the rules of `aboutObject`: the object must carry the mention. The
   * slug comes from the page's object, so the request says what page is
   * open: it goes as a lookup does, with history=false.
   */
  async spread(raw: string, objectId: string, slug: string): Promise<SpreadLookup> {
    const r = await this.aboutObject(raw, objectId, (o) =>
      (o.mentions ?? []).some((m) => typeof m === 'string' && mentionSlug(m) === slug)
        ? (ctx) => ctx.api.entityStance(slug)
        : 'not-this-page',
    );
    if (r.blocked) return r;
    return r.res ? { spread: r.res } : { blocked: 'not-this-page' };
  }

  /**
   * A request about one of the page's objects, under the lookup rules:
   * the gate runs as for the page itself, `objectId` must be one the
   * lookup found for that page, and the server must have confirmed
   * `X-Search-History: off` (a cached page answer outlives the probe's
   * answer in memory: asked again if need be). The object is read and
   * `ask` turns it into the request (null asks nothing, a reason refuses);
   * the gate runs again before it is sent, same server and profile, and
   * nothing goes if the kept answers changed meanwhile. An answer without
   * the header is dropped and turns lookups off for the server; one that
   * arrived after the kept answers were wiped is dropped too.
   */
  private async aboutObject<R extends { historyOff: boolean }>(
    raw: string,
    objectId: string,
    ask: (o: KnowledgeObject, scope: LookupScope) => ((ctx: LookupContext) => Promise<R>) | PageBlock | null,
  ): Promise<Blocked | { blocked?: undefined; res: R | null }> {
    const epoch = this.epoch;
    const found = await this.page(raw);
    if (found.blocked) return found;
    if (!found.objectIds.includes(objectId)) return { blocked: 'not-this-page' };
    const first = await this.gate(raw);
    if ('blocked' in first) return first;
    const scope: LookupScope = { serverOrigin: originOf(first.ctx.serverUrl), profile: first.ctx.profile };
    const probe = await this.probe(scope.serverOrigin, first.ctx);
    if (probe === null) throw new Unreachable('network');
    if (probe === 'refused') return { blocked: 'history-recorded' };
    const ready = await this.recheck(raw, scope, epoch);
    if ('blocked' in ready) return ready;
    const send = ask(await ready.ctx.api.object(objectId), scope);
    if (send === null) return { res: null };
    if (typeof send === 'string') return { blocked: send };
    const again = await this.recheck(raw, scope, epoch);
    if ('blocked' in again) return again;
    const res = await send(again.ctx);
    if (!res.historyOff) {
      this.refuse(scope.serverOrigin);
      return { blocked: 'history-recorded' };
    }
    if (epoch !== this.epoch) return this.stale(raw);
    return { res };
  }

  /**
   * Drop the entry for the page at `raw`. A lookup of it already in flight
   * is not joined after this, and its answer is not kept.
   */
  async invalidate(raw: string): Promise<void> {
    const url = canonical(raw);
    if (!url) return;
    this.dropInflight(url);
    await this.deps.store.invalidate(url);
  }

  /** Lookups of `url` in flight: none is joined any more, and none keeps its answer. */
  private dropInflight(url: string): void {
    for (const [key, f] of this.inflight) {
      if (f.url !== url) continue;
      f.dropped = true;
      this.inflight.delete(key);
    }
  }

  /**
   * An event from the server's stream: object.ingested drops the entry for
   * its source URL, and object.ingested or object.updated the entries
   * listing its object, and lookups of those pages in flight. Resolves
   * the URLs dropped.
   */
  async onServerEvent(e: ServerEvent): Promise<string[]> {
    const kind = eventKind(e.type);
    if (kind !== 'object.ingested' && kind !== 'object.updated') return [];
    const { store } = this.deps;
    const dropped = new Set<string>();
    const source = kind === 'object.ingested' ? field(e, 'source') : null;
    const url = source ? canonical(source) : null;
    if (url) this.dropInflight(url);
    if (url && (await store.invalidate(url))) dropped.add(url);
    const objectId = field(e, 'object_id');
    if (objectId) for (const u of await store.invalidateObject(objectId)) dropped.add(u);
    for (const u of dropped) this.dropInflight(u);
    return [...dropped];
  }

  /**
   * Lookups turned off, the domain lists or the `tabs` grant changed: every
   * kept answer is deleted, and answers still in flight are not kept.
   */
  async forget(): Promise<void> {
    this.epoch++;
    this.inflight.clear();
    await this.deps.store.clear();
  }

  /** The server changed: its cache is deleted, and it is probed again before the next URL lookup. */
  async serverChanged(): Promise<void> {
    this.probes.clear();
    this.probing.clear();
    await this.forget();
  }

  /**
   * On worker start: expired entries are deleted; everything is, when
   * lookups are not in effect, the `tabs` grant is not held, or the
   * settings cannot be read.
   */
  async sweep(): Promise<void> {
    let keep = false;
    try {
      keep = inEffect(await this.deps.context()) && (await this.deps.tabsGranted());
    } catch {
      // Unknown settings: nothing is kept.
    }
    await (keep ? this.deps.store.prune() : this.forget());
  }

  private async fetch(url: string, scope: LookupScope, first: LookupContext, flight: Flight): Promise<PageLookup> {
    const epoch = this.epoch;
    const probe = await this.probe(scope.serverOrigin, first);
    if (probe === null) throw new Unreachable('network');
    if (probe === 'refused') return { blocked: 'history-recorded' };
    // The probe took a round trip: the gate runs again, and the URL goes
    // only to the same server, same profile; else the reason, as it is now.
    const again = await this.recheck(url, scope, epoch);
    if ('blocked' in again) return again;
    const res = await again.ctx.api.lookup(lookupQuery(url), {
      limit: LOOKUP_LIMIT,
      ...(scope.profile ? { profile: scope.profile } : {}),
    });
    if (epoch !== this.epoch) return this.stale(url);
    if (!res.historyOff) {
      this.refuse(scope.serverOrigin);
      return { blocked: 'history-recorded' };
    }
    const ids = res.data.map((o) => o.id);
    // More found than the first answer holds: the rest, read for the earliest date and the page object.
    // (A first answer short of the limit holds all there is.)
    const more = res.data.length >= LOOKUP_LIMIT && res.total > res.data.length;
    const read = more ? await this.rest(again.ctx, url, scope.profile, res, epoch) : { all: res.data, complete: true };
    if (read === null) {
      this.refuse(scope.serverOrigin);
      return { blocked: 'history-recorded' };
    }
    const { all } = read;
    if (epoch !== this.epoch) return this.stale(url);
    // A page capture to the profile updates the object under the URL's key there; with no profile the server picks one.
    const keyed = scope.profile ? await this.keyed(again.ctx, url, scope.profile, all, more ? res.total : all.length) : undefined;
    if (keyed === null) {
      this.refuse(scope.serverOrigin);
      return { blocked: 'history-recorded' };
    }
    if (epoch !== this.epoch) return this.stale(url);
    // A request that failed on the way leaves the answer partial: returned, never kept.
    const complete = read.complete && keyed !== 'failed';
    const capturedAt = earliest(all);
    // The page object is read through the lookup (objectIds names what may be read): kept with the first answer's.
    const page = keyed === 'failed' ? undefined : keyed;
    const objectIds = page && !ids.includes(page.id) ? [...ids, page.id] : ids;
    const found = { ...(page ? { keyedId: page.id } : {}), ...(capturedAt ? { capturedAt } : {}) };
    const answer = { url, total: res.total, objectIds, ...found };
    // The page was dropped meanwhile: the answer may predate what dropped
    // it, so it goes to those who asked before, and is not kept.
    if (flight.dropped || !complete) return answer;
    await this.deps.store.put({ urlNormalized: url, total: res.total, objectIds, ...found, ...scope });
    // Wiped or dropped while it was being written: not kept either.
    if (epoch !== this.epoch || flight.dropped) {
      await this.deps.store.invalidate(url);
      return epoch !== this.epoch ? this.stale(url) : answer;
    }
    return answer;
  }

  /**
   * Every object a URL lookup found, the first answer's and the rest read
   * page by page after it (search has no order to ask the earliest of),
   * up to LOOKUP_DATES_MAX. Null when a page comes back without the
   * history opt-out. A later page that fails ends the read with what was
   * read so far, marked not complete. Stops before a page once the kept answers changed
   * since `epoch` (lookups turned off): the URL is not sent again, and the
   * caller drops what was read.
   */
  private async rest(
    ctx: LookupContext,
    url: string,
    profile: string,
    first: LookupResponse,
    epoch: number,
  ): Promise<{ all: LookupResponse['data']; complete: boolean } | null> {
    const all = [...first.data];
    const end = Math.min(first.total, LOOKUP_DATES_MAX);
    while (all.length < end) {
      if (epoch !== this.epoch) break;
      let page: LookupResponse;
      try {
        page = await ctx.api.lookup(lookupQuery(url), { limit: LOOKUP_PAGE, offset: all.length, ...(profile ? { profile } : {}) });
      } catch {
        // A later page failing keeps the first answer and what was read.
        return { all, complete: false };
      }
      if (!page.historyOff) return null;
      if (page.data.length === 0) break;
      all.push(...page.data);
    }
    return { all, complete: true };
  }

  /**
   * The page object: the one stored under the URL as source key in
   * `profile`. Among the objects read when they are all of them; else
   * asked for by key and profile, one object. Null when that answer
   * comes back without the history opt-out; `failed` when it does not
   * come back at all.
   */
  private async keyed(
    ctx: LookupContext,
    url: string,
    profile: string,
    read: LookupResponse['data'],
    total: number,
  ): Promise<{ id: string } | undefined | null | 'failed'> {
    const isPage = (o: LookupResponse['data'][number]) => o.source_key === url && o.profile_id === profile;
    const found = read.find(isPage);
    if (found || read.length >= total || /["\\]/.test(profile)) return found;
    let res: LookupResponse;
    try {
      res = await ctx.api.lookup(`source_key=="${url}";profile=="${profile}"`, { limit: 1, profile });
    } catch (err) {
      warn('page object by key', err);
      return 'failed';
    }
    if (!res.historyOff) return null;
    return res.data.find(isPage);
  }

  /** The server's probe answer; null while it cannot be reached (asked again next time). */
  private probe(origin: string, ctx: LookupContext): Promise<Probe | null> {
    const known = this.probes.get(origin);
    if (known) return Promise.resolve(known);
    const pending = this.probing.get(origin);
    if (pending) return pending;
    const epoch = this.epoch;
    const nonce = this.deps.nonce ?? (() => crypto.randomUUID());
    const p = ctx.api
      .lookup(`source=="${PROBE_SOURCE}${nonce()}"`, { limit: 1 })
      .then(
        (res): Probe => {
          const answer: Probe = res.historyOff ? 'confirmed' : 'refused';
          if (answer === 'refused') this.refuse(origin);
          else if (epoch === this.epoch) this.probes.set(origin, answer);
          return answer;
        },
        (err: unknown) => {
          warn('history probe', err);
          return null;
        },
      )
      .finally(() => {
        if (this.probing.get(origin) === p) this.probing.delete(origin);
      });
    this.probing.set(origin, p);
    return p;
  }
}

function inEffect(ctx: LookupContext): boolean {
  return lookupsAllowed({ lookupsEnabled: ctx.lookupsEnabled, serverUrl: ctx.serverUrl });
}
