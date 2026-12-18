/**
 * A fake `chrome` for starting the real worker entrypoint in tests: storage
 * areas that record every call, one-shot runtime messaging that stamps the
 * sender the way the browser does, and recording fakes for the side panel,
 * commands, the omnibox, context menus, tabs, the toolbar badge and permissions. Test-only.
 */
import type { PlatformSenderLike, RuntimeLike } from '@exo/messaging';

export const EXT_ID = 'abcdefghijklmnopabcdefghijklmnop';
export const BASE = `chrome-extension://${EXT_ID}`;
export const FIREFOX_BASE = 'moz-extension://2f6c2a4e-6f0b-4c7e-9a51-0d3b8c1e5a77';

type Fn = (...a: never[]) => unknown;

export class Event<F extends Fn = Fn> {
  readonly fns = new Set<F>();
  addListener(fn: F) {
    this.fns.add(fn);
  }
  removeListener(fn: F) {
    this.fns.delete(fn);
  }
  hasListener(fn: F) {
    return this.fns.has(fn);
  }
  /** Call every listener, as the browser does when the event fires. */
  fire(...args: Parameters<F>) {
    for (const fn of this.fns) fn(...args);
  }
}

type Listener = (message: unknown, sender: PlatformSenderLike) => Promise<unknown> | undefined | void;

function area(onChanged: Event, name: string) {
  const data = new Map<string, unknown>();
  const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v)) as T;
  return {
    data,
    setAccessLevel: jest.fn(async () => undefined),
    async get(keys?: string | string[] | null) {
      const list = keys == null ? [...data.keys()] : Array.isArray(keys) ? keys : [keys];
      return Object.fromEntries(list.filter((k) => data.has(k)).map((k) => [k, clone(data.get(k))]));
    },
    async set(items: Record<string, unknown>) {
      const changes: Record<string, unknown> = {};
      for (const [k, v] of Object.entries(items)) {
        changes[k] = { oldValue: data.get(k), newValue: clone(v) };
        data.set(k, clone(v));
      }
      for (const fn of onChanged.fns) (fn as (c: unknown, a: string) => void)(changes, name);
    },
    async remove(keys: string | string[]) {
      for (const k of Array.isArray(keys) ? keys : [keys]) data.delete(k);
    },
    async clear() {
      data.clear();
    },
  };
}

export type CommandListener = (command: string, tab?: { id?: number; windowId?: number }) => void;
export type MenuClickListener = (info: { menuItemId: string | number }, tab?: { id?: number; windowId?: number }) => void;
export type InstalledListener = (details: { reason: string }) => void;
export type TabUpdatedListener = (
  tabId: number,
  change: { url?: string; status?: string },
  tab: { id?: number; url?: string; incognito?: boolean; active?: boolean },
) => void;

