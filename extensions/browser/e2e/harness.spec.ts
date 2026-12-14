import { test, expect } from '@playwright/test';
import { E2E_TOKEN, startServer, type Server } from './dpkms';

// The harness itself, no extension: a real dpkms behind the counting
// proxy, driven with Node's fetch. If this fails, every scenario would.
let server: Server;

test.beforeAll(async () => {
  test.setTimeout(180_000); // a cold go build when DPKMS_BIN is unset
  server = await startServer();
});

test.afterAll(async () => {
  await server?.stop();
});

test('dpkms answers /health through the proxy, counted', async () => {
  const res = await fetch(`${server.url}/health`);
  expect(res.status).toBe(200);
  expect(await res.json()).toEqual({ status: 'ok' });
  expect(server.proxy.count('GET', '/health')).toBe(1);
});

test('the static token is accepted, a wrong one refused, each counted once', async () => {
  const ok = await fetch(`${server.url}/api/v1/profiles?x=1`, { headers: { Authorization: `Bearer ${E2E_TOKEN}` } });
  expect(ok.status).toBe(200);
  expect(await ok.json()).toEqual([expect.objectContaining({ slug: 'work', default: true })]);

  const wrong = await fetch(`${server.url}/api/v1/profiles`, { headers: { Authorization: 'Bearer wrong-token' } });
  expect(wrong.status).toBe(401);

  // Counted per method + path, query dropped; statuses kept per request.
  expect(server.proxy.count('GET', '/api/v1/profiles')).toBe(2);
  expect(server.proxy.requests('GET', '/api/v1/profiles').map((r) => r.status)).toEqual([200, 401]);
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
