import { listResponseSchema, wireObjectSchema } from "./schema.ts";
import type { WireObject } from "./schema.ts";
import type { ResolvedOptions } from "./options.ts";

/**
 * "unreachable": network failure, timeout, 5xx, or a rate limit that did
 * not clear: the build keeps its cache. "auth": the key is refused.
 * "protocol": the instance answered something this loader does not understand.
 */
export class CtxtError extends Error {
  readonly kind: "unreachable" | "auth" | "protocol";
  constructor(kind: CtxtError["kind"], message: string) {
    super(message);
    this.name = "CtxtError";
    this.kind = kind;
  }
}

export interface Page {
  objects: WireObject[];
  next: number;
}

export class Client {
  readonly #o: ResolvedOptions;
  readonly #key: string;

  constructor(o: ResolvedOptions, key: string) {
    this.#o = o;
    this.#key = key;
  }

  async list(after: number): Promise<Page> {
    const q = new URLSearchParams({
      changed_after: String(after),
      limit: String(this.#o.pageSize),
      status: "all",
    });
    const body = await this.#get(`/api/v1/objects?${q}`);
    const parsed = listResponseSchema.safeParse(body);
    if (!parsed.success) {
      throw new CtxtError("protocol", `ctxt: unexpected list response from ${this.#o.url}: ${parsed.error.issues[0]?.message ?? "invalid"}`);
    }
    return { objects: parsed.data.data, next: parsed.data.next_changed_after };
  }

  /** The whole object, or null when it is not visible (404). */
  async get(id: string): Promise<WireObject | null> {
    const body = await this.#get(`/api/v1/objects/${encodeURIComponent(id)}`, true);
    if (body === null) return null;
    const parsed = wireObjectSchema.safeParse(body);
    if (!parsed.success) {
      throw new CtxtError("protocol", `ctxt: unexpected object response for ${id}`);
    }
    return parsed.data;
  }

  async #get(path: string, nullOn404 = false): Promise<unknown> {
    const o = this.#o;
    for (let attempt = 0; ; attempt++) {
      let res: Response;
      try {
        res = await o.fetch(o.url + path, {
          headers: { authorization: `Bearer ${this.#key}`, accept: "application/json" },
          signal: AbortSignal.timeout(o.timeoutMs),
        });
      } catch (e) {
        throw new CtxtError("unreachable", `ctxt: ${o.url} unreachable (${(e as Error).name}: ${(e as Error).message})`);
      }
      if (res.status === 429) {
        const wait = retryAfterSeconds(res.headers.get("retry-after"), o.now());
        if (wait > o.maxRetryAfterSeconds) {
          throw new CtxtError("unreachable", `ctxt: rate limited by ${o.url}, Retry-After ${wait}s exceeds the ${o.maxRetryAfterSeconds}s bound`);
        }
        if (attempt >= o.maxRetries) {
          throw new CtxtError("unreachable", `ctxt: still rate limited by ${o.url} after ${attempt} retries`);
        }
        await res.body?.cancel();
        await o.sleep(wait * 1000);
        continue;
      }
      if (res.status === 401 || res.status === 403) {
        await res.body?.cancel();
        const where = o.key !== undefined ? "the key option" : `the key in $${o.keyEnv}`;
        throw new CtxtError("auth", `ctxt: ${o.url} answered ${res.status}: ${where} is missing, revoked or not allowed to read; check $${o.keyEnv}`);
      }
      if (res.status === 404 && nullOn404) {
        await res.body?.cancel();
        return null;
      }
      if (res.status >= 500) {
        await res.body?.cancel();
        throw new CtxtError("unreachable", `ctxt: ${o.url} answered ${res.status}`);
      }
      if (!res.ok) {
        await res.body?.cancel();
        throw new CtxtError("protocol", `ctxt: ${o.url}${path.split("?")[0]} answered ${res.status}`);
      }
      try {
        return await res.json();
      } catch {
        throw new CtxtError("unreachable", `ctxt: ${o.url} answered 200 with a body that is not JSON`);
      }
    }
  }
}

/** Retry-After as seconds: a delay in seconds or an HTTP date. Missing or bad: 1. */
export function retryAfterSeconds(h: string | null, nowMs: number): number {
  if (!h) return 1;
  if (/^\d+$/.test(h.trim())) return Number(h);
  const t = Date.parse(h);
  return Number.isNaN(t) ? 1 : Math.max(0, Math.ceil((t - nowMs) / 1000));
}
