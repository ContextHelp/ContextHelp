// Runs a real `astro build` over test/fixture against a local fixture
// server: the loader going through Astro's actual content layer, data
// store and meta store, across two builds.
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { readFile, rm } from "node:fs/promises";
import { after, before, describe, it } from "node:test";
import { fileURLToPath } from "node:url";
import { FixtureServer, note } from "./testing/server.ts";

const pkg = fileURLToPath(new URL("..", import.meta.url));
const root = fileURLToPath(new URL("../test/fixture", import.meta.url));
const astroBin = `${pkg}node_modules/.bin/astro`;

function build(url: string, key: string): Promise<string> {
  return new Promise((ok, fail) => {
    const p = spawn(astroBin, ["build", "--root", root], {
      env: { ...process.env, CTXT_FIXTURE_URL: url, CTXT_VIEWER_KEY: key, ASTRO_TELEMETRY_DISABLED: "1" },
    });
    let out = "";
    p.stdout.on("data", (d) => (out += d));
    p.stderr.on("data", (d) => (out += d));
    p.on("close", (code) => (code === 0 ? ok(out) : fail(new Error(`astro build exited ${code}\n${out}`))));
  });
}

const page = () => readFile(`${root}/dist/index.html`, "utf8");

describe("astro build", { timeout: 120_000 }, () => {
  const srv = new FixtureServer();
  const clean = async () => {
    for (const d of ["dist", ".astro", "node_modules"]) await rm(`${root}/${d}`, { recursive: true, force: true });
  };
  before(async () => {
    await clean();
    await srv.start();
  });
  after(async () => {
    await srv.stop();
    await clean();
  });

  it("populates the collection, then updates it incrementally", async () => {
    srv.put(note({ id: "a", subtype: "brief", metadata: { title: "Alpha" }, raw_content: "x".repeat(100) }));
    srv.put(note({ id: "b", metadata: { title: "Beta" }, raw_content: "hi" }));
    srv.put(note({ id: "c", metadata: { title: "Off topic" }, tags: [{ label: "topic-b" }] }));

    await build(srv.url, srv.key);
    let html = await page();
    assert.match(html, /data-id="a" data-type="brief">Alpha\|100\|2026-12-01T10:00:00.000Z/);
    assert.match(html, /data-id="b"[^>]*>Beta\|2\|/);
    assert.doesNotMatch(html, /Off topic/);
    // The 100-byte body came from GET /objects/{id}, not the 40-byte preview.
    assert.equal(srv.getCalls().length, 1);

    srv.requests.length = 0;
    srv.put(note({ id: "d", metadata: { title: "Delta" } }));
    await build(srv.url, srv.key);
    html = await page();
    assert.match(html, /Delta/);
    assert.match(html, /Alpha/);
    assert.notEqual(srv.listCalls()[0]?.query.get("changed_after"), "0", "second build resumes from the saved cursor");

    // Hidden objects leave on the next full resync (every 3rd build).
    srv.hide("b");
    await build(srv.url, srv.key);
    assert.match(await page(), /Beta/);
    await build(srv.url, srv.key);
    assert.doesNotMatch(await page(), /Beta/);
  });

  it("builds with cached entries while the instance is down", async () => {
    await srv.stop();
    const out = await build(srv.url, srv.key);
    assert.match(out, /unreachable/);
    assert.match(await page(), /Alpha/);
  });
});
