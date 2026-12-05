// A local stand-in for the dpkms object read API: just enough of
// GET /api/v1/objects and GET /api/v1/objects/{id} for loader tests.
// Objects list in change order; a list response previews content longer
// than previewBytes and flags metadata.content_truncated, as dpkms does.
import { createServer } from "node:http";
import type { IncomingMessage, Server, ServerResponse } from "node:http";
import type { AddressInfo } from "node:net";

export interface FixtureObject {
  id: string;
  type: string;
  subtype?: string;
  raw_content: string;
  text_content?: string;
  metadata?: Record<string, unknown>;
  summaries?: string[];
  tags?: { label: string; weight?: number; source?: string }[];
  source?: string;
  source_key?: string;
  pipeline?: string;
  content_hash?: string;
  status?: string;
  created_at?: string;
  updated_at?: string;
  [extra: string]: unknown;
}

export interface Recorded {
  path: string;
  query: URLSearchParams;
  authorization: string | undefined;
}

export type Override = (
  req: IncomingMessage,
  res: ServerResponse,
) => boolean | Promise<boolean>;

export class FixtureServer {
  readonly requests: Recorded[] = [];
  /** The only key the server accepts. */
  key = "test-key";
  previewBytes = 40;
  /** Runs before routing; return true when it answered. */
  override: Override | undefined;
  #rows: { seq: number; obj: FixtureObject }[] = [];
  #seq = 0;
  #hidden = new Set<string>();
  #server: Server;
  url = "";

  constructor() {
    this.#server = createServer((req, res) => {
      void this.#handle(req, res);
    });
  }

  async start(): Promise<void> {
    await new Promise<void>((ok) => this.#server.listen(0, "127.0.0.1", ok));
    this.url = `http://127.0.0.1:${(this.#server.address() as AddressInfo).port}`;
  }

  async stop(): Promise<void> {
    this.#server.closeAllConnections();
    await new Promise<void>((ok) => this.#server.close(() => ok()));
  }

  /** Insert or update an object; it moves to the end of the change order. */
  put(obj: FixtureObject): void {
    this.#rows = this.#rows.filter((r) => r.obj.id !== obj.id);
    this.#rows.push({ seq: ++this.#seq, obj });
    this.#hidden.delete(obj.id);
  }

  /** The object stops being visible to the viewer; no tombstone is sent. */
  hide(id: string): void {
    this.#hidden.add(id);
  }

  listCalls(): Recorded[] {
    return this.requests.filter((r) => r.path === "/api/v1/objects");
  }

  getCalls(): Recorded[] {
    return this.requests.filter((r) => r.path.startsWith("/api/v1/objects/"));
  }

  async #handle(req: IncomingMessage, res: ServerResponse): Promise<void> {
    const u = new URL(req.url ?? "/", "http://x");
    this.requests.push({
      path: u.pathname,
      query: u.searchParams,
      authorization: req.headers.authorization,
    });
    if (this.override && (await this.override(req, res))) return;
    if (req.headers.authorization !== `Bearer ${this.key}`) {
      return json(res, 401, { error: { code: "UNAUTHORIZED", message: "invalid credentials" } });
    }
    const visible = this.#rows.filter((r) => !this.#hidden.has(r.obj.id));
    if (u.pathname === "/api/v1/objects") {
      const after = Number(u.searchParams.get("changed_after") ?? "0");
      const limit = Number(u.searchParams.get("limit") ?? "20");
      const page = visible.filter((r) => r.seq > after).slice(0, limit);
      const last = page[page.length - 1];
      return json(res, 200, {
        data: page.map((r) => this.#preview(r.obj)),
        total: visible.length,
        next_changed_after: last ? last.seq : after,
      });
    }
    const m = /^\/api\/v1\/objects\/([^/]+)$/.exec(u.pathname);
    if (m) {
      const row = visible.find((r) => r.obj.id === decodeURIComponent(m[1] ?? ""));
      if (!row) return json(res, 404, { error: { code: "NOT_FOUND", message: "object not found" } });
      return json(res, 200, row.obj);
    }
    json(res, 404, { error: { code: "NOT_FOUND", message: "no route" } });
  }

  #preview(obj: FixtureObject): FixtureObject {
    if (obj.raw_content.length <= this.previewBytes) return obj;
    return {
      ...obj,
      raw_content: obj.raw_content.slice(0, this.previewBytes),
      text_content: (obj.text_content ?? obj.raw_content).slice(0, this.previewBytes),
      metadata: {
        ...obj.metadata,
        content_truncated: true,
        blob_original_size: obj.raw_content.length,
      },
    };
  }
}

export function json(res: ServerResponse, status: number, body: unknown, headers: Record<string, string> = {}): void {
  res.writeHead(status, { "content-type": "application/json", ...headers });
  res.end(JSON.stringify(body));
}

let n = 0;
/** A topic-tagged note with sensible defaults. */
export function note(over: Partial<FixtureObject> = {}): FixtureObject {
  n++;
  return {
    id: `obj-${n}`,
    type: "knowledge",
    subtype: "note",
    raw_content: `body ${n}`,
    text_content: `body ${n}`,
    metadata: { title: `Note ${n}` },
    tags: [{ label: "topic-a" }],
    source: "capture",
    status: "active",
    created_at: "2026-12-01T10:00:00Z",
    updated_at: "2026-12-02T10:00:00Z",
    ...over,
  };
}
