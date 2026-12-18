/**
 * E2E server harness: a real `dpkms serve` with a throwaway config, store
 * and HOME, behind a Node reverse proxy that counts what reaches it.
 *
 * - Binary: DPKMS_BIN, else `go build -tags fts5 ./cmd/dpkms` into a temp
 *   directory, once per process. The suite's global setup (warmup.ts)
 *   does this before the workers start and hands them DPKMS_BIN.
 * - Config: sqlite store in the temp directory; protected access bound to
 *   loopback, with two API keys declared by hash (E2E_TOKEN, principal
 *   owner, roles reader and writer: the extension's; ADMIN_TOKEN, role
 *   admin: test setup only), no sign-in ceremonies; profile
 *   `work` is the default, unless the caller declares its own profiles;
 *   every provider role pinned to the stub, so nothing calls a hosted
 *   model.
 * - Secrets: E2E_TOKEN, ADMIN_TOKEN and BUS_TOKEN are random per run (per
 *   worker process); only the keys' hashes are written to disk.
 * - Env: an allowlist (PATH, TMPDIR, locale, TZ, user name) plus HOME and
 *   XDG roots under the temp directory. No *_API_KEY, CTXT_*, DPKMS_* or
 *   other caller setting reaches dpkms.
 * - Ports: the HTTP port is probed free on loopback; gRPC and cookie
 *   bridge are OS-assigned. server.bind: loopback keeps HTTP and gRPC on
 *   127.0.0.1 (the cookie bridge is loopback anyway); keys are still
 *   checked.
 * - Teardown: dpkms runs in its own process group, which is signalled
 *   whole (TERM, then KILL after a grace period). A detached watchdog
 *   (watchdog.ts) ends the group if the worker dies without stopping it,
 *   SIGKILL included, or once MAX_LIFETIME_MS has passed.
 *
 * The extension's server URL points at the proxy. The proxy counts a
 * request once dpkms has answered it, keyed by method and path (query
 * dropped), with the status. While dpkms is stopped the proxy drops the
 * connection without counting, so the client sees a network failure, the
 * same as an unreachable server. The proxy listens on a port the OS picks
 * unless given one, and passes bodies through unless given a JSON rewrite.
 */
import { spawn, execFile, type ChildProcess } from 'node:child_process';
import { createHash, randomBytes } from 'node:crypto';
import { existsSync, rmSync } from 'node:fs';
import { mkdtemp, rm, writeFile, mkdir } from 'node:fs/promises';
import http from 'node:http';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';

/** The API key the e2e dpkms accepts: random per run, never written to disk. */
export const E2E_TOKEN = randomBytes(32).toString('hex');
/** The event bus token dpkms requires: random per run. */
/** A second owner key with the admin role, for test setup only (apiPost); the extension never holds it. */
export const ADMIN_TOKEN = randomBytes(32).toString('hex');
export const BUS_TOKEN = randomBytes(32).toString('hex');
/** The profile the e2e dpkms marks default. */
export const E2E_PROFILE = 'work';
/** Every providers.<role> the config pins to the stub backend. */
export const PROVIDER_ROLES = [
  'video',
  'frames',
  'document',
  'ocr',
  'transcription',
  'vision',
  'diarization',
  'llm',
  'summarization',
  'content',
  'embedding',
] as const;

const HEALTH_TIMEOUT_MS = 60_000;
const STOP_GRACE_MS = 10_000;
/** No e2e dpkms outlives this, whatever happens to its worker. */
const MAX_LIFETIME_MS = 30 * 60_000;
/** Caller env passed through to dpkms; everything else is dropped. */
const ENV_ALLOW = ['PATH', 'TMPDIR', 'LANG', 'LC_ALL', 'LC_CTYPE', 'TZ', 'USER', 'LOGNAME'];

const here = path.dirname(fileURLToPath(import.meta.url));

/** The repository root: the nearest directory above this file holding go.mod. */
function repoRoot(): string {
  for (let dir = here; ; dir = path.dirname(dir)) {
    if (existsSync(path.join(dir, 'go.mod'))) return dir;
    if (path.dirname(dir) === dir) throw new Error(`dpkms harness: no go.mod above ${here}`);
  }
}

