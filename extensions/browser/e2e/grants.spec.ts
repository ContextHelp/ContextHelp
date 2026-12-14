import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import type { ExtensionFixture } from '@exo/e2e';
import { E2E_TOKEN } from './dpkms';
import { GRANTED_TIMEOUT_MS, expect, grants, serverGrant, test } from './fixtures';

// The launch the scenarios rely on: a granted launch keeps the id the
// manifest key pins, so requests carry the extension's real origin, and
// the grant is narrowed to the server. dpkms answers CORS for any
// extension origin on loopback (middleware_cors.go); a remote server is
// reached through the host grant instead.

/** The id src/manifest.build.test.ts pins for the manifest key. */
const CHROME_ID = 'mibindpgfialdklihhfhnmhgagckgeeg';

/** Chrome's id for a manifest `key`: SHA-256 of the DER, first 32 hex digits mapped 0-f to a-p. */
function chromeExtensionId(key: string): string {
  const hex = createHash('sha256').update(Buffer.from(key, 'base64')).digest('hex').slice(0, 32);
  return [...hex].map((c) => String.fromCharCode(97 + parseInt(c, 16))).join('');
}

/** The `key` of the build under test (exo test:e2e exports its path). */
function builtKey(): string {
  const dist = process.env.EXO_E2E_DIST;
  if (!dist) throw new Error('EXO_E2E_DIST unset: run through exo test:e2e');
  const { key } = JSON.parse(readFileSync(path.join(dist, 'manifest.json'), 'utf8')) as { key?: string };
  if (!key) throw new Error('built manifest has no key');
  return key;
}

declare const chrome: {
  permissions: { contains(d: { origins?: string[]; permissions?: string[] }): Promise<boolean> };
};

/** A GET from the worker; resolves to the status it could read, or the error it got. */
function workerGet(extension: ExtensionFixture, url: string): Promise<{ status: number } | { error: string }> {
  return extension.evaluate(
    async ({ u, token }: { u: string; token: string }) => {
      try {
        const res = await fetch(u, { headers: { Authorization: `Bearer ${token}` } });
        return { status: res.status };
      } catch (err) {
        return { error: String(err) };
      }
    },
    { u: url, token: E2E_TOKEN },
  );
}

test.use({ exoGrants: grants('tabs') });
test.describe.configure({ timeout: GRANTED_TIMEOUT_MS });

test('keeps the key-pinned id; grant narrowed to the server; worker reads it', async ({ extension, server }) => {
  expect(chromeExtensionId(builtKey())).toBe(CHROME_ID);
  expect(extension.id).toBe(CHROME_ID);
  expect(await extension.evaluate(() => self.location.origin)).toBe(`chrome-extension://${CHROME_ID}`);

  const granted = await extension.evaluate(
    (origin: string) => chrome.permissions.contains({ origins: [origin], permissions: ['tabs'] }),
    serverGrant(server),
  );
  expect(granted).toBe(true);
  // Narrowed to the server: no other origin comes with it.
  const other = await extension.evaluate(() => chrome.permissions.contains({ origins: ['https://example.com/*'] }));
  expect(other).toBe(false);

  // A cross-origin GET with Authorization: preflight and response both pass CORS.
  expect(await workerGet(extension, `${server.url}/api/v1/profiles`)).toEqual({ status: 200 });
  expect(server.proxy.requests('GET', '/api/v1/profiles').map((r) => r.status)).toEqual([200]);
});
