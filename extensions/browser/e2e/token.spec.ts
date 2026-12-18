import type { CDPSession, Page } from '@playwright/test';
import { E2E_TOKEN } from './dpkms';
import { GRANTED_TIMEOUT_MS, captureGrants, configure, expect, registeredContentScripts, test } from './fixtures';
import { settingsPage } from './settings';

// The worker's and the content script's extension APIs, as these tests call
// them; there is no @types/chrome in this project.
declare const chrome: {
  runtime: { id: string };
  storage: {
    local: { get(keys: null): Promise<Record<string, unknown>> };
    session?: { get(keys: null): Promise<Record<string, unknown>> };
  };
};

test.use({ exoGrants: captureGrants('scripting') });
test.describe.configure({ timeout: GRANTED_TIMEOUT_MS });

const SAVED = 'An API token is saved.';

/** Whether the options page says a token is saved, read on a fresh options page. */
async function optionsSayTokenSaved(open: () => Promise<Page>): Promise<boolean> {
  const options = await open();
  try {
    await settingsPage(options, 'Servers');
    await expect(options.getByLabel('Server URL')).not.toHaveValue('');
    return (await options.getByText(SAVED).count()) > 0;
  } finally {
    await options.close();
  }
}

/** The token record in the worker's own database, read in the worker. */
function tokenInWorkerDatabase(evaluate: <R>(fn: () => Promise<R>) => Promise<R>): Promise<unknown> {
  return evaluate(
    () =>
      new Promise<unknown>((resolve, reject) => {
        const req = indexedDB.open('ctxt-secrets');
        req.onerror = () => reject(req.error);
        req.onsuccess = () => {
          const db = req.result;
          const get = db.transaction('kv', 'readonly').objectStore('kv').get('state:apiToken');
          get.onerror = () => reject(get.error);
          get.onsuccess = () => {
            db.close();
            resolve(get.result);
          };
        };
      }),
  );
}

// Saved once, the token stays when the browser stops the worker: the
// restarted worker reads it back from its own database. Reload, update,
// disable and enable, and browser restart are covered over the same database
// in src/worker/start.test.ts: a reload here leaves an extension loaded from
// the command line blocked.
test('the token survives the browser stopping the worker', async ({ extension, server }) => {
  await configure(extension, server, { lookups: false });
  const open = () => extension.openOptions();
  expect(await optionsSayTokenSaved(open)).toBe(true);

  await extension.evictServiceWorker();
  expect(await optionsSayTokenSaved(open)).toBe(true);
  await extension.waitForServiceWorker();
  const kept = (await tokenInWorkerDatabase((fn) => extension.evaluate(fn))) as { token?: string } | undefined;
  expect(kept?.token === E2E_TOKEN).toBe(true);
});

/** The isolated world the extension's content script runs in on `page`. */
async function contentScriptWorld(cdp: CDPSession, extensionId: string): Promise<number> {
  const worlds: Array<{ id: number; origin: string; name: string; auxData?: { type?: string } }> = [];
  cdp.on('Runtime.executionContextCreated', ({ context }) => worlds.push(context));
  await cdp.send('Runtime.enable');
  let id = 0;
  await expect
    .poll(async () => {
      for (const w of worlds.filter((c) => c.auxData?.type === 'isolated')) {
        const { result } = await cdp.send('Runtime.evaluate', {
          contextId: w.id,
          expression: 'globalThis.chrome?.runtime?.id ?? ""',
          returnByValue: true,
        });
        if (result.value === extensionId) id = w.id;
      }
      return id;
    })
    .not.toBe(0);
  return id;
}

// A content script cannot find the token: storage.session is closed to it,
// storage.local does not hold the token, and the ctxt-secrets it opens is the
// page's own, empty database. The worker's database holds the token all along.
test("a content script finds no token: not in storage, and its indexedDB.open('ctxt-secrets') is the page's", async ({
  extension,
  server,
  site,
  page,
}) => {
  await configure(extension, server, { lookups: false });
  await expect.poll(async () => (await registeredContentScripts(extension)).map((s) => s.id)).toEqual(['ctxt-content']);
  const kept = (await tokenInWorkerDatabase((fn) => extension.evaluate(fn))) as { token?: string } | undefined;
  expect(kept?.token === E2E_TOKEN).toBe(true);

  await page.goto(site.article);
  const cdp = await page.context().newCDPSession(page);
  const world = await contentScriptWorld(cdp, extension.id);

  const probe = async () => {
    const out: Record<string, unknown> = {};
    try {
      out.session = JSON.stringify((await chrome.storage.session?.get(null)) ?? null);
    } catch (e) {
      out.session = `refused: ${e instanceof Error ? e.message : String(e)}`;
    }
    try {
      out.local = JSON.stringify(await chrome.storage.local.get(null));
    } catch (e) {
      out.local = `refused: ${e instanceof Error ? e.message : String(e)}`;
    }
    out.secrets = await new Promise<Record<string, unknown>>((resolve) => {
      let oldVersion = -1;
      const req = indexedDB.open('ctxt-secrets');
      req.onupgradeneeded = (e) => (oldVersion = e.oldVersion);
      req.onerror = () => resolve({ error: String(req.error) });
      req.onsuccess = () => {
        const db = req.result;
        const stores = Array.from({ length: db.objectStoreNames.length }, (_, i) => db.objectStoreNames.item(i));
        db.close();
        indexedDB.deleteDatabase('ctxt-secrets');
        resolve({ oldVersion, stores });
      };
    });
    out.origin = location.origin;
    return out;
  };
  const { result, exceptionDetails } = await cdp.send('Runtime.evaluate', {
    contextId: world,
    expression: `(${probe.toString()})()`,
    awaitPromise: true,
    returnByValue: true,
  });
  expect(exceptionDetails).toBeUndefined();
  const seen = result.value as { session: string; local: string; secrets: unknown; origin: string };

  expect(seen.origin).toBe(new URL(site.article).origin);
  // A new database on the page's origin: created by this open, no object stores.
  expect(seen.secrets).toEqual({ oldVersion: 0, stores: [] });
  expect(seen.session).toMatch(/^refused: /);
  expect(seen.local.includes(E2E_TOKEN)).toBe(false);
  expect(JSON.stringify(seen).includes(E2E_TOKEN)).toBe(false);
});
