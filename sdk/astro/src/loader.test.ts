import assert from "node:assert/strict";
import { afterEach, beforeEach, describe, it } from "node:test";
import { json, FixtureServer, note } from "./testing/server.ts";
import { newHarness } from "./testing/harness.ts";
import type { Harness } from "./testing/harness.ts";
import { ctxtLoader } from "./index.ts";
import type { CtxtLoaderOptions } from "./index.ts";

const ENV = "DPKMS_TEST_KEY";

let srv: FixtureServer;
let h: Harness;
let sleeps: number[];

beforeEach(async () => {
  srv = new FixtureServer();
  await srv.start();
  h = newHarness();
  sleeps = [];
  process.env[ENV] = srv.key;
});

afterEach(async () => {
  delete process.env[ENV];
  await srv.stop();
});

function loader(over: Partial<CtxtLoaderOptions> = {}) {
  return ctxtLoader({
    url: srv.url,
    keyEnv: ENV,
    pageSize: 2,
    sleep: async (ms) => {
      sleeps.push(ms);
    },
    ...over,
  });
}

const run = (over: Partial<CtxtLoaderOptions> = {}) => loader(over).load(h.ctx);

describe("incremental pull", () => {
  it("lists with a bearer key, pages by the cursor and stores every entry", async () => {
    for (let i = 0; i < 5; i++) srv.put(note({ id: `n${i}` }));
    await run();
    assert.deepEqual([...h.entries.keys()].sort(), ["n0", "n1", "n2", "n3", "n4"]);
    const calls = srv.listCalls();
    assert.equal(calls[0]?.authorization, "Bearer test-key");
    assert.equal(calls[0]?.query.get("changed_after"), "0");
    assert.equal(calls[0]?.query.get("limit"), "2");
    assert.equal(calls[0]?.query.get("status"), "all");
    assert.deepEqual(calls.map((c) => c.query.get("changed_after")), ["0", "2", "4", "5"]);
  });

  it("saves the cursor and resumes from it on the next build", async () => {
    srv.put(note({ id: "a" }));
    srv.put(note({ id: "b" }));
    await run();
    assert.equal(h.meta.get("cursor"), "2");
    srv.requests.length = 0;
    srv.put(note({ id: "c" }));
    await run();
    const calls = srv.listCalls();
    assert.equal(calls[0]?.query.get("changed_after"), "2");
    assert.deepEqual([...h.entries.keys()].sort(), ["a", "b", "c"]);
  });

  it("advances the saved cursor on incremental builds too", async () => {
    srv.put(note({ id: "a" }));
    await run();
    srv.put(note({ id: "b" }));
    await run();
    assert.equal(h.meta.get("cursor"), "2");
    srv.requests.length = 0;
    await run();
    assert.equal(srv.listCalls()[0]?.query.get("changed_after"), "2");
  });

  it("updates an entry the publisher edited, leaving the others alone", async () => {
    srv.put(note({ id: "a", raw_content: "one" }));
    srv.put(note({ id: "b" }));
    await run();
    const before = h.entries.get("b");
    srv.put(note({ id: "a", raw_content: "two" }));
    await run();
    assert.equal(h.entries.get("a")?.data.content, "two");
    assert.equal(h.entries.get("b"), before);
  });
});

