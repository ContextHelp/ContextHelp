import type { LookupResponse } from '../api/client';
import { eventKind, type ServerEvent } from '../api/sse';
import { originOf } from '../models/captures';
import type { LookupScope, LookupStore } from '../models/lookups';
import { domainAllowed, lookupsAllowed } from '../models/settings';
import type { Lookup, LookupService, LookupStatus } from '../services/contracts';
import { hasCredentialQueryKey, isCapturable, normalizeUrl } from '../url/normalize';

/** Objects a URL lookup asks for; the count comes from `total`. */
export const LOOKUP_LIMIT = 5;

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
  api: { lookup(q: string, opts?: { limit?: number; profile?: string }): Promise<LookupResponse> };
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
 * URL lookups (FR-10): what the server knows about a page, from the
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
  private readonly inflight = new Map<string, Promise<Lookup | null>>();
  // Bumped on a server change: answers from before it are not kept.
  private epoch = 0;

  constructor(private readonly deps: LookupWorkerDeps) {}

  /** Whether lookups are in effect for the configured server (on, and the server local). */
  async active(): Promise<boolean> {
    return inEffect(await this.deps.context());
  }

  async status(): Promise<LookupStatus> {
    const ctx = await this.deps.context();
    if (!inEffect(ctx)) return 'off';
    const probe = this.probes.get(originOf(ctx.serverUrl));
    return probe === 'confirmed' ? 'on' : probe === 'refused' ? 'history-recorded' : 'unchecked';
  }

  async forUrl(raw: string): Promise<Lookup | null> {
    const url = lookupUrl(raw);
    if (!url) return null;
    const ctx = await this.allowed(url);
    if (!ctx) return null;
    const scope: LookupScope = { serverOrigin: originOf(ctx.serverUrl), profile: ctx.profile };
    const hit = await this.deps.store.fresh(url, scope);
    if (hit) return { url, total: hit.total };

    const key = JSON.stringify([scope.serverOrigin, scope.profile, url]);
    const pending = this.inflight.get(key);
    if (pending) return pending;
    const p = this.fetch(url, scope, ctx).finally(() => {
      if (this.inflight.get(key) === p) this.inflight.delete(key);
    });
    this.inflight.set(key, p);
    return p;
  }

  async invalidate(raw: string): Promise<void> {
    const url = canonical(raw);
    if (url) await this.deps.store.invalidate(url);
  }

  /**
   * An event from the server's stream: object.ingested drops the entry for
   * its source URL, and object.ingested or object.updated the entries
   * listing its object. Resolves the URLs dropped.
   */
  async onServerEvent(e: ServerEvent): Promise<string[]> {
    const kind = eventKind(e.type);
    if (kind !== 'object.ingested' && kind !== 'object.updated') return [];
    const { store } = this.deps;
    const dropped = new Set<string>();
    const source = kind === 'object.ingested' ? field(e, 'source') : null;
    const url = source ? canonical(source) : null;
    if (url && (await store.invalidate(url))) dropped.add(url);
    const objectId = field(e, 'object_id');
    if (objectId) for (const u of await store.invalidateObject(objectId)) dropped.add(u);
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

  /** The settings, when `url` may be looked up under them now; else null. */
  private async allowed(url: string): Promise<LookupContext | null> {
    const ctx = await this.deps.context();
    if (!inEffect(ctx) || !domainAllowed(new URL(url).hostname, ctx.domainAllow, ctx.domainDeny)) return null;
    return (await this.deps.tabsGranted()) ? ctx : null;
  }

  private async fetch(url: string, scope: LookupScope, first: LookupContext): Promise<Lookup | null> {
    const epoch = this.epoch;
    if ((await this.probe(scope.serverOrigin, first)) !== 'confirmed') return null;
    // The probe took a round trip: the settings are read again, and the
    // URL goes only if it may still go to the same server, same profile.
    const ctx = await this.allowed(url);
    if (!ctx || epoch !== this.epoch) return null;
    if (originOf(ctx.serverUrl) !== scope.serverOrigin || ctx.profile !== scope.profile) return null;
    let res: LookupResponse;
    try {
      res = await ctx.api.lookup(lookupQuery(url), {
        limit: LOOKUP_LIMIT,
        ...(scope.profile ? { profile: scope.profile } : {}),
      });
    } catch (err) {
      warn('request', err);
      return null;
    }
    if (epoch !== this.epoch) return null;
    if (!res.historyOff) {
      this.probes.set(scope.serverOrigin, 'refused');
      return null;
    }
    await this.deps.store.put({
      urlNormalized: url,
      total: res.total,
      objectIds: res.data.map((o) => o.id),
      ...scope,
    });
    // Wiped while it was being written: not kept either.
    if (epoch !== this.epoch) {
      await this.deps.store.invalidate(url);
      return null;
    }
    return { url, total: res.total };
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
          if (epoch === this.epoch) this.probes.set(origin, answer);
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