export function fakeChrome(base = BASE) {
  const onChanged = new Event();
  const toWorker = new Event<Listener>();
  const deliver = async (message: unknown, sender: PlatformSenderLike) => {
    const wire = JSON.parse(JSON.stringify(message)) as unknown;
    for (const fn of toWorker.fns) {
      const answer = fn(wire, sender);
      if (answer !== undefined) return answer;
    }
    throw new Error('Could not establish connection. Receiving end does not exist.');
  };
  const storage = {
    onChanged,
    local: area(onChanged, 'local'),
    session: area(onChanged, 'session'),
    sync: area(onChanged, 'sync'),
  };
  const chrome = {
    runtime: {
      id: EXT_ID,
      getURL: (p: string) => `${base}/${p}`,
      getManifest: () => ({ side_panel: { default_path: 'sidepanel.html' } }),
      onMessage: toWorker,
      sendMessage: (m: unknown) => deliver(m, {}),
      onConnect: new Event(),
      onInstalled: new Event<InstalledListener>(),
      onStartup: new Event(),
    },
    storage,
    sidePanel: {
      setPanelBehavior: jest.fn(async (_: { openPanelOnActionClick?: boolean }) => undefined),
      open: jest.fn(async (_: object) => undefined),
    },
    windows: { create: jest.fn(async (_: object) => ({ id: 99 })) },
    commands: { onCommand: new Event<CommandListener>() },
    omnibox: {
      onInputStarted: new Event<() => void>(),
      onInputChanged: new Event<(text: string, suggest: (rows: Array<{ content: string; description: string }>) => void) => void>(),
      onInputEntered: new Event<(text: string, disposition: string) => void>(),
      onInputCancelled: new Event<() => void>(),
    },
    contextMenus: {
      create: jest.fn((_: object) => undefined),
      removeAll: jest.fn(async () => undefined),
      onClicked: new Event<MenuClickListener>(),
    },
    action: {
      onClicked: new Event<(tab?: { id?: number; windowId?: number }) => void>(),
      setBadgeText: jest.fn(async (_: { tabId?: number; text: string }) => undefined),
      setBadgeBackgroundColor: jest.fn(async (_: { tabId?: number; color: string }) => undefined),
      setBadgeTextColor: jest.fn(async (_: { tabId?: number; color: string }) => undefined),
      setTitle: jest.fn(async (_: { tabId?: number; title: string }) => undefined),
    },
    permissions: {
      contains: jest.fn(async (_: { permissions?: string[]; origins?: string[] }) => false),
      request: jest.fn(async (_: object) => false),
      remove: jest.fn(async (_: object) => true),
      onAdded: new Event<(p: { permissions?: string[]; origins?: string[] }) => void>(),
      onRemoved: new Event<(p: { permissions?: string[]; origins?: string[] }) => void>(),
    },
    tabs: {
      onUpdated: new Event<TabUpdatedListener>(),
      onActivated: new Event<(info: { tabId: number; windowId?: number }) => void>(),
      onRemoved: new Event<(tabId: number) => void>(),
      sendMessage: jest.fn(async () => undefined),
      query: jest.fn(async (_: object): Promise<Array<{ id?: number; windowId?: number; url?: string; title?: string; incognito?: boolean; active?: boolean }>> => []),
      get: jest.fn(async (id: number): Promise<{ id: number; url?: string; incognito: boolean }> => ({
        id,
        url: 'https://example.com/a',
        incognito: false,
      })),
    },
  };
  /** A runtime as seen from another extension context; the browser stamps `sender`. */
  const from = (sender: PlatformSenderLike): RuntimeLike => ({
    id: EXT_ID,
    onMessage: new Event<Listener>(),
    sendMessage: (m) => deliver(m, sender),
  });
  return { chrome, storage, from };
}

/** Load and run the real worker entrypoint against the globals set now. */
export async function startWorker(): Promise<void> {
  let entry: { main?: () => void } | undefined;
  jest.isolateModules(() => {
    entry = (require('../../entrypoints/background') as { default: { main?: () => void } }).default;
  });
  entry?.main?.();
  await new Promise((r) => setTimeout(r, 0));
}

/**
 * End the running worker the way the browser does: every listener it
 * registered on `chrome` is gone. Storage and the fakes' records stay.
 */
export function stopWorker(chrome: object): void {
  const seen = new Set<object>();
  const visit = (o: object) => {
    if (seen.has(o)) return;
    seen.add(o);
    if (o instanceof Event) {
      o.fns.clear();
      return;
    }
    for (const v of Object.values(o)) if (typeof v === 'object' && v !== null) visit(v as object);
  };
  visit(chrome);
}

/**
 * Start the worker as a fresh install: the install event fires and the
 * settings are seeded with the build defaults before this resolves.
 */
export async function startInstalledWorker(chrome: { runtime: { onInstalled: Event<InstalledListener> } }): Promise<void> {
  await startWorker();
  chrome.runtime.onInstalled.fire({ reason: 'install' });
  // Seeding runs on in-memory storage: it settles within these turns.
  for (let i = 0; i < 50; i++) await new Promise((r) => setTimeout(r, 0));
}