let built: Promise<string> | undefined;

/** DPKMS_BIN, or a dpkms built from this checkout once per process. */
export function dpkmsBinary(): Promise<string> {
  const fromEnv = process.env.DPKMS_BIN;
  if (fromEnv) {
    if (!existsSync(fromEnv)) return Promise.reject(new Error(`DPKMS_BIN: no file at ${fromEnv}`));
    return Promise.resolve(fromEnv);
  }
  built ??= (async () => {
    const dir = await mkdtemp(path.join(os.tmpdir(), 'ctxt-e2e-bin-'));
    // Synchronous, on exit: the built binary goes with the worker.
    process.once('exit', () => rmSync(dir, { recursive: true, force: true }));
    const bin = path.join(dir, 'dpkms');
    try {
      await promisify(execFile)('go', ['build', '-buildvcs=false', '-tags', 'fts5', '-o', bin, './cmd/dpkms'], {
        cwd: repoRoot(),
        env: { ...process.env, GOWORK: 'off' },
        maxBuffer: 16 * 1024 * 1024,
      });
    } catch (err) {
      throw new Error(`dpkms harness: go build failed: ${(err as { stderr?: string }).stderr ?? String(err)}`);
    }
    return bin;
  })();
  return built;
}

/** A loopback port free right now (released before return). */
export function freePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.unref();
    srv.on('error', reject);
    srv.listen(0, '127.0.0.1', () => {
      const { port } = srv.address() as net.AddressInfo;
      srv.close(() => resolve(port));
    });
  });
}

function sha256(s: string): string {
  return createHash('sha256').update(s).digest('hex');
}

/** A profile the e2e dpkms declares: its slug and description; the first is the default. */
export interface ProfileSpec {
  slug: string;
  description: string;
}

const DEFAULT_PROFILES: readonly ProfileSpec[] = [{ slug: E2E_PROFILE, description: 'e2e' }];

function configYaml(dir: string, profiles: readonly ProfileSpec[] = DEFAULT_PROFILES): string {
  return `storage:
  type: sqlite
  path: ${JSON.stringify(path.join(dir, 'dpkms.db'))}
server:
  access: protected
  bind: loopback
  auth:
    sign_in: []
    keys:
      - hash: "sha256:${sha256(E2E_TOKEN)}"
        principal: owner
        roles: [reader, writer]
      - hash: "sha256:${sha256(ADMIN_TOKEN)}"
        principal: owner
        roles: [admin]
profile:
  profiles:
${profiles
  .map((p, i) => `    ${p.slug}:\n${i === 0 ? '      default: true\n' : ''}      description: ${JSON.stringify(p.description)}\n`)
  .join('')}browser:
  enabled: false
providers:
${PROVIDER_ROLES.map((r) => `  ${r}:\n    backend: stub\n`).join('')}`;
}

/** dpkms's env: ENV_ALLOW from parent, HOME and XDG roots under dir, the bus token. */
export function hermeticEnv(dir: string, parent: NodeJS.ProcessEnv = process.env): NodeJS.ProcessEnv {
  const env: NodeJS.ProcessEnv = {};
  for (const k of ENV_ALLOW) if (parent[k] !== undefined) env[k] = parent[k];
  return {
    ...env,
    HOME: dir,
    XDG_CONFIG_HOME: path.join(dir, 'config'),
    XDG_DATA_HOME: path.join(dir, 'share'),
    XDG_STATE_HOME: path.join(dir, 'state'),
    XDG_CACHE_HOME: path.join(dir, 'cache'),
    BUS_TOKEN,
    TERM: 'dumb',
  };
}

/**
 * Start watchdog.ts for process group pgid: it signals the group once
 * parentPid is no longer its parent or maxLifetimeMs has passed, and exits
 * by itself once the group is gone. Detached and unreferenced, so it
 * survives its parent and never keeps it alive.
 */
