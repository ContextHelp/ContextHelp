import type { Loader, LoaderContext } from "astro/loaders";
import { Client, CtxtError } from "./client.ts";
import { isTruncated, toData } from "./map.ts";
import { resolveOptions } from "./options.ts";
import type { CtxtLoaderOptions, ResolvedOptions } from "./options.ts";
import { ctxtObjectSchema } from "./schema.ts";
import type { WireObject } from "./schema.ts";

// meta keys (the collection's persisted key-value store)
const CURSOR = "cursor";
const LAST_FULL = "last_full_at";
const SINCE_FULL = "builds_since_full";
const FINGERPRINT = "fingerprint";

/**
 * Content Layer loader for a ctxt (dpkms) instance: the objects the
 * viewer key can see, as a content collection.
 */
export function ctxtLoader(options: CtxtLoaderOptions): Loader {
  const o = resolveOptions(options);
  return {
    name: "@ctxt/astro",
    schema: () => ctxtObjectSchema,
    load: (ctx) => load(o, ctx),
  };
}

async function load(o: ResolvedOptions, ctx: LoaderContext): Promise<void> {
  const key = o.key ?? process.env[o.keyEnv];
  if (!key) {
    throw new Error(`ctxt: no viewer key: set $${o.keyEnv} (or pass the key option)`);
  }
  const { store, meta, logger } = ctx;

  // A different instance or filter set makes the cache meaningless.
  const fingerprint = JSON.stringify([o.url, o.topics ?? null, o.statuses]);
  if (meta.get(FINGERPRINT) !== fingerprint) {
    store.clear();
    meta.delete(CURSOR);
    meta.delete(LAST_FULL);
    meta.delete(SINCE_FULL);
    meta.set(FINGERPRINT, fingerprint);
  }

  const cursor = Number(meta.get(CURSOR) ?? "NaN");
  const sinceFull = Number(meta.get(SINCE_FULL) ?? "0");
  const lastFull = Number(meta.get(LAST_FULL) ?? "0");
  const now = o.now();
  const full =
    Number.isNaN(cursor) ||
    sinceFull >= o.fullResyncEvery.builds - 1 ||
    now - lastFull >= o.fullResyncEvery.hours * 3_600_000;

  const client = new Client(o, key);
  try {
    if (full) {
      await syncFull(o, ctx, client, now);
    } else {
      await syncIncremental(o, ctx, client, cursor);
      meta.set(SINCE_FULL, String(sinceFull + 1));
    }
  } catch (e) {
    if (e instanceof CtxtError && e.kind === "unreachable" && !o.strict) {
      logger.warn(`${e.message}; keeping ${store.keys().length} cached entries`);
      return;
    }
    throw e;
  }
}

async function syncIncremental(o: ResolvedOptions, ctx: LoaderContext, client: Client, from: number): Promise<void> {
  let cursor = from;
  for (;;) {
    const page = await client.list(cursor);
    if (page.objects.length === 0) return;
    await apply(o, ctx, client, page.objects);
    cursor = page.next;
    ctx.meta.set(CURSOR, String(cursor));
  }
}

async function syncFull(o: ResolvedOptions, ctx: LoaderContext, client: Client, now: number): Promise<void> {
  const seen = new Set<string>();
  let cursor = 0;
  for (;;) {
    const page = await client.list(cursor);
    if (page.objects.length === 0) break;
    for (const id of await apply(o, ctx, client, page.objects)) seen.add(id);
    cursor = page.next;
  }
  // Only a listing that ran to the end may delete: no tombstones exist, so
  // absence is the only signal an object lost its topic or shareable flag.
  let removed = 0;
  for (const id of ctx.store.keys()) {
    if (!seen.has(id)) {
      ctx.store.delete(id);
      removed++;
    }
  }
  if (removed > 0) ctx.logger.info(`full resync removed ${removed} entries no longer visible`);
  ctx.meta.set(CURSOR, String(cursor));
  ctx.meta.set(LAST_FULL, String(now));
  ctx.meta.set(SINCE_FULL, "0");
}

/** Upsert or delete each object; returns the ids that are kept. */
async function apply(o: ResolvedOptions, ctx: LoaderContext, client: Client, objs: WireObject[]): Promise<string[]> {
  const kept: string[] = [];
  const wanted: WireObject[] = [];
  for (const obj of objs) {
    if (matches(o, obj)) wanted.push(obj);
    else ctx.store.delete(obj.id);
  }
  const full = await mapPool(wanted, o.concurrency, async (obj) => {
    if (!isTruncated(obj)) return { obj, truncated: false };
    try {
      const whole = await client.get(obj.id);
      if (whole === null) return null;
      return { obj: whole, truncated: false };
    } catch (e) {
      if (e instanceof CtxtError && e.kind === "auth") throw e;
      ctx.logger.warn(`could not fetch the whole body of ${obj.id}, keeping the preview: ${(e as Error).message}`);
      return { obj, truncated: true };
    }
  });
  for (const r of full) {
    if (r === null) continue;
    const data = toData(r.obj, r.truncated);
    const parsed = await ctx.parseData({ id: data.id, data });
    ctx.store.set({ id: data.id, data: parsed, body: data.content, digest: ctx.generateDigest(data as unknown as Record<string, unknown>) });
    kept.push(data.id);
  }
  // An object whose body 404ed is no longer visible: drop any cached copy.
  const present = new Set(kept);
  for (const obj of wanted) if (!present.has(obj.id)) ctx.store.delete(obj.id);
  return kept;
}

function matches(o: ResolvedOptions, obj: WireObject): boolean {
  if (!o.statuses.includes(obj.status ?? "active")) return false;
  if (o.topics) {
    const labels = (obj.tags ?? []).map((t) => t.label);
    if (!o.topics.some((t) => labels.includes(t))) return false;
  }
  return true;
}

/** Map in order with at most `limit` in flight. */
async function mapPool<T, R>(items: T[], limit: number, fn: (t: T) => Promise<R>): Promise<R[]> {
  const out = new Array<R>(items.length);
  let next = 0;
  const worker = async () => {
    for (;;) {
      const i = next++;
      if (i >= items.length) return;
      out[i] = await fn(items[i] as T);
    }
  };
  await Promise.all(Array.from({ length: Math.min(limit, items.length) }, worker));
  return out;
}
