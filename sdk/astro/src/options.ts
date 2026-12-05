export interface FullResyncEvery {
  /** Re-list everything visible every N builds (1 = every build). */
  builds?: number;
  /** ...and when this many hours passed since the last full listing. */
  hours?: number;
}

export interface CtxtLoaderOptions {
  /** Base URL of the dpkms instance, e.g. https://publisher.example.net */
  url: string;
  /** The viewer key. Prefer keyEnv: this value ends up in your config. */
  key?: string;
  /** Name of the environment variable holding the key. Default CTXT_VIEWER_KEY. */
  keyEnv?: string;
  /** Keep only objects carrying at least one of these tags (topic slugs). */
  topics?: string[];
  /** Object statuses to keep. Default ["active"]. */
  statuses?: string[];
  /** Objects per list request. Default 100. */
  pageSize?: number;
  /** When to re-list everything and drop what is gone. Default every 10 builds or 24 hours. */
  fullResyncEvery?: FullResyncEvery;
  /** Fail the build when the instance is unreachable instead of keeping cached entries. */
  strict?: boolean;
  /** Simultaneous full-body fetches for previewed objects. Default 4. */
  concurrency?: number;
  /** Longest Retry-After (seconds) the loader waits for. Default 30. */
  maxRetryAfterSeconds?: number;
  /** Retries after a 429. Default 3. */
  maxRetries?: number;
  /** Per-request timeout in milliseconds. Default 30000. */
  timeoutMs?: number;
  /** Test hooks. */
  fetch?: typeof fetch;
  sleep?: (ms: number) => Promise<void>;
  now?: () => number;
}

export interface ResolvedOptions {
  url: string;
  key: string | undefined;
  keyEnv: string;
  topics: string[] | undefined;
  statuses: string[];
  pageSize: number;
  fullResyncEvery: Required<FullResyncEvery>;
  strict: boolean;
  concurrency: number;
  maxRetryAfterSeconds: number;
  maxRetries: number;
  timeoutMs: number;
  fetch: typeof fetch;
  sleep: (ms: number) => Promise<void>;
  now: () => number;
}

export const DEFAULT_KEY_ENV = "CTXT_VIEWER_KEY";

function posInt(name: string, v: number | undefined, def: number): number {
  if (v === undefined) return def;
  if (!Number.isInteger(v) || v < 1) throw new Error(`ctxtLoader: ${name} must be a positive integer`);
  return v;
}

export function resolveOptions(o: CtxtLoaderOptions): ResolvedOptions {
  if (!o || typeof o.url !== "string" || o.url.trim() === "") {
    throw new Error("ctxtLoader: url is required");
  }
  let url: URL;
  try {
    url = new URL(o.url);
  } catch {
    throw new Error(`ctxtLoader: url is not a valid URL: ${o.url}`);
  }
  const every = o.fullResyncEvery ?? {};
  return {
    url: url.origin + url.pathname.replace(/\/+$/, ""),
    key: o.key,
    keyEnv: o.keyEnv ?? DEFAULT_KEY_ENV,
    topics: o.topics && o.topics.length > 0 ? [...o.topics] : undefined,
    statuses: o.statuses ?? ["active"],
    pageSize: posInt("pageSize", o.pageSize, 100),
    fullResyncEvery: {
      builds: posInt("fullResyncEvery.builds", every.builds, o.fullResyncEvery ? Infinity : 10),
      hours: posInt("fullResyncEvery.hours", every.hours, o.fullResyncEvery ? Infinity : 24),
    },
    strict: o.strict ?? false,
    concurrency: posInt("concurrency", o.concurrency, 4),
    maxRetryAfterSeconds: posInt("maxRetryAfterSeconds", o.maxRetryAfterSeconds, 30),
    maxRetries: o.maxRetries === 0 ? 0 : posInt("maxRetries", o.maxRetries, 3),
    timeoutMs: posInt("timeoutMs", o.timeoutMs, 30_000),
    fetch: o.fetch ?? fetch,
    sleep: o.sleep ?? ((ms) => new Promise((ok) => setTimeout(ok, ms))),
    now: o.now ?? Date.now,
  };
}