export function startWatchdog(
  pgid: number,
  { maxLifetimeMs = MAX_LIFETIME_MS, graceMs = STOP_GRACE_MS }: { maxLifetimeMs?: number; graceMs?: number } = {},
): void {
  const args = [String(process.pid), String(pgid), String(Date.now() + maxLifetimeMs), String(graceMs)];
  spawn(process.execPath, [path.join(here, 'watchdog.ts'), ...args], { detached: true, stdio: 'ignore' }).unref();
}

function exited(child: ChildProcess): Promise<void> {
  if (child.exitCode !== null || child.signalCode !== null) return Promise.resolve();
  return new Promise((resolve) => child.once('exit', () => resolve()));
}

/** Signal the child's whole process group; ignore a group already gone. */
function signalGroup(child: ChildProcess, signal: NodeJS.Signals): void {
  if (child.pid === undefined) return;
  try {
    process.kill(-child.pid, signal);
  } catch (err) {
    if ((err as NodeJS.ErrnoException).code !== 'ESRCH') throw err;
  }
}

export interface Dpkms {
  /** Direct URL, http://127.0.0.1:<port>; tests talk to the proxy instead. */
  readonly url: string;
  readonly port: number;
  /** Temp directory holding config, store and HOME. */
  readonly dir: string;
  /** The running serve's pid (also its process group), if any. */
  pid(): number | undefined;
  /** Start serve (again) on the same port and store; resolves once /health is 200. */
  start(): Promise<void>;
  /** Stop serve; resolves once the process group is gone. */
  stop(): Promise<void>;
  /** What serve has written to stdout and stderr, across restarts. */
  log(): string;
}

/** Writes the config (`profiles`: the declared profiles, first one default) and starts dpkms serve. */
export async function startDpkms({ profiles }: { profiles?: readonly ProfileSpec[] } = {}): Promise<Dpkms> {
  const bin = await dpkmsBinary();
  const dir = await mkdtemp(path.join(os.tmpdir(), 'ctxt-e2e-dpkms-'));
  await mkdir(path.join(dir, 'config'), { recursive: true });
  const cfg = path.join(dir, 'dpkms.yaml');
  await writeFile(cfg, configYaml(dir, profiles), { mode: 0o600 });
  const port = await freePort();
  const url = `http://127.0.0.1:${port}`;
  let child: ChildProcess | undefined;
  let output = '';

  async function start(): Promise<void> {
    if (child) throw new Error('dpkms harness: already running');
    const proc = spawn(
      bin,
      ['--config', cfg, 'serve', '--port', String(port), '--grpc-port', '0', '--cookie-bridge-port', '0', '--name', 'ext-e2e'],
      { cwd: dir, env: hermeticEnv(dir), detached: true, stdio: ['ignore', 'pipe', 'pipe'] },
    );
    child = proc;
    if (proc.pid !== undefined) startWatchdog(proc.pid);
    proc.stdout!.on('data', (b: Buffer) => (output += b.toString()));
    proc.stderr!.on('data', (b: Buffer) => (output += b.toString()));
    const deadline = Date.now() + HEALTH_TIMEOUT_MS;
    for (;;) {
      if (proc.exitCode !== null || proc.signalCode !== null) {
        child = undefined;
        signalGroup(proc, 'SIGKILL');
        throw new Error(`dpkms harness: serve exited (${proc.exitCode ?? proc.signalCode}):\n${output}`);
      }
      try {
        const res = await fetch(`${url}/health`);
        if (res.status === 200) return;
      } catch {
        /* not listening yet */
      }
      if (Date.now() > deadline) {
        await stop();
        throw new Error(`dpkms harness: /health not 200 within ${HEALTH_TIMEOUT_MS} ms:\n${output}`);
      }
      await new Promise((r) => setTimeout(r, 200));
    }
  }

  async function stop(): Promise<void> {
    const proc = child;
    if (!proc) return;
    child = undefined;
    const gone = exited(proc);
    signalGroup(proc, 'SIGTERM');
    const timer = setTimeout(() => signalGroup(proc, 'SIGKILL'), STOP_GRACE_MS);
    await gone;
    clearTimeout(timer);
    // The leader is gone; anything it left in the group goes with it.
    signalGroup(proc, 'SIGKILL');
  }

  try {
    await start();
  } catch (err) {
    await rm(dir, { recursive: true, force: true });
    throw err;
  }
  return { url, port, dir, pid: () => child?.pid, start, stop, log: () => output };
}

