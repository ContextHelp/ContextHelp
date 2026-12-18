import { spawn } from 'node:child_process';
import net from 'node:net';
import os from 'node:os';
import { readFile, rm } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { test, expect } from '@playwright/test';
import {
  BUS_TOKEN,
  E2E_TOKEN,
  PROVIDER_ROLES,
  dpkmsBinary,
  hermeticEnv,
  startServer,
  startWatchdog,
  type Server,
} from './dpkms';

// The harness itself, no extension: a real dpkms behind the counting
// proxy, driven with Node's fetch. If this fails, every scenario would.
const here = path.dirname(fileURLToPath(import.meta.url));

/** Hosted provider keys set in the caller's env while the server starts. */
const PARENT_KEYS = ['OPENAI_API_KEY', 'ANTHROPIC_API_KEY', 'GEMINI_API_KEY', 'OPENROUTER_API_KEY', 'SOME_VENDOR_API_KEY'];

let server: Server;

test.beforeAll(async () => {
  const saved = PARENT_KEYS.map((k) => [k, process.env[k]] as const);
  for (const k of PARENT_KEYS) process.env[k] = 'must-not-reach-dpkms';
  try {
    server = await startServer();
  } finally {
    for (const [k, v] of saved) {
      if (v === undefined) delete process.env[k];
      else process.env[k] = v;
    }
  }
});

test.afterAll(async () => {
  await server?.stop();
});

/** The first IPv4 address of this machine that is not loopback, if any. */
function nonLoopbackAddress(): string | undefined {
  for (const addrs of Object.values(os.networkInterfaces())) {
    for (const a of addrs ?? []) if (a.family === 'IPv4' && !a.internal) return a.address;
  }
  return undefined;
}

/** Whether a TCP connection to host:port is accepted within 2 s. */
function accepts(host: string, port: number): Promise<boolean> {
  return new Promise((resolve) => {
    const s = net.connect({ host, port });
    const done = (ok: boolean) => {
      s.destroy();
      resolve(ok);
    };
    s.setTimeout(2_000, () => done(false));
    s.once('connect', () => done(true));
    s.once('error', () => done(false));
  });
}

/** Where serve last logged a listener ("HTTP" or "gRPC") listening (restarts append). */
function listening(log: string, name: string): { host: string; port: number } {
  const m = [...log.matchAll(new RegExp(`^${name} server listening on (\\S+):(\\d+)$`, 'gm'))].at(-1);
  if (!m) throw new Error(`no ${name} listen line in the dpkms log:\n${log}`);
  return { host: m[1]!, port: Number(m[2]) };
}

function alive(pid: number): boolean {
  try {
    process.kill(pid, 0);
    return true;
  } catch (err) {
    return (err as NodeJS.ErrnoException).code === 'EPERM';
  }
}

test('dpkms answers /health through the proxy, counted', async () => {
  const res = await fetch(`${server.url}/health`);
  expect(res.status).toBe(200);
  expect(await res.json()).toEqual({ status: 'ok' });
  expect(server.proxy.count('GET', '/health')).toBe(1);
});

test('the e2e API key (declared by hash) is accepted, a wrong one refused, each counted once', async () => {
  const ok = await fetch(`${server.url}/api/v1/profiles?x=1`, { headers: { Authorization: `Bearer ${E2E_TOKEN}` } });
  expect(ok.status).toBe(200);
  expect(await ok.json()).toEqual([expect.objectContaining({ slug: 'work', default: true })]);

  const wrong = await fetch(`${server.url}/api/v1/profiles`, { headers: { Authorization: 'Bearer wrong-token' } });
  expect(wrong.status).toBe(401);

  // Counted per method + path, query dropped; statuses kept per request.
  expect(server.proxy.count('GET', '/api/v1/profiles')).toBe(2);
  expect(server.proxy.requests('GET', '/api/v1/profiles').map((r) => r.status)).toEqual([200, 401]);
});

test('the API key and bus token are random per run and only the key hash is written', async () => {
  expect(E2E_TOKEN).toMatch(/^[0-9a-f]{64}$/);
  expect(BUS_TOKEN).toMatch(/^[0-9a-f]{64}$/);
  expect(BUS_TOKEN).not.toBe(E2E_TOKEN);
  const cfg = await readFile(path.join(server.dpkms.dir, 'dpkms.yaml'), 'utf8');
  expect(cfg).not.toContain(E2E_TOKEN);
  expect(cfg).not.toContain(BUS_TOKEN);
});

test('no hosted provider: no *_API_KEY reaches dpkms and every provider role is the stub', async () => {
  const env = hermeticEnv(server.dpkms.dir, {
    PATH: '/usr/bin',
    OPENAI_API_KEY: 'x',
    ANTHROPIC_API_KEY: 'x',
    GEMINI_API_KEY: 'x',
    OPENROUTER_API_KEY: 'x',
    SOME_VENDOR_API_KEY: 'x',
    CTXT_LLM_BACKEND: 'openai',
  });
  expect(Object.keys(env).filter((k) => k.endsWith('_API_KEY'))).toEqual([]);
  expect(env.CTXT_LLM_BACKEND).toBeUndefined();
  expect(env.PATH).toBe('/usr/bin');

  // Config read-back: what dpkms was started with pins every role.
  const cfg = await readFile(path.join(server.dpkms.dir, 'dpkms.yaml'), 'utf8');
  const providers = cfg.slice(cfg.indexOf('\nproviders:\n'));
  for (const role of PROVIDER_ROLES) expect(providers).toMatch(new RegExp(`\\n  ${role}:\\n    backend: stub\\n`));

  // Startup log of the server started with hosted keys in the caller's env.
  expect(server.dpkms.log()).toMatch(/^Embedding provider: backend=stub \(config\)/m);
  expect(server.dpkms.log()).not.toMatch(/openai|anthropic|gemini|openrouter/i);
});