describe("entry shape", () => {
  it("maps the dpkms object onto the collection schema", async () => {
    srv.put(
      note({
        id: "x",
        type: "knowledge",
        subtype: "brief",
        raw_content: "# Hello",
        text_content: "Hello",
        metadata: { title: "The title", content_truncated: false, extra: 1 },
        summaries: ["short"],
        tags: [{ label: "topic-a", weight: 1 }, { label: "other" }],
        source: "feed",
        source_key: "k1",
        pipeline: "article",
        content_hash: "abc",
        created_at: "2026-11-01T00:00:00Z",
        updated_at: "2026-11-02T00:00:00Z",
      }),
    );
    await run();
    const e = h.entries.get("x");
    assert.ok(e);
    assert.equal(e.body, "# Hello");
    assert.ok(e.digest);
    assert.deepEqual(e.data, {
      id: "x",
      type: "knowledge",
      subtype: "brief",
      title: "The title",
      content: "# Hello",
      textContent: "Hello",
      contentTruncated: false,
      tags: ["topic-a", "other"],
      summaries: ["short"],
      metadata: { title: "The title", extra: 1 },
      status: "active",
      createdAt: new Date("2026-11-01T00:00:00Z"),
      updatedAt: new Date("2026-11-02T00:00:00Z"),
      source: "feed",
      provenance: { sourceKey: "k1", pipeline: "article", contentHash: "abc", registryInfluences: [] },
    });
  });

  it("falls back to the first content line, then the id, for a title", async () => {
    srv.put(note({ id: "a", metadata: {}, raw_content: "\n\nFirst line\nsecond" }));
    srv.put(note({ id: "b", metadata: {}, raw_content: "" }));
    await run();
    assert.equal(h.entries.get("a")?.data.title, "First line");
    assert.equal(h.entries.get("b")?.data.title, "b");
  });

  it("drops fields the viewer's projection removed instead of failing", async () => {
    srv.put({ id: "p", type: "knowledge", raw_content: "", created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z" });
    await run();
    assert.equal(h.entries.get("p")?.data.subtype, undefined);
    assert.deepEqual(h.entries.get("p")?.data.tags, []);
  });
});

describe("filters", () => {
  it("keeps only objects carrying one of the topics, and drops one that loses the tag", async () => {
    srv.put(note({ id: "in", tags: [{ label: "topic-a" }] }));
    srv.put(note({ id: "out", tags: [{ label: "topic-b" }] }));
    await run({ topics: ["topic-a"] });
    assert.deepEqual([...h.entries.keys()], ["in"]);
    srv.put(note({ id: "in", tags: [{ label: "topic-b" }] }));
    await run({ topics: ["topic-a"] });
    assert.deepEqual([...h.entries.keys()], []);
  });

  it("drops an object that is no longer active", async () => {
    srv.put(note({ id: "a" }));
    await run();
    srv.put(note({ id: "a", status: "discarded" }));
    await run();
    assert.equal(h.entries.has("a"), false);
  });

  it("starts over when the instance or the filters change", async () => {
    srv.put(note({ id: "a", tags: [{ label: "topic-a" }] }));
    await run();
    assert.equal(h.entries.has("a"), true);
    srv.requests.length = 0;
    await run({ topics: ["topic-z"] });
    assert.equal(h.entries.size, 0);
    assert.equal(srv.listCalls()[0]?.query.get("changed_after"), "0");
  });
});

describe("full resync", () => {
  it("removes entries the publisher no longer returns", async () => {
    srv.put(note({ id: "keep" }));
    srv.put(note({ id: "gone" }));
    await run({ fullResyncEvery: { builds: 2 } });
    srv.hide("gone");
    // Build 2 is incremental: no tombstones, so nothing tells it.
    await run({ fullResyncEvery: { builds: 2 } });
    assert.equal(h.entries.has("gone"), true);
    // Build 3 re-lists everything visible and deletes what is missing.
    await run({ fullResyncEvery: { builds: 2 } });
    assert.deepEqual([...h.entries.keys()], ["keep"]);
    assert.equal(srv.listCalls().at(-2)?.query.get("changed_after"), "0");
  });

  it("is also due after the configured hours", async () => {
    srv.put(note({ id: "gone" }));
    let t = Date.parse("2026-12-05T00:00:00Z");
    const opts = { fullResyncEvery: { hours: 6 }, now: () => t };
    await run(opts);
    srv.hide("gone");
    t += 5 * 3600_000;
    await run(opts);
    assert.equal(h.entries.has("gone"), true);
    t += 2 * 3600_000;
    await run(opts);
    assert.equal(h.entries.has("gone"), false);
  });

  it("deletes nothing when the resync cannot finish", async () => {
    srv.put(note({ id: "a" }));
    srv.put(note({ id: "b" }));
    await run({ fullResyncEvery: { builds: 1 } });
    let calls = 0;
    srv.override = (_req, res) => {
      if (++calls < 2) return false;
      json(res, 503, {});
      return true;
    };
    await run({ fullResyncEvery: { builds: 1 } });
    assert.deepEqual([...h.entries.keys()].sort(), ["a", "b"]);
  });
});

describe("rate limit", () => {
  it("waits for Retry-After and retries", async () => {
    srv.put(note({ id: "a" }));
    let first = true;
    srv.override = (_req, res) => {
      if (!first) return false;
      first = false;
      json(res, 429, { error: { code: "RATE_LIMITED" } }, { "Retry-After": "3" });
      return true;
    };
    await run();
    assert.deepEqual(sleeps, [3000]);
    assert.equal(h.entries.has("a"), true);
  });

  it("treats a wait beyond the bound as an outage and keeps the cache", async () => {
    srv.put(note({ id: "a" }));
    await run();
    srv.put(note({ id: "b" }));
    srv.override = (_req, res) => {
      json(res, 429, {}, { "Retry-After": "600" });
      return true;
    };
    await run({ maxRetryAfterSeconds: 30 });
    assert.deepEqual(sleeps, []);
    assert.deepEqual([...h.entries.keys()], ["a"]);
    assert.ok(h.logs.some((l) => l.level === "warn"));
  });

  it("gives up after the retry budget", async () => {
    srv.override = (_req, res) => {
      json(res, 429, {}, { "Retry-After": "1" });
      return true;
    };
    await run({ maxRetries: 2 });
    assert.deepEqual(sleeps, [1000, 1000]);
    assert.ok(h.logs.some((l) => l.level === "warn"));
  });
});

describe("failures", () => {
  it("fails a refused key naming the env var, never the key", async () => {
    process.env[ENV] = "wrong-key-secret";
    await assert.rejects(run(), (e: Error) => {
      assert.match(e.message, new RegExp(ENV));
      assert.doesNotMatch(e.message, /wrong-key-secret/);
      return true;
    });
  });

  it("fails on a 403 too", async () => {
    srv.override = (_req, res) => {
      json(res, 403, {});
      return true;
    };
    await assert.rejects(run(), new RegExp(ENV));
  });

  it("fails when the env var is unset", async () => {
    delete process.env[ENV];
    await assert.rejects(run(), new RegExp(ENV));
  });

  it("keeps cached entries and the cursor when the instance is down", async () => {
    srv.put(note({ id: "a" }));
    await run();
    const cursor = h.meta.get("cursor");
    await srv.stop();
    await run();
    assert.deepEqual([...h.entries.keys()], ["a"]);
    assert.equal(h.meta.get("cursor"), cursor);
    assert.ok(h.logs.some((l) => l.level === "warn"));
    // afterEach stops it again.
    srv = new FixtureServer();
    await srv.start();
  });

  it("keeps cached entries on a 5xx", async () => {
    srv.put(note({ id: "a" }));
    await run();
    srv.override = (_req, res) => {
      json(res, 502, {});
      return true;
    };
    await run();
    assert.deepEqual([...h.entries.keys()], ["a"]);
  });

  it("throws on an outage when strict", async () => {
    srv.override = (_req, res) => {
      json(res, 500, {});
      return true;
    };
    await assert.rejects(run({ strict: true }), /500/);
  });

  it("never logs the key", async () => {
    srv.override = (_req, res) => {
      json(res, 500, {});
      return true;
    };
    await run();
    assert.ok(h.logs.length > 0);
    assert.ok(h.logs.every((l) => !l.message.includes(srv.key)));
  });

  it("fails on a malformed list response instead of storing junk", async () => {
    srv.override = (_req, res) => {
      json(res, 200, { nope: true });
      return true;
    };
    await assert.rejects(run(), /unexpected/i);
  });
});

describe("truncated content", () => {
  const long = "x".repeat(200);

  it("fetches the whole body of a previewed object", async () => {
    srv.put(note({ id: "big", raw_content: long, text_content: long }));
    srv.put(note({ id: "small", raw_content: "tiny" }));
    await run();
    assert.equal(h.entries.get("big")?.data.content, long);
    assert.equal(h.entries.get("big")?.data.textContent, long);
    assert.equal(h.entries.get("big")?.data.contentTruncated, false);
    assert.equal(h.entries.get("big")?.body, long);
    assert.deepEqual(srv.getCalls().map((c) => c.path), ["/api/v1/objects/big"]);
    assert.equal(srv.getCalls()[0]?.authorization, "Bearer test-key");
  });

  it("bounds how many bodies it fetches at once", async () => {
    for (let i = 0; i < 8; i++) srv.put(note({ id: `b${i}`, raw_content: long }));
    let open = 0;
    let max = 0;
    srv.override = async (req, _res) => {
      if (!req.url?.startsWith("/api/v1/objects/")) return false;
      open++;
      max = Math.max(max, open);
      await new Promise((ok) => setTimeout(ok, 15));
      open--;
      return false;
    };
    await run({ pageSize: 8, concurrency: 3 });
    assert.equal(h.entries.size, 8);
    assert.ok(max > 1 && max <= 3, `max concurrent ${max}`);
  });

  it("keeps the preview, flagged, when the body cannot be fetched", async () => {
    srv.put(note({ id: "big", raw_content: long }));
    srv.override = (req, res) => {
      if (!req.url?.startsWith("/api/v1/objects/")) return false;
      json(res, 500, {});
      return true;
    };
    await run();
    assert.equal(h.entries.get("big")?.data.contentTruncated, true);
    assert.equal(String(h.entries.get("big")?.data.content).length, 40);
    assert.ok(h.logs.some((l) => l.level === "warn"));
  });

  it("skips an object whose body 404s: it is no longer visible", async () => {
    srv.put(note({ id: "big", raw_content: long }));
    srv.override = (req, res) => {
      if (!req.url?.startsWith("/api/v1/objects/")) return false;
      json(res, 404, {});
      return true;
    };
    await run();
    assert.equal(h.entries.has("big"), false);
  });
});

describe("options", () => {
  it("requires a url", () => {
    assert.throws(() => ctxtLoader({ url: "" }), /url/);
  });
  it("rejects a bad page size", () => {
    assert.throws(() => ctxtLoader({ url: "http://x", pageSize: 0 }), /pageSize/);
  });
  it("accepts the key directly", async () => {
    delete process.env[ENV];
    srv.put(note({ id: "a" }));
    await run({ key: srv.key });
    assert.equal(h.entries.has("a"), true);
  });
  it("exposes the collection schema", async () => {
    const s = await (loader().schema as () => Promise<{ parse(x: unknown): unknown }>)();
    assert.ok(s.parse);
  });
});