/** One request through the proxy: answered by dpkms, or intercepted. */
export interface Counted {
  method: string;
  path: string;
  /** The status the client got; 0 when the connection was dropped. */
  status: number;
  /** The request body as sent, UTF-8; empty when it had none or was dropped unread. */
  body: string;
  /** Set when the proxy answered or dropped it itself: it never reached dpkms. */
  intercepted?: 'answered' | 'dropped';
}

export interface CountingProxy {
  /** http://127.0.0.1:<port>: the server URL the extension is given. */
  readonly url: string;
  /** Requests dpkms answered with this method and path (no query). */
  count(method: string, path: string): number;
  requests(method: string, path: string): Counted[];
  /**
   * Every request the client made with this method and path, intercepted
   * ones included (flagged): what was tried, whether dpkms saw it or not.
   */
  attempts(method: string, path: string): Counted[];
  /** Every request dpkms answered, in order. */
  all(): Counted[];
  reset(): void;
  /** Intercept requests from now on; undefined passes every request on again. */
  intercept(interceptor: Interceptor | undefined): void;
  close(): Promise<void>;
}

export interface ProxyOptions {
  /** Port to listen on; 0 (the default) lets the OS pick. */
  port?: number;
  /**
   * Rewrites each JSON response body before the client sees it (Content-Length
   * recomputed; upstream compression turned off so the body is plain text).
   * Other responses, the event stream included, pass through as they are.
   * Gets the request path (no query) too, to rewrite only some answers.
   */
  rewriteJson?: (body: string, path: string) => string;
}

/**
 * What the proxy does with one request instead of passing it on: answer it
 * itself with `status` and a JSON `body`, or `drop` the connection as an
 * unreachable server would. Neither reaches dpkms, so neither is counted;
 * both are kept as attempts.
 */
export type Intercept = { status: number; body: unknown } | 'drop';

/** Given a request's method and path (no query): how to intercept it, or undefined to pass it on. */
export type Interceptor = (method: string, path: string) => Intercept | undefined;