test('dpkms binds HTTP and gRPC on loopback only (server.bind: loopback)', async () => {
  const cfg = await readFile(path.join(server.dpkms.dir, 'dpkms.yaml'), 'utf8');
  expect(cfg).toMatch(/^server:\n(?:  .*\n)*?  bind: loopback\n/m);
  const http = listening(server.dpkms.log(), 'HTTP');
  const grpc = listening(server.dpkms.log(), 'gRPC');
  expect(http).toEqual({ host: '127.0.0.1', port: server.dpkms.port });
  expect(grpc.host).toBe('127.0.0.1');
  expect(await accepts('127.0.0.1', http.port)).toBe(true);
  expect(await accepts('127.0.0.1', grpc.port)).toBe(true);
});

test('dpkms does not answer on a non-loopback address of this machine', async () => {
  const addr = nonLoopbackAddress();
  test.skip(addr === undefined, 'no non-loopback IPv4 address on this machine');
  const log = server.dpkms.log();
  for (const name of ['HTTP', 'gRPC']) {
    expect(await accepts(addr!, listening(log, name).port), `${name} on ${addr}`).toBe(false);
  }
});

test('a stopped dpkms is unreachable through the proxy and not counted; a restart keeps the port', async () => {
  server.proxy.reset();
  await server.dpkms.stop();
  await expect(fetch(`${server.url}/health`)).rejects.toThrow();
  expect(server.proxy.count('GET', '/health')).toBe(0);

  await server.dpkms.start();
  const res = await fetch(`${server.url}/health`);
  expect(res.status).toBe(200);
  expect(server.proxy.count('GET', '/health')).toBe(1);
});

test('an intercepted request is not counted as answered, but is kept as an attempt, flagged', async () => {
  server.proxy.reset();
  const PATH = '/api/v1/capture/page';
  try {
    server.proxy.intercept((m, p) => (m === 'POST' && p === PATH ? { status: 422, body: { error: { code: 'INVALID_REQUEST' } } } : undefined));
    const res = await fetch(`${server.url}${PATH}`, { method: 'POST', body: '{"url":"x"}' });
    expect(res.status).toBe(422);
    server.proxy.intercept((m, p) => (m === 'POST' && p === PATH ? 'drop' : undefined));
    await expect(fetch(`${server.url}${PATH}`, { method: 'POST', body: '{}' })).rejects.toThrow();
  } finally {
    server.proxy.intercept(undefined);
  }
  expect(server.proxy.count('POST', PATH)).toBe(0);
  expect(server.proxy.all()).toEqual([]);
  expect(server.proxy.attempts('POST', PATH)).toEqual([
    { method: 'POST', path: PATH, status: 422, body: '{"url":"x"}', intercepted: 'answered' },
    { method: 'POST', path: PATH, status: 0, body: '', intercepted: 'dropped' },
  ]);
});

test('a dpkms whose worker is SIGKILLed does not outlive it', async () => {
  test.setTimeout(120_000);
  const worker = spawn(process.execPath, [path.join(here, 'orphan-worker.ts')], {
    env: { ...process.env, DPKMS_BIN: await dpkmsBinary() },
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  let out = '';
  worker.stderr!.on('data', (b: Buffer) => (out += b.toString()));
  const started = await new Promise<{ pid: number; port: number; dir: string }>((resolve, reject) => {
    worker.stdout!.on('data', (b: Buffer) => {
      out += b.toString();
      const line = out.split('\n').find((l) => l.startsWith('{'));
      if (line) resolve(JSON.parse(line));
    });
    worker.once('exit', (code) => reject(new Error(`worker exited (${code}) before dpkms was up:\n${out}`)));
  });
  try {
    expect(alive(started.pid)).toBe(true);
    expect((await fetch(`http://127.0.0.1:${started.port}/health`)).status).toBe(200);

    worker.kill('SIGKILL');
    await expect.poll(() => alive(started.pid), { timeout: 30_000 }).toBe(false);
    await expect(fetch(`http://127.0.0.1:${started.port}/health`)).rejects.toThrow();
  } finally {
    worker.kill('SIGKILL');
    if (alive(started.pid)) process.kill(-started.pid, 'SIGKILL');
    await rm(started.dir, { recursive: true, force: true });
  }
});

test('the watchdog ends the process group at its max lifetime, parent still alive', async () => {
  const victim = spawn('sleep', ['300'], { detached: true, stdio: 'ignore' });
  try {
    startWatchdog(victim.pid!, { maxLifetimeMs: 1_000, graceMs: 500 });
    expect(alive(victim.pid!)).toBe(true);
    await expect.poll(() => victim.exitCode !== null || victim.signalCode !== null, { timeout: 10_000 }).toBe(true);
    expect(victim.signalCode).toBe('SIGTERM');
  } finally {
    if (alive(victim.pid!)) process.kill(-victim.pid!, 'SIGKILL');
  }
});
