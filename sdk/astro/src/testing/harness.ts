// A minimal Astro content-layer LoaderContext: an in-memory store and
// meta store that behave like the real ones for what the loader uses.
import { createHash } from "node:crypto";
import type { LoaderContext } from "astro/loaders";

export interface DataEntry {
  id: string;
  data: Record<string, unknown>;
  body?: string;
  digest?: number | string;
}

export interface Harness {
  ctx: LoaderContext;
  entries: Map<string, DataEntry>;
  meta: Map<string, string>;
  logs: { level: string; message: string }[];
}

export function newHarness(): Harness {
  const entries = new Map<string, DataEntry>();
  const meta = new Map<string, string>();
  const logs: Harness["logs"] = [];
  const log = (level: string) => (message: string) => {
    logs.push({ level, message });
  };
  const logger = {
    info: log("info"),
    warn: log("warn"),
    error: log("error"),
    debug: log("debug"),
    options: {},
    label: "test",
    fork: () => logger,
  };
  const store = {
    get: (key: string) => entries.get(key),
    entries: () => [...entries.entries()],
    // Like Astro's: false (and no write) when the digest is unchanged.
    set: (entry: DataEntry) => {
      const prev = entries.get(entry.id);
      if (prev && entry.digest !== undefined && prev.digest === entry.digest) return false;
      entries.set(entry.id, entry);
      return true;
    },
    values: () => [...entries.values()],
    keys: () => [...entries.keys()],
    delete: (key: string) => void entries.delete(key),
    clear: () => entries.clear(),
    has: (key: string) => entries.has(key),
    addModuleImport: () => undefined,
  };
  const ctx = {
    collection: "dpkms",
    store,
    meta: {
      get: (k: string) => meta.get(k),
      set: (k: string, v: string) => void meta.set(k, v),
      has: (k: string) => meta.has(k),
      delete: (k: string) => void meta.delete(k),
    },
    logger,
    config: {},
    parseData: async ({ data }: { data: Record<string, unknown> }) => data,
    renderMarkdown: async () => ({ html: "" }),
    generateDigest: (d: Record<string, unknown> | string) =>
      createHash("sha1")
        .update(typeof d === "string" ? d : JSON.stringify(d))
        .digest("hex"),
  } as unknown as LoaderContext;
  return { ctx, entries, meta, logs };
}