/** A reverse proxy to `target` that counts answered requests. */
export async function startProxy(target: string, { port = 0, rewriteJson }: ProxyOptions = {}): Promise<CountingProxy> {
  const upstream = new URL(target);
  let log: Counted[] = [];
  let interceptor: Interceptor | undefined;
  const server = http.createServer((req, res) => {
    const method = req.method ?? 'GET';
    const pathname = new URL(req.url ?? '/', 'http://proxy').pathname;
    const caught = interceptor?.(method, pathname);
    if (caught === 'drop') {
      log.push({ method, path: pathname, status: 0, body: '', intercepted: 'dropped' });
      req.socket.destroy();
      return;
    }
    if (caught) {
      const read: Buffer[] = [];
      req.on('data', (c: Buffer) => read.push(c));
      req.on('end', () => {
        log.push({ method, path: pathname, status: caught.status, body: Buffer.concat(read).toString('utf8'), intercepted: 'answered' });
        const body = JSON.stringify(caught.body);
        res.writeHead(caught.status, { 'content-type': 'application/json', 'content-length': String(Buffer.byteLength(body)) });
        res.end(body);
      });
      return;
    }
    // Kept as it streams through: the request is piped upstream unchanged.
    const sent: Buffer[] = [];
    req.on('data', (c: Buffer) => sent.push(c));
    const up = http.request(
      {
        hostname: upstream.hostname,
        port: upstream.port,
        method,
        path: req.url,
        // Host names dpkms, a loopback name a protected instance answers to.
        headers: rewriteJson
          ? { ...req.headers, host: upstream.host, 'accept-encoding': 'identity' }
          : { ...req.headers, host: upstream.host },
      },
      (upRes) => {
        log.push({ method, path: pathname, status: upRes.statusCode ?? 0, body: Buffer.concat(sent).toString('utf8') });
        if (!rewriteJson || !String(upRes.headers['content-type'] ?? '').startsWith('application/json')) {
          res.writeHead(upRes.statusCode ?? 502, upRes.headers);
          upRes.pipe(res);
          return;
        }
        const chunks: Buffer[] = [];
        upRes.on('data', (c: Buffer) => chunks.push(c));
        upRes.on('end', () => {
          const body = Buffer.from(rewriteJson(Buffer.concat(chunks).toString('utf8'), pathname), 'utf8');
          res.writeHead(upRes.statusCode ?? 502, { ...upRes.headers, 'content-length': String(body.length) });
          res.end(body);
        });
      },
    );
    // dpkms down: drop the client connection, as an unreachable server would.
    up.on('error', () => req.socket.destroy());
    req.pipe(up);
  });
  // A held-open SSE stream must not keep close() waiting.
  const sockets = new Set<net.Socket>();
  server.on('connection', (s) => {
    sockets.add(s);
    s.on('close', () => sockets.delete(s));
  });
  await new Promise<void>((resolve, reject) => {
    server.once('error', reject);
    server.listen(port, '127.0.0.1', () => resolve());
  });
  const bound = (server.address() as net.AddressInfo).port;
  const tried = (method: string, p: string) => log.filter((r) => r.method === method && r.path === p);
  const match = (method: string, p: string) => tried(method, p).filter((r) => !r.intercepted);
  return {
    url: `http://127.0.0.1:${bound}`,
    count: (method, p) => match(method, p).length,
    requests: (method, p) => match(method, p),
    attempts: (method, p) => tried(method, p),
    all: () => log.filter((r) => !r.intercepted),
    reset: () => {
      log = [];
    },
    intercept: (next) => {
      interceptor = next;
    },
    close: () =>
      new Promise<void>((resolve) => {
        for (const s of sockets) s.destroy();
        server.close(() => resolve());
      }),
  };
}

/** dpkms and its counting proxy, started and stopped together. */
export interface Server {
  /** The proxy's URL: what the extension and tests talk to. */
  readonly url: string;
  readonly dpkms: Dpkms;
  readonly proxy: CountingProxy;
  /** Stop dpkms, close the proxy, remove the temp directory. */
  stop(): Promise<void>;
}

/**
 * `profiles`: as startDpkms. `proxy`: as startProxy (a fixed port keeps
 * the server URL the same across runs).
 */
export async function startServer({
  profiles,
  proxy: proxyOptions,
}: { profiles?: readonly ProfileSpec[]; proxy?: ProxyOptions } = {}): Promise<Server> {
  const dpkms = await startDpkms({ profiles });
  let proxy: CountingProxy;
  try {
    proxy = await startProxy(dpkms.url, proxyOptions);
  } catch (err) {
    await dpkms.stop();
    await rm(dpkms.dir, { recursive: true, force: true });
    throw err;
  }
  return {
    url: proxy.url,
    dpkms,
    proxy,
    async stop() {
      await proxy.close();
      await dpkms.stop();
      await rm(dpkms.dir, { recursive: true, force: true });
    },
  };
}

/** GET a dpkms API path with the e2e token, straight to dpkms (not counted). */
export async function apiGet<T>(server: Server, pathAndQuery: string): Promise<T> {
  const res = await fetch(`${server.dpkms.url}${pathAndQuery}`, { headers: { Authorization: `Bearer ${E2E_TOKEN}` } });
  if (!res.ok) throw new Error(`GET ${pathAndQuery}: ${res.status} ${await res.text()}`);
  return (await res.json()) as T;
}

/** POST JSON to a dpkms API path with the admin key, straight to dpkms (not counted): setup the extension's key may not do. */
export async function apiPost<T>(server: Server, path: string, body: unknown): Promise<T> {
  const res = await fetch(`${server.dpkms.url}${path}`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${ADMIN_TOKEN}`, 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
  if (!res.ok) throw new Error(`POST ${path}: ${res.status} ${await res.text()}`);
  return (await res.json()) as T;
}
